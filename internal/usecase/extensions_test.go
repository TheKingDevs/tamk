package usecase

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
)

// Shared fixtures for the extension, Gradle, quality and lock tests:
// a minimal project is just a tamk.config the repository can load,
// plus whatever files the surface under test reads.

func writeExtFile(t *testing.T, root, rel, content string) string {
	t.Helper()
	path := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func readExtFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

const extUIConfig = `{
  "type": "ui_apk",
  "name": "MyApp",
  "version": "1.2.3",
  "version_code": 7,
  "company": "acme",
  "package": "com.acme.myapp",
  "ui_framework": "xml",
  "min_sdk": 24,
  "target_sdk": 36
}`

const extWebConfig = `{
  "type": "webapp",
  "name": "MyWeb",
  "version": "2.0.0",
  "version_code": 3,
  "company": "acme",
  "package": "com.acme.myweb",
  "web_url": "file:///android_asset/index.html",
  "web_mode": "internal",
  "min_sdk": 24,
  "target_sdk": 36
}`

func writeExtProject(t *testing.T, configJSON string) string {
	t.Helper()
	dir := t.TempDir()
	writeExtFile(t, dir, "tamk.config", configJSON)
	return dir
}

func TestGenerateCIWritesWorkflowAndDocs(t *testing.T) {
	dir := writeExtProject(t, extUIConfig)
	written, err := GenerateCI(dir, false, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 2 {
		t.Fatalf("written = %v, want workflow and docs", written)
	}
	workflow := readExtFile(t, filepath.Join(dir, ".github", "workflows", "tamk.yml"))
	for _, want := range []string{
		"actions/checkout@" + actionCheckoutSHA,
		"actions/setup-java@" + actionSetupJavaSHA,
		"actions/upload-artifact@" + actionUploadSHA,
		"permissions:\n  contents: read",
		"secrets.TAMK_KEYSTORE_BASE64",
		"secrets.TAMK_KEYSTORE_PASSWORD",
		"sha256sum -c -",
		"tamk lint --json",
		"tamk build --target apk,aab",
		"name: MyApp",
	} {
		if !strings.Contains(workflow, want) {
			t.Errorf("workflow missing %q:\n%s", want, workflow)
		}
	}
	if strings.Contains(workflow, "play-internal") {
		t.Errorf("workflow has a Play job without --play-internal:\n%s", workflow)
	}
	docs := readExtFile(t, filepath.Join(dir, "docs", "CI.md"))
	for _, want := range []string{"# CI for MyApp", "TAMK_KEYSTORE_BASE64", "TAMK_KEYSTORE_PASSWORD"} {
		if !strings.Contains(docs, want) {
			t.Errorf("CI docs missing %q:\n%s", want, docs)
		}
	}
	if strings.Contains(docs, "Play internal") {
		t.Errorf("CI docs mention Play without --play-internal:\n%s", docs)
	}
}

func TestGenerateCIPlayJobIsManualOnly(t *testing.T) {
	dir := writeExtProject(t, extUIConfig)
	if _, err := GenerateCI(dir, true, false); err != nil {
		t.Fatal(err)
	}
	workflow := readExtFile(t, filepath.Join(dir, ".github", "workflows", "tamk.yml"))
	for _, want := range []string{
		"play-internal:",
		"if: github.event_name == 'workflow_dispatch'",
		"environment: play-internal",
		"r0adkll/upload-google-play@" + actionPlayUploadSHA,
		"packageName: com.acme.myapp",
		"track: internal",
		"secrets.PLAY_SERVICE_ACCOUNT_JSON",
	} {
		if !strings.Contains(workflow, want) {
			t.Errorf("workflow missing %q:\n%s", want, workflow)
		}
	}
	docs := readExtFile(t, filepath.Join(dir, "docs", "CI.md"))
	if !strings.Contains(docs, "experimental, not proven") {
		t.Errorf("CI docs do not mark the Play job unproven:\n%s", docs)
	}
}

func TestGenerateCIRefusesOverwriteWithoutForce(t *testing.T) {
	for _, existing := range []string{".github/workflows/tamk.yml", "docs/CI.md"} {
		dir := writeExtProject(t, extUIConfig)
		writeExtFile(t, dir, existing, "hand written\n")
		if _, err := GenerateCI(dir, false, false); err == nil || !strings.Contains(err.Error(), "--force") {
			t.Errorf("existing %s: error = %v, want --force refusal", existing, err)
		}
		if got := readExtFile(t, filepath.Join(dir, filepath.FromSlash(existing))); got != "hand written\n" {
			t.Errorf("existing %s was overwritten without force: %q", existing, got)
		}
		if _, err := GenerateCI(dir, false, true); err != nil {
			t.Errorf("existing %s with force: %v", existing, err)
		}
		if got := readExtFile(t, filepath.Join(dir, filepath.FromSlash(existing))); got == "hand written\n" {
			t.Errorf("existing %s not regenerated with force", existing)
		}
	}
	if _, err := GenerateCI(t.TempDir(), false, false); err == nil {
		t.Errorf("GenerateCI without a project succeeded")
	}
}

func TestOTAKeygenPackVerifyRoundTrip(t *testing.T) {
	dir := writeExtProject(t, extWebConfig)
	writeExtFile(t, dir, "src/main/assets/index.html", "<html>hello</html>\n")
	writeExtFile(t, dir, "src/main/assets/css/app.css", "body { color: red; }\n")

	publicKey, err := OTAKeygen(dir)
	if err != nil {
		t.Fatal(err)
	}
	der, err := base64.StdEncoding.DecodeString(publicKey)
	if err != nil || len(der) < 50 || len(der) > 200 {
		t.Fatalf("public key decodes to %d bytes, err %v", len(der), err)
	}
	keyPath := filepath.Join(dir, "secret", "ota-signing.key")
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no Unix mode bits (it reports 0666); the 0600
	// restriction is a Unix/Termux guarantee.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("OTA private key mode = %o, want 600", info.Mode().Perm())
	}
	before := readExtFile(t, keyPath)
	if _, err := OTAKeygen(dir); err == nil {
		t.Errorf("second OTAKeygen replaced the signing key")
	}
	if after := readExtFile(t, keyPath); after != before {
		t.Errorf("second OTAKeygen changed the key file")
	}

	outDir := filepath.Join(t.TempDir(), "ota")
	written, err := OTAPack(dir, outDir, 3, "2.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if len(written) != 2 {
		t.Fatalf("written = %v, want manifest and bundle", written)
	}
	manifestPath := filepath.Join(outDir, "manifest.json")
	bundlePath := filepath.Join(outDir, "bundle-3.zip")
	payload, err := OTAVerify(manifestPath, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if payload.Sequence != 3 || payload.BundleVersion != "2.0.1" || payload.Channel != "production" || payload.RuntimeVersion != 1 {
		t.Errorf("payload = %+v, want sequence 3, version 2.0.1, production channel, runtime 1", payload)
	}
	bundleBytes, err := os.ReadFile(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bundleBytes)
	if payload.BundleSHA256 != hex.EncodeToString(sum[:]) {
		t.Errorf("payload bundle sha = %s, want %s", payload.BundleSHA256, hex.EncodeToString(sum[:]))
	}

	reader, err := zip.NewReader(bytes.NewReader(bundleBytes), int64(len(bundleBytes)))
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]string{}
	for _, entry := range reader.File {
		content := readZipEntry(entry, 1<<20)
		entries[entry.Name] = string(content)
	}
	if entries["index.html"] != "<html>hello</html>\n" || entries["css/app.css"] != "body { color: red; }\n" {
		t.Errorf("bundle entries = %v", entries)
	}
	var inner struct {
		Files map[string]struct {
			SHA256 string `json:"sha256"`
			Size   int64  `json:"size"`
		} `json:"files"`
	}
	if err := json.Unmarshal([]byte(entries["tamk-ota.json"]), &inner); err != nil {
		t.Fatalf("tamk-ota.json: %v", err)
	}
	indexSum := sha256.Sum256([]byte("<html>hello</html>\n"))
	if inner.Files["index.html"].SHA256 != hex.EncodeToString(indexSum[:]) {
		t.Errorf("inner manifest index hash = %+v", inner.Files["index.html"])
	}
	if _, ok := inner.Files["css/app.css"]; !ok {
		t.Errorf("inner manifest missing css/app.css: %+v", inner.Files)
	}
}

func TestOTAChannelAndRuntimeFromConfig(t *testing.T) {
	dir := writeExtProject(t, extWebConfig)
	writeExtFile(t, dir, "src/main/assets/index.html", "<html/>\n")
	publicKey, err := OTAKeygen(dir)
	if err != nil {
		t.Fatal(err)
	}
	configWithOTA := strings.Replace(extWebConfig, `"target_sdk": 36`,
		`"target_sdk": 36, "ota": {"update_url": "https://updates.example.com/manifest.json", "public_key": "`+publicKey+`", "channel": "staging", "runtime_version": 2}`, 1)
	writeExtFile(t, dir, "tamk.config", configWithOTA)

	outDir := t.TempDir()
	if _, err := OTAPack(dir, outDir, 1, ""); err != nil {
		t.Fatal(err)
	}
	payload, err := OTAVerify(filepath.Join(outDir, "manifest.json"), publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if payload.Channel != "staging" || payload.RuntimeVersion != 2 || payload.BundleVersion != "2.0.0" {
		t.Errorf("payload = %+v, want staging channel, runtime 2, project version as bundle version", payload)
	}
}

func TestOTAVerifyRefusesTampering(t *testing.T) {
	dir := writeExtProject(t, extWebConfig)
	writeExtFile(t, dir, "src/main/assets/index.html", "<html/>\n")
	publicKey, err := OTAKeygen(dir)
	if err != nil {
		t.Fatal(err)
	}
	outDir := t.TempDir()
	if _, err := OTAPack(dir, outDir, 5, ""); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(outDir, "manifest.json")
	original := readExtFile(t, manifestPath)

	// A payload edited after signing must not verify.
	var envelope otaEnvelope
	if err := json.Unmarshal([]byte(original), &envelope); err != nil {
		t.Fatal(err)
	}
	payloadBytes, err := base64.StdEncoding.DecodeString(envelope.Payload)
	if err != nil {
		t.Fatal(err)
	}
	var payload otaPayload
	if err := json.Unmarshal(payloadBytes, &payload); err != nil {
		t.Fatal(err)
	}
	payload.Sequence = 999
	forged, _ := json.Marshal(payload)
	envelope.Payload = base64.StdEncoding.EncodeToString(forged)
	forgedEnvelope, _ := json.Marshal(envelope)
	if err := os.WriteFile(manifestPath, forgedEnvelope, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OTAVerify(manifestPath, publicKey); err == nil || !strings.Contains(err.Error(), "signature does not verify") {
		t.Errorf("forged payload error = %v, want signature refusal", err)
	}
	if err := os.WriteFile(manifestPath, []byte(original), 0o644); err != nil {
		t.Fatal(err)
	}

	// A bundle whose bytes changed must not match the signed checksum.
	bundlePath := filepath.Join(outDir, "bundle-5.zip")
	bundle, err := os.ReadFile(bundlePath)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bundlePath, append(bundle, 'x'), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OTAVerify(manifestPath, publicKey); err == nil || !strings.Contains(err.Error(), "bundle checksum") {
		t.Errorf("tampered bundle error = %v, want checksum refusal", err)
	}
	if err := os.WriteFile(bundlePath, bundle, 0o644); err != nil {
		t.Fatal(err)
	}

	// Another project's key must not verify this manifest.
	otherKey, err := OTAKeygen(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := OTAVerify(manifestPath, otherKey); err == nil {
		t.Errorf("manifest verified under a different key")
	}
	if _, err := OTAVerify(manifestPath, "not-base64!!"); err == nil {
		t.Errorf("manifest verified with a non-base64 public key")
	}
}

func TestOTAPackRefusals(t *testing.T) {
	webDir := writeExtProject(t, extWebConfig)
	writeExtFile(t, webDir, "src/main/assets/index.html", "<html/>\n")
	if _, err := OTAPack(webDir, t.TempDir(), 1, ""); err == nil || !strings.Contains(err.Error(), "keygen") {
		t.Errorf("pack without key error = %v, want keygen guidance", err)
	}
	if _, err := OTAKeygen(webDir); err != nil {
		t.Fatal(err)
	}
	if _, err := OTAPack(webDir, t.TempDir(), 0, ""); err == nil || !strings.Contains(err.Error(), "sequence") {
		t.Errorf("pack with sequence 0 error = %v", err)
	}

	uiDir := writeExtProject(t, extUIConfig)
	if _, err := OTAKeygen(uiDir); err != nil {
		t.Fatal(err)
	}
	if _, err := OTAPack(uiDir, t.TempDir(), 1, ""); err == nil || !strings.Contains(err.Error(), "internal WebApp") {
		t.Errorf("pack ui_apk error = %v", err)
	}

	external := strings.Replace(extWebConfig, `"web_mode": "internal"`, `"web_mode": "external"`, 1)
	external = strings.Replace(external, "file:///android_asset/index.html", "https://example.com", 1)
	externalDir := writeExtProject(t, external)
	if _, err := OTAKeygen(externalDir); err != nil {
		t.Fatal(err)
	}
	if _, err := OTAPack(externalDir, t.TempDir(), 1, ""); err == nil || !strings.Contains(err.Error(), "internal WebApp") {
		t.Errorf("pack external webapp error = %v", err)
	}

	noIndex := writeExtProject(t, extWebConfig)
	writeExtFile(t, noIndex, "src/main/assets/app.js", "console.log(1)\n")
	if _, err := OTAKeygen(noIndex); err != nil {
		t.Fatal(err)
	}
	if _, err := OTAPack(noIndex, t.TempDir(), 1, ""); err == nil || !strings.Contains(err.Error(), "index.html is required") {
		t.Errorf("pack without index.html error = %v", err)
	}

	empty := writeExtProject(t, extWebConfig)
	if _, err := OTAKeygen(empty); err != nil {
		t.Fatal(err)
	}
	if _, err := OTAPack(empty, t.TempDir(), 1, ""); err == nil || !strings.Contains(err.Error(), "no assets") {
		t.Errorf("pack without assets error = %v", err)
	}
}

func TestOTAPackRefusesSymlinkAsset(t *testing.T) {
	dir := writeExtProject(t, extWebConfig)
	writeExtFile(t, dir, "src/main/assets/index.html", "<html/>\n")
	outside := writeExtFile(t, t.TempDir(), "outside.txt", "secret\n")
	if err := os.Symlink(outside, filepath.Join(dir, "src", "main", "assets", "linked.txt")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	if _, err := OTAKeygen(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := OTAPack(dir, t.TempDir(), 1, ""); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("pack with symlink asset error = %v, want symlink refusal", err)
	}
}

// writeTemplateSource builds a packable community template directory.
func writeTemplateSource(t *testing.T, manifest string) string {
	t.Helper()
	dir := t.TempDir()
	writeExtFile(t, dir, "tamk-template.json", manifest)
	writeExtFile(t, dir, "AndroidManifest.xml", "<manifest package=\"{{PACKAGE}}\"/>\n")
	writeExtFile(t, dir, "src/main/kotlin/MainActivity.kt", "package {{PACKAGE}}\n// {{NAME}}\n")
	writeExtFile(t, dir, "res/values/strings.xml", "<resources/>\n")
	writeExtFile(t, dir, "README.md", "# Template\n")
	return dir
}

const extTemplateManifest = `{"name":"acme/starter","version":"1.0.0","type":"ui_apk","framework":"xml","license":"MIT","author":"acme"}`

func packExtTemplate(t *testing.T) (packagePath, fingerprint string) {
	t.Helper()
	keyPath := filepath.Join(t.TempDir(), "author.key")
	fingerprint, err := TemplateKeygen(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	source := writeTemplateSource(t, extTemplateManifest)
	packagePath = filepath.Join(t.TempDir(), "starter.tamktmpl")
	if _, err := TemplatePack(source, keyPath, packagePath); err != nil {
		t.Fatal(err)
	}
	return packagePath, fingerprint
}

func TestTemplateKeygenAndPack(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "keys", "author.key")
	fingerprint, err := TemplateKeygen(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(fingerprint) != 64 {
		t.Errorf("fingerprint = %q, want 64 hex chars", fingerprint)
	}
	if _, err := hex.DecodeString(fingerprint); err != nil {
		t.Errorf("fingerprint is not hex: %v", err)
	}
	info, err := os.Stat(keyPath)
	if err != nil {
		t.Fatal(err)
	}
	// Windows has no Unix mode bits (it reports 0666); the 0600
	// restriction is a Unix/Termux guarantee.
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("template key mode = %o, want 600", info.Mode().Perm())
	}
	if _, err := TemplateKeygen(keyPath); err == nil {
		t.Errorf("second TemplateKeygen replaced the author key")
	}

	source := writeTemplateSource(t, extTemplateManifest)
	packagePath := filepath.Join(t.TempDir(), "starter.tamktmpl")
	got, err := TemplatePack(source, keyPath, packagePath)
	if err != nil {
		t.Fatal(err)
	}
	if got != packagePath {
		t.Errorf("TemplatePack returned %q, want %q", got, packagePath)
	}
	data, err := os.ReadFile(packagePath)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := verifyCommunityPackage(data)
	if err != nil {
		t.Fatal(err)
	}
	if verified.Fingerprint != fingerprint {
		t.Errorf("package fingerprint = %s, want keygen fingerprint %s", verified.Fingerprint, fingerprint)
	}
	if verified.Manifest.Name != "acme/starter" || verified.Manifest.Version != "1.0.0" || len(verified.Manifest.Files) != 4 {
		t.Errorf("manifest = %+v", verified.Manifest)
	}
	for _, file := range verified.Manifest.Files {
		sum := sha256.Sum256(verified.Files[file.Dest])
		if file.SHA256 != hex.EncodeToString(sum[:]) || file.Size != int64(len(verified.Files[file.Dest])) {
			t.Errorf("file %s hash/size = %s/%d, want %s/%d", file.Dest, file.SHA256, file.Size, hex.EncodeToString(sum[:]), len(verified.Files[file.Dest]))
		}
	}
}

func TestTemplatePackRefusals(t *testing.T) {
	keyPath := filepath.Join(t.TempDir(), "author.key")
	if _, err := TemplateKeygen(keyPath); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name     string
		manifest string
		extra    func(t *testing.T, dir string)
		wantSub  string
	}{
		{"uppercase name", `{"name":"Acme/Starter","version":"1.0.0","type":"ui_apk"}`, nil, "author/name"},
		{"name without author", `{"name":"starter","version":"1.0.0","type":"ui_apk"}`, nil, "author/name"},
		{"missing version", `{"name":"acme/starter","type":"ui_apk"}`, nil, "version and type"},
		{"missing type", `{"name":"acme/starter","version":"1.0.0"}`, nil, "version and type"},
		{"secret destination", extTemplateManifest, func(t *testing.T, dir string) {
			writeExtFile(t, dir, "secret/evil.txt", "x\n")
		}, "not allowed"},
		{"root script destination", extTemplateManifest, func(t *testing.T, dir string) {
			writeExtFile(t, dir, "evil.sh", "#!/bin/sh\n")
		}, "outside the allowed project layout"},
		{"symlink file", extTemplateManifest, func(t *testing.T, dir string) {
			outside := writeExtFile(t, t.TempDir(), "outside.kt", "package x\n")
			if err := os.Symlink(outside, filepath.Join(dir, "src", "main", "kotlin", "Linked.kt")); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
		}, "symlink"},
	}
	for _, tc := range cases {
		source := writeTemplateSource(t, tc.manifest)
		if tc.extra != nil {
			tc.extra(t, source)
		}
		out := filepath.Join(t.TempDir(), "out.tamktmpl")
		if _, err := TemplatePack(source, keyPath, out); err == nil || !strings.Contains(err.Error(), tc.wantSub) {
			t.Errorf("%s: error = %v, want substring %q", tc.name, err, tc.wantSub)
		}
	}
	if _, err := TemplatePack(t.TempDir(), keyPath, filepath.Join(t.TempDir(), "x.tamktmpl")); err == nil || !strings.Contains(err.Error(), "tamk-template.json") {
		t.Errorf("pack without manifest error = %v", err)
	}
}

func TestTemplateInstallTOFUAndList(t *testing.T) {
	packagePath, fingerprint := packExtTemplate(t)
	cfg := &config.Config{TAMKHome: t.TempDir()}
	ctx := context.Background()

	// First install without a confirmed fingerprint installs nothing.
	_, gotFingerprint, err := TemplateInstall(ctx, cfg, packagePath, "")
	if err == nil || !strings.Contains(err.Error(), "first install") {
		t.Fatalf("first install without fingerprint error = %v", err)
	}
	if gotFingerprint != fingerprint {
		t.Errorf("reported fingerprint = %s, want %s", gotFingerprint, fingerprint)
	}
	if _, err := os.Stat(filepath.Join(cfg.TAMKHome, "trusted-templates.json")); !os.IsNotExist(err) {
		t.Errorf("trust pin written before confirmation")
	}
	if lines := TemplateList(cfg); len(lines) != 0 {
		t.Errorf("TemplateList before install = %v", lines)
	}

	// A wrong fingerprint is refused.
	if _, _, err := TemplateInstall(ctx, cfg, packagePath, strings.Repeat("0", 64)); err == nil || !strings.Contains(err.Error(), "does not match") {
		t.Errorf("install with wrong fingerprint error = %v", err)
	}

	// The confirmed fingerprint pins and caches the package.
	manifest, _, err := TemplateInstall(ctx, cfg, packagePath, fingerprint)
	if err != nil {
		t.Fatal(err)
	}
	if manifest.Name != "acme/starter" || manifest.Version != "1.0.0" {
		t.Errorf("installed manifest = %+v", manifest)
	}
	trusted := loadTrustedTemplates(cfg)
	if trusted["acme/starter"] != fingerprint {
		t.Errorf("trusted pin = %v, want acme/starter -> %s", trusted, fingerprint)
	}
	cached := filepath.Join(cfg.TAMKHome, "community", "acme", "starter", "1.0.0", "package.tamktmpl")
	if _, err := os.Stat(cached); err != nil {
		t.Errorf("cached package missing: %v", err)
	}
	if lines := TemplateList(cfg); len(lines) != 1 || lines[0] != "acme/starter@1.0.0" {
		t.Errorf("TemplateList = %v, want [acme/starter@1.0.0]", lines)
	}

	// Later installs match the pin without a fingerprint argument.
	if _, _, err := TemplateInstall(ctx, cfg, packagePath, ""); err != nil {
		t.Errorf("reinstall against pin: %v", err)
	}
}

func TestTemplateInstallRefusesDifferentKeyAfterPin(t *testing.T) {
	packagePath, fingerprint := packExtTemplate(t)
	cfg := &config.Config{TAMKHome: t.TempDir()}
	ctx := context.Background()
	if _, _, err := TemplateInstall(ctx, cfg, packagePath, fingerprint); err != nil {
		t.Fatal(err)
	}
	// Same author/name, new key: the pin must refuse it even when the
	// caller passes the new fingerprint.
	otherKey := filepath.Join(t.TempDir(), "other.key")
	otherFingerprint, err := TemplateKeygen(otherKey)
	if err != nil {
		t.Fatal(err)
	}
	source := writeTemplateSource(t, `{"name":"acme/starter","version":"2.0.0","type":"ui_apk","framework":"xml"}`)
	otherPackage := filepath.Join(t.TempDir(), "starter2.tamktmpl")
	if _, err := TemplatePack(source, otherKey, otherPackage); err != nil {
		t.Fatal(err)
	}
	if _, _, err := TemplateInstall(ctx, cfg, otherPackage, otherFingerprint); err == nil || !strings.Contains(err.Error(), "different key than the pinned one") {
		t.Errorf("install under a different key error = %v, want pin refusal", err)
	}
	if lines := TemplateList(cfg); len(lines) != 1 || lines[0] != "acme/starter@1.0.0" {
		t.Errorf("TemplateList after refused install = %v", lines)
	}
}

// rebuildTemplateZip rewrites a package with one entry replaced,
// keeping the original manifest and signature.
func rebuildTemplateZip(t *testing.T, packagePath, entryName, replacement string) string {
	t.Helper()
	data, err := os.ReadFile(packagePath)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for _, entry := range reader.File {
		content := readZipEntry(entry, 1<<20)
		if entry.Name == entryName {
			content = []byte(replacement)
		}
		w, err := writer.Create(entry.Name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "tampered.tamktmpl")
	if err := os.WriteFile(path, out.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestTemplateInstallRefusesTamperedPackage(t *testing.T) {
	packagePath, fingerprint := packExtTemplate(t)
	cfg := &config.Config{TAMKHome: t.TempDir()}
	ctx := context.Background()

	tamperedFile := rebuildTemplateZip(t, packagePath, "src/main/kotlin/MainActivity.kt", "package evil\n")
	if _, _, err := TemplateInstall(ctx, cfg, tamperedFile, fingerprint); err == nil || !strings.Contains(err.Error(), "does not match its signed hash") {
		t.Errorf("tampered file error = %v, want hash refusal", err)
	}

	tamperedManifest := rebuildTemplateZip(t, packagePath, "tamk-template.json",
		`{"schemaVersion":1,"name":"acme/starter","version":"9.9.9","type":"ui_apk","files":[]}`)
	if _, _, err := TemplateInstall(ctx, cfg, tamperedManifest, fingerprint); err == nil || !strings.Contains(err.Error(), "signature does not verify") {
		t.Errorf("tampered manifest error = %v, want signature refusal", err)
	}
	if lines := TemplateList(cfg); len(lines) != 0 {
		t.Errorf("tampered packages were installed: %v", lines)
	}
}

// signedTemplatePackage crafts a package by hand so destinations and
// entry kinds the packer would never emit can be tested against the
// verifier.
func signedTemplatePackage(t *testing.T, manifest communityManifest, entries map[string]string, symlinkEntry string) []byte {
	t.Helper()
	_, private, err := ed25519.GenerateKey(bytes.NewReader(bytes.Repeat([]byte{7}, 64)))
	if err != nil {
		t.Fatal(err)
	}
	manifestData, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	sigJSON, err := json.Marshal(communitySignature{
		PublicKey: base64.StdEncoding.EncodeToString(private.Public().(ed25519.PublicKey)),
		Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(private, manifestData)),
	})
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	writer := zip.NewWriter(&out)
	for name, content := range entries {
		w, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(content)); err != nil {
			t.Fatal(err)
		}
	}
	if symlinkEntry != "" {
		header := &zip.FileHeader{Name: symlinkEntry, Method: zip.Deflate}
		header.SetMode(os.ModeSymlink | 0o777)
		w, err := writer.CreateHeader(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte("/etc/passwd")); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string][]byte{
		"tamk-template.json":     manifestData,
		"tamk-template.sig.json": sigJSON,
	} {
		w, err := writer.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestTemplateVerifyRefusesTraversalAndSymlink(t *testing.T) {
	content := "package x\n"
	sum := sha256.Sum256([]byte(content))
	for _, dest := range []string{"../evil.kt", "src/../../evil.kt", "/abs/evil.kt", "secret/evil.kt", `src\evil.kt`} {
		manifest := communityManifest{
			SchemaVersion: 1, Name: "acme/starter", Version: "1.0.0", Type: "ui_apk",
			Files: []communityFile{{Path: "payload.kt", Dest: dest, SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}},
		}
		data := signedTemplatePackage(t, manifest, map[string]string{"payload.kt": content}, "")
		if _, err := verifyCommunityPackage(data); err == nil || !strings.Contains(err.Error(), "not allowed") {
			t.Errorf("dest %q error = %v, want destination refusal", dest, err)
		}
	}

	manifest := communityManifest{
		SchemaVersion: 1, Name: "acme/starter", Version: "1.0.0", Type: "ui_apk",
		Files: []communityFile{{Path: "src/main/kotlin/Main.kt", Dest: "src/main/kotlin/Main.kt", SHA256: hex.EncodeToString(sum[:]), Size: int64(len(content))}},
	}
	data := signedTemplatePackage(t, manifest,
		map[string]string{"src/main/kotlin/Main.kt": content}, "src/main/kotlin/Linked.kt")
	if _, err := verifyCommunityPackage(data); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("symlink entry error = %v, want symlink refusal", err)
	}

	// An unsigned package is refused before anything is trusted.
	var unsigned bytes.Buffer
	writer := zip.NewWriter(&unsigned)
	w, _ := writer.Create("tamk-template.json")
	_, _ = w.Write([]byte(`{"name":"acme/starter","version":"1.0.0","type":"ui_apk"}`))
	_ = writer.Close()
	if _, err := verifyCommunityPackage(unsigned.Bytes()); err == nil || !strings.Contains(err.Error(), "unsigned") {
		t.Errorf("unsigned package error = %v", err)
	}
}

func TestTemplateCreateFromCommunity(t *testing.T) {
	packagePath, fingerprint := packExtTemplate(t)
	cfg := &config.Config{TAMKHome: t.TempDir()}
	if _, _, err := TemplateInstall(context.Background(), cfg, packagePath, fingerprint); err != nil {
		t.Fatal(err)
	}
	projectPath := filepath.Join(t.TempDir(), "MyApp")
	project, err := CreateFromCommunityTemplate(cfg, "acme/starter@1.0.0", projectPath, "MyApp", "acme")
	if err != nil {
		t.Fatal(err)
	}
	if project.PackageName != "com.acme.myapp" || project.TemplateOrigin == nil ||
		project.TemplateOrigin.Name != "acme/starter" || project.TemplateOrigin.Fingerprint != fingerprint {
		t.Errorf("created project = %+v origin %+v", project, project.TemplateOrigin)
	}
	main := readExtFile(t, filepath.Join(projectPath, "src", "main", "kotlin", "com", "acme", "myapp", "MainActivity.kt"))
	if !strings.Contains(main, "package com.acme.myapp") || !strings.Contains(main, "// MyApp") || strings.Contains(main, "{{") {
		t.Errorf("MainActivity.kt placeholders not substituted:\n%s", main)
	}
	manifest := readExtFile(t, filepath.Join(projectPath, "AndroidManifest.xml"))
	if !strings.Contains(manifest, `package="com.acme.myapp"`) {
		t.Errorf("manifest placeholder not substituted:\n%s", manifest)
	}
	configText := readExtFile(t, filepath.Join(projectPath, "tamk.config"))
	for _, want := range []string{`"template_origin"`, `"name": "acme/starter"`, fingerprint, `"profiles"`} {
		if !strings.Contains(configText, want) {
			t.Errorf("tamk.config missing %q:\n%s", want, configText)
		}
	}

	if _, err := CreateFromCommunityTemplate(cfg, "acme/starter@1.0.0", projectPath, "MyApp", "acme"); err == nil || !strings.Contains(err.Error(), "not empty") {
		t.Errorf("create into non-empty dir error = %v", err)
	}
	if _, err := CreateFromCommunityTemplate(cfg, "acme/missing@1.0.0", filepath.Join(t.TempDir(), "Other"), "Other", "acme"); err == nil || !strings.Contains(err.Error(), "not installed") {
		t.Errorf("create from uninstalled template error = %v", err)
	}
	if _, err := CreateFromCommunityTemplate(cfg, "starter", filepath.Join(t.TempDir(), "Other"), "Other", "acme"); err == nil || !strings.Contains(err.Error(), "author/name@version") {
		t.Errorf("create with bad reference error = %v", err)
	}
}

func TestOTAPackDefaultOutDirAndVerifyWithoutBundle(t *testing.T) {
	dir := writeExtProject(t, extWebConfig)
	writeExtFile(t, dir, "src/main/assets/index.html", "<html/>\n")
	publicKey, err := OTAKeygen(dir)
	if err != nil {
		t.Fatal(err)
	}
	written, err := OTAPack(dir, "", 1, "")
	if err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(dir, "dist", "ota", "manifest.json")
	if len(written) != 2 || written[0] != manifestPath {
		t.Fatalf("written = %v, want default dist/ota output", written)
	}
	// The manifest alone verifies; the bundle checksum is checked
	// only when the bundle sits next to it.
	lonely := filepath.Join(t.TempDir(), "manifest.json")
	if err := os.WriteFile(lonely, []byte(readExtFile(t, manifestPath)), 0o644); err != nil {
		t.Fatal(err)
	}
	payload, err := OTAVerify(lonely, publicKey)
	if err != nil {
		t.Fatal(err)
	}
	if payload.Sequence != 1 || payload.BundleURL != "bundle-1.zip" {
		t.Errorf("payload = %+v", payload)
	}
}
