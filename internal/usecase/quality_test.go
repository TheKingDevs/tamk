package usecase

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/tools"
)

func lintCodes(report LintReport) map[string]Finding {
	codes := map[string]Finding{}
	for _, finding := range report.Findings {
		codes[finding.Code] = finding
	}
	return codes
}

// writeLintProject builds a clean ui_apk project; tests then break
// one thing at a time.
func writeLintProject(t *testing.T, configJSON, manifest string) string {
	t.Helper()
	dir := writeExtProject(t, configJSON)
	if manifest != "" {
		writeExtFile(t, dir, "AndroidManifest.xml", manifest)
	}
	writeExtFile(t, dir, ".gitignore", "secret/\n*.keystore\n")
	return dir
}

const extCleanManifest = `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.acme.myapp">
    <application android:label="MyApp">
        <activity android:name=".MainActivity" android:exported="true">
            <intent-filter>
                <action android:name="android.intent.action.MAIN" />
            </intent-filter>
        </activity>
    </application>
</manifest>
`

func TestLintCleanProject(t *testing.T) {
	dir := writeLintProject(t, extUIConfig, extCleanManifest)
	report, err := LintProject(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK || len(report.Findings) != 0 {
		t.Errorf("clean project report = %+v, want ok with no findings", report)
	}
	if report.Project != "MyApp" || report.SchemaVersion != 1 {
		t.Errorf("report identity = %+v", report)
	}
}

func TestLintManifestFindings(t *testing.T) {
	manifest := `<?xml version="1.0" encoding="utf-8"?>
<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="com.other.app">
    <uses-permission android:name="android.permission.READ_SMS" />
    <uses-permission android:name="android.permission.INTERNET" />
    <application android:label="MyApp" android:debuggable="true" android:allowBackup="true" android:usesCleartextTraffic="true">
        <activity android:name=".MainActivity">
            <intent-filter>
                <action android:name="android.intent.action.MAIN" />
            </intent-filter>
        </activity>
        <service android:name=".SyncService" android:exported="true" />
    </application>
</manifest>
`
	dir := writeLintProject(t, extUIConfig, manifest)
	report, err := LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if report.OK {
		t.Errorf("report OK despite error findings: %+v", report.Findings)
	}
	codes := lintCodes(report)
	for code, severity := range map[string]string{
		"package-mismatch":     "error",
		"exported-missing":     "error",
		"debuggable":           "warning",
		"allow-backup":         "warning",
		"cleartext":            "warning",
		"sensitive-permission": "warning",
		"exported-no-filter":   "warning",
	} {
		finding, ok := codes[code]
		if !ok {
			t.Errorf("missing finding %s in %+v", code, report.Findings)
		} else if finding.Severity != severity {
			t.Errorf("finding %s severity = %s, want %s", code, finding.Severity, severity)
		}
	}
	if _, ok := codes["gitignore-secret"]; ok {
		t.Errorf("gitignore covers secrets but was flagged: %+v", report.Findings)
	}
}

func TestLintMissingAndMalformedManifest(t *testing.T) {
	dir := writeLintProject(t, extUIConfig, "")
	report, err := LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if report.OK || lintCodes(report)["manifest-missing"].Severity != "error" {
		t.Errorf("missing manifest report = %+v", report)
	}

	dir = writeLintProject(t, extUIConfig, "<manifest><application></manifest>\n")
	report, err = LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if report.OK || lintCodes(report)["manifest-xml"].Severity != "error" {
		t.Errorf("malformed manifest report = %+v", report)
	}

	dir = writeLintProject(t, extUIConfig, "<manifest package=\"com.acme.myapp\"></manifest>\n")
	report, err = LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if lintCodes(report)["application-missing"].Severity != "error" {
		t.Errorf("no-application report = %+v", report)
	}
}

func TestLintSDKAndStrictWarnings(t *testing.T) {
	lowTarget := strings.Replace(extUIConfig, `"target_sdk": 36`, `"target_sdk": 34`, 1)
	dir := writeLintProject(t, lowTarget, extCleanManifest)
	report, err := LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK || lintCodes(report)["target-sdk"].Severity != "warning" {
		t.Errorf("low target report = %+v, want warning but ok", report)
	}
	strict, err := LintProject(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if strict.OK {
		t.Errorf("strict lint passed with a warning: %+v", strict.Findings)
	}

	inverted := strings.Replace(extUIConfig, `"min_sdk": 24`, `"min_sdk": 37`, 1)
	dir = writeLintProject(t, inverted, extCleanManifest)
	report, err = LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if report.OK || lintCodes(report)["sdk-order"].Severity != "error" {
		t.Errorf("inverted SDK report = %+v", report)
	}
}

func TestLintSecretsAndXMLFiles(t *testing.T) {
	dir := writeLintProject(t, extUIConfig, extCleanManifest)
	if err := os.WriteFile(filepath.Join(dir, ".gitignore"), []byte("build/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeExtFile(t, dir, "res/layout/broken.xml", "<LinearLayout><TextView></LinearLayout>\n")
	report, err := LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	codes := lintCodes(report)
	if codes["gitignore-secret"].Severity != "warning" {
		t.Errorf("gitignore finding missing: %+v", report.Findings)
	}
	if codes["xml-malformed"].Severity != "error" || codes["xml-malformed"].File != "res/layout/broken.xml" {
		t.Errorf("xml finding = %+v", codes["xml-malformed"])
	}
	if report.OK {
		t.Errorf("malformed res XML did not fail lint")
	}

	// An unknown top-level field is refused at load, before lint
	// even runs: a secret field cannot hide in tamk.config.
	secretConfig := strings.Replace(extUIConfig, `"target_sdk": 36`, `"target_sdk": 36, "api_key": "abc123"`, 1)
	dir = writeLintProject(t, secretConfig, extCleanManifest)
	report, err = LintProject(dir, false)
	if err == nil || !strings.Contains(err.Error(), `unknown field "api_key" in tamk.config`) {
		t.Errorf("api_key config lint err = %v, want unknown-field refusal", err)
	}
	// The legacy debug_password still loads, and lint flags it.
	legacySecret := strings.Replace(extUIConfig, `"target_sdk": 36`, `"target_sdk": 36, "debug_password": "abc123"`, 1)
	dir = writeLintProject(t, legacySecret, extCleanManifest)
	report, err = LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if report.OK || lintCodes(report)["config-secret"].Severity != "error" {
		t.Errorf("config secret report = %+v", report)
	}
}

func TestLintWebAndOTAAndProfileKeystore(t *testing.T) {
	external := strings.Replace(extWebConfig, `"web_mode": "internal"`, `"web_mode": "external"`, 1)
	external = strings.Replace(external, "file:///android_asset/index.html", "http://example.com", 1)
	dir := writeLintProject(t, external, strings.ReplaceAll(extCleanManifest, "com.acme.myapp", "com.acme.myweb"))
	report, err := LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if lintCodes(report)["web-cleartext"].Severity != "warning" {
		t.Errorf("web cleartext finding missing: %+v", report.Findings)
	}

	key := base64.StdEncoding.EncodeToString(make([]byte, 91))
	otaConfig := strings.Replace(extWebConfig, `"target_sdk": 36`,
		`"target_sdk": 36, "ota": {"update_url": "http://updates.example.com/manifest.json", "public_key": "`+key+`"}`, 1)
	dir = writeLintProject(t, otaConfig, strings.ReplaceAll(extCleanManifest, "com.acme.myapp", "com.acme.myweb"))
	report, err = LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if lintCodes(report)["ota-cleartext"].Severity != "warning" {
		t.Errorf("ota cleartext finding missing: %+v", report.Findings)
	}

	profileConfig := strings.Replace(extUIConfig, `"target_sdk": 36`,
		`"target_sdk": 36, "profiles": {"staging": {"extends": "release", "keystore": "secret/staging.keystore"}}`, 1)
	dir = writeLintProject(t, profileConfig, extCleanManifest)
	report, err = LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if lintCodes(report)["profile-keystore"].Severity != "warning" {
		t.Errorf("profile keystore finding missing: %+v", report.Findings)
	}
	writeExtFile(t, dir, "secret/staging.keystore", "placeholder\n")
	report, err = LintProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := lintCodes(report)["profile-keystore"]; ok {
		t.Errorf("profile keystore still flagged after creation: %+v", report.Findings)
	}
}

// --- binary AndroidManifest.xml fixture -------------------------------

type binaryAttr struct {
	name      string
	rawValue  string // string value; empty for typed values
	dataType  byte
	dataValue uint32
}

func stringAttr(name, value string) binaryAttr {
	return binaryAttr{name: name, rawValue: value, dataType: 0x03}
}

func intAttr(name string, value int) binaryAttr {
	return binaryAttr{name: name, dataType: 0x10, dataValue: uint32(value)}
}

func boolAttr(name string, value bool) binaryAttr {
	data := uint32(0)
	if value {
		data = 0xffffffff
	}
	return binaryAttr{name: name, dataType: 0x12, dataValue: data}
}

// binaryManifest builds a minimal Android binary XML document with a
// UTF-8 string pool and start-element chunks, enough for the analyze
// parser to read identity, SDK levels, permissions and components.
func binaryManifest(elements []struct {
	name  string
	attrs []binaryAttr
}) []byte {
	poolIndex := map[string]uint32{}
	var pool []string
	index := func(s string) uint32 {
		if i, ok := poolIndex[s]; ok {
			return i
		}
		poolIndex[s] = uint32(len(pool))
		pool = append(pool, s)
		return poolIndex[s]
	}
	for _, element := range elements {
		index(element.name)
		for _, attr := range element.attrs {
			index(attr.name)
			if attr.rawValue != "" {
				index(attr.rawValue)
			}
		}
	}

	// String pool chunk.
	var poolData bytes.Buffer
	offsets := make([]uint32, len(pool))
	for i, s := range pool {
		offsets[i] = uint32(poolData.Len())
		poolData.WriteByte(byte(len(s))) // character count
		poolData.WriteByte(byte(len(s))) // byte count
		poolData.WriteString(s)
		poolData.WriteByte(0)
	}
	for poolData.Len()%4 != 0 {
		poolData.WriteByte(0)
	}
	const poolHeader = 28
	poolChunkSize := poolHeader + len(pool)*4 + poolData.Len()
	var out bytes.Buffer
	writeU16 := func(v uint16) { _ = binary.Write(&out, binary.LittleEndian, v) }
	writeU32 := func(v uint32) { _ = binary.Write(&out, binary.LittleEndian, v) }

	// File header placeholder; total size patched at the end.
	writeU16(0x0003)
	writeU16(8)
	writeU32(0)

	writeU16(0x0001)
	writeU16(poolHeader)
	writeU32(uint32(poolChunkSize))
	writeU32(uint32(len(pool))) // string count
	writeU32(0)                 // style count
	writeU32(1 << 8)            // UTF-8 flag
	writeU32(uint32(poolHeader + len(pool)*4))
	writeU32(0) // styles start
	for _, offset := range offsets {
		writeU32(offset)
	}
	out.Write(poolData.Bytes())

	for _, element := range elements {
		const headerSize = 16
		const attrExtSize = 20
		chunkSize := headerSize + attrExtSize + len(element.attrs)*20
		writeU16(0x0102)
		writeU16(headerSize)
		writeU32(uint32(chunkSize))
		writeU32(0)          // line number
		writeU32(0xffffffff) // comment
		writeU32(0xffffffff) // namespace
		writeU32(index(element.name))
		writeU16(attrExtSize) // attribute start, from attrExt
		writeU16(20)          // attribute size
		writeU16(uint16(len(element.attrs)))
		writeU16(0) // id index
		writeU16(0) // class index
		writeU16(0) // style index
		for _, attr := range element.attrs {
			writeU32(0xffffffff) // namespace
			writeU32(index(attr.name))
			if attr.rawValue != "" {
				writeU32(index(attr.rawValue))
			} else {
				writeU32(0xffffffff)
			}
			writeU16(8) // typed value size
			out.WriteByte(0)
			out.WriteByte(attr.dataType)
			if attr.dataType == 0x03 {
				writeU32(index(attr.rawValue))
			} else {
				writeU32(attr.dataValue)
			}
		}
	}

	data := out.Bytes()
	binary.LittleEndian.PutUint32(data[4:8], uint32(len(data)))
	return data
}

func writePackage(t *testing.T, name string, entries map[string][]byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for entryName, content := range entries {
		w, err := writer.Create(entryName)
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
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	return path
}

func extBinaryManifest() []byte {
	return binaryManifest([]struct {
		name  string
		attrs []binaryAttr
	}{
		{"manifest", []binaryAttr{stringAttr("package", "com.acme.myapp"), stringAttr("versionName", "1.2.3"), intAttr("versionCode", 7)}},
		{"uses-sdk", []binaryAttr{intAttr("minSdkVersion", 24), intAttr("targetSdkVersion", 36)}},
		{"uses-permission", []binaryAttr{stringAttr("name", "android.permission.INTERNET")}},
		{"uses-permission", []binaryAttr{stringAttr("name", "android.permission.CAMERA")}},
		{"application", []binaryAttr{boolAttr("debuggable", false)}},
		{"activity", []binaryAttr{stringAttr("name", ".MainActivity")}},
		{"activity", []binaryAttr{stringAttr("name", ".SettingsActivity")}},
		{"service", []binaryAttr{stringAttr("name", ".SyncService")}},
		{"provider", []binaryAttr{stringAttr("name", ".DataProvider")}},
	})
}

func TestAnalyzeAPKWithBinaryManifest(t *testing.T) {
	path := writePackage(t, "app.apk", map[string][]byte{
		"AndroidManifest.xml":          extBinaryManifest(),
		"classes.dex":                  []byte("dex\n035\x00fake-dex-body"),
		"classes2.dex":                 []byte("dex\n035\x00second"),
		"lib/arm64-v8a/libnative.so":   []byte("\x7fELF fake"),
		"res/layout/activity_main.xml": []byte("<LinearLayout/>"),
		"resources.arsc":               []byte("arsc"),
		"assets/index.html":            []byte("<html/>"),
		"META-INF/CERT.RSA":            []byte("cert"),
		"mapping.txt":                  []byte("com.acme.MyApp -> a:"),
		"kotlin/Unit.class":            []byte("class"),
	})
	report, err := AnalyzePackage(context.Background(), nil, nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if report.Kind != "apk" || report.File != "app.apk" || report.Size == 0 {
		t.Errorf("report identity = %+v", report)
	}
	if report.Package != "com.acme.myapp" || report.VersionName != "1.2.3" || report.VersionCode != 7 {
		t.Errorf("identity from binary manifest = %q %q %d", report.Package, report.VersionName, report.VersionCode)
	}
	if report.MinSDK != 24 || report.TargetSDK != 36 {
		t.Errorf("sdk levels = %d/%d, want 24/36", report.MinSDK, report.TargetSDK)
	}
	if report.Debuggable == nil || *report.Debuggable {
		t.Errorf("debuggable = %v, want explicit false", report.Debuggable)
	}
	if len(report.Permissions) != 2 {
		t.Errorf("permissions = %v", report.Permissions)
	}
	if report.Components["activity"] != 2 || report.Components["service"] != 1 || report.Components["provider"] != 1 {
		t.Errorf("components = %v", report.Components)
	}
	if report.DexCount != 2 {
		t.Errorf("dex count = %d, want 2", report.DexCount)
	}
	if len(report.NativeLibs) != 1 || report.NativeLibs[0] != "lib/arm64-v8a/libnative.so" {
		t.Errorf("native libs = %v", report.NativeLibs)
	}
	for _, category := range []string{"dex", "resources", "assets", "native", "manifest", "signature", "other"} {
		if _, ok := report.Categories[category]; !ok {
			t.Errorf("category %s missing from %v", category, report.Categories)
		}
	}
	mappingWarned := false
	for _, warning := range report.Warnings {
		if strings.Contains(warning, "mapping file") {
			mappingWarned = true
		}
	}
	if !mappingWarned {
		t.Errorf("mapping.txt inside the package was not warned about: %v", report.Warnings)
	}
}

func TestAnalyzeAABIsPartialWithoutBundletool(t *testing.T) {
	path := writePackage(t, "app.aab", map[string][]byte{
		"base/manifest/AndroidManifest.xml": []byte("<manifest/>"),
		"base/dex/classes.dex":              []byte("dex body"),
		"base/lib/arm64-v8a/libnative.so":   []byte("\x7fELF"),
		"base/assets/index.html":            []byte("<html/>"),
		"base/res/layout/main.xml":          []byte("<LinearLayout/>"),
	})
	report, err := AnalyzePackage(context.Background(), nil, nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if report.Kind != "aab" || !report.Partial {
		t.Errorf("aab report = %+v, want partial without bundletool", report)
	}
	if report.DexCount != 1 || len(report.NativeLibs) != 1 {
		t.Errorf("dex/native = %d/%v", report.DexCount, report.NativeLibs)
	}
	joined := strings.Join(report.Warnings, "\n")
	if !strings.Contains(joined, "bundle manifest details need the bundle tool") {
		t.Errorf("warnings = %v", report.Warnings)
	}
}

func TestAnalyzeRefusalsAndCorruptManifest(t *testing.T) {
	ctx := context.Background()
	if _, err := AnalyzePackage(ctx, nil, nil, filepath.Join(t.TempDir(), "missing.apk")); err == nil {
		t.Errorf("missing package analyzed without error")
	}
	zipPath := writePackage(t, "app.zip", map[string][]byte{"classes.dex": []byte("dex")})
	if _, err := AnalyzePackage(ctx, nil, nil, zipPath); err == nil || !strings.Contains(err.Error(), ".apk or .aab") {
		t.Errorf("zip extension error = %v", err)
	}
	notZip := writeExtFile(t, t.TempDir(), "app.apk", "this is not a zip archive")
	if _, err := AnalyzePackage(ctx, nil, nil, notZip); err == nil || !strings.Contains(err.Error(), "not a readable package") {
		t.Errorf("non-zip apk error = %v", err)
	}

	// A text manifest inside an APK is a partial result, not a crash.
	path := writePackage(t, "app.apk", map[string][]byte{
		"AndroidManifest.xml": []byte("<manifest package=\"com.acme.myapp\"/>"),
		"classes.dex":         []byte("dex body"),
	})
	report, err := AnalyzePackage(ctx, nil, nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Partial || !strings.Contains(strings.Join(report.Warnings, "\n"), "manifest could not be parsed") {
		t.Errorf("corrupt manifest report = %+v", report)
	}
	if report.DexCount != 1 {
		t.Errorf("dex count lost on partial report: %+v", report)
	}
}

func TestAnalyzeEntryCountCap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "many.apk")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	writer := zip.NewWriter(file)
	for i := 0; i < 20001; i++ {
		header := &zip.FileHeader{Name: fmt.Sprintf("assets/file-%d.txt", i), Method: zip.Store}
		if _, err := writer.CreateHeader(header); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := AnalyzePackage(context.Background(), nil, nil, path); err == nil || !strings.Contains(err.Error(), "above the analysis limit") {
		t.Errorf("entry cap error = %v", err)
	}
}

// fakeToolManager overrides only the tool lookups the quality
// surfaces use; every other method panics through the nil embed,
// which is the point: an unexpected lookup fails the test loudly.
type fakeToolManager struct {
	tools.ToolManager
	signer     string
	signerErr  error
	bundletool string
	bundleErr  error
	kotlinc    string
	kotlincErr error
	java       string
	javaErr    error
}

func (f *fakeToolManager) ApkSigner(context.Context) (string, error) { return f.signer, f.signerErr }
func (f *fakeToolManager) Bundletool(context.Context) (string, error) {
	return f.bundletool, f.bundleErr
}
func (f *fakeToolManager) KotlinCompiler(context.Context) (string, error) {
	return f.kotlinc, f.kotlincErr
}
func (f *fakeToolManager) Java(context.Context) (string, error) { return f.java, f.javaErr }

func writeFakeTool(t *testing.T, output string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake shell tools are not portable to Windows")
	}
	path := writeExtFile(t, t.TempDir(), "tool.sh", "#!/bin/sh\ncat <<'EOF'\n"+output+"\nEOF\n")
	if err := os.Chmod(path, 0o755); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestAnalyzeSignatureWithAndWithoutTool(t *testing.T) {
	path := writePackage(t, "app.apk", map[string][]byte{
		"AndroidManifest.xml": extBinaryManifest(),
		"classes.dex":         []byte("dex body"),
	})
	ctx := context.Background()

	signer := writeFakeTool(t, "Verified using v2 scheme (APK Signature Scheme v2): true\nSigner #1 certificate SHA-256 digest: abcd1234")
	report, err := AnalyzePackage(ctx, nil, &fakeToolManager{signer: signer}, path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(report.Signature, "v2 scheme") || !strings.Contains(report.Signature, "cert abcd1234") {
		t.Errorf("signature summary = %q", report.Signature)
	}
	if report.Partial {
		t.Errorf("verified apk reported partial: %+v", report)
	}

	report, err = AnalyzePackage(ctx, nil, &fakeToolManager{signerErr: errors.New("missing")}, path)
	if err != nil {
		t.Fatal(err)
	}
	if !report.Partial || !strings.Contains(strings.Join(report.Warnings, "\n"), "signature could not be verified") {
		t.Errorf("missing signer report = %+v, want partial with warning", report)
	}

	badSigner := writeFakeTool(t, "DOES NOT VERIFY")
	report, err = AnalyzePackage(ctx, nil, &fakeToolManager{signer: badSigner}, path)
	if err != nil {
		t.Fatal(err)
	}
	if report.Signature != "does not verify" {
		t.Errorf("bad signature summary = %q", report.Signature)
	}
}

func TestAnalyzeAABWithBundletoolDump(t *testing.T) {
	path := writePackage(t, "app.aab", map[string][]byte{
		"base/dex/classes.dex": []byte("dex body"),
	})
	// The shape bundletool prints: android:-prefixed attributes and
	// self-closing uses-permission elements on one line.
	dump := "<manifest xmlns:android=\"http://schemas.android.com/apk/res/android\" package=\"com.acme.myapp\" android:versionCode=\"7\" android:versionName=\"1.2.3\">\n" +
		"  <uses-permission android:name=\"android.permission.INTERNET\"/>\n</manifest>"
	bundletool := writeFakeTool(t, dump)
	report, err := AnalyzePackage(context.Background(), nil, &fakeToolManager{bundletool: bundletool}, path)
	if err != nil {
		t.Fatal(err)
	}
	if report.Partial {
		t.Errorf("aab with bundletool dump still partial: %+v", report)
	}
	if report.Package != "com.acme.myapp" || report.VersionCode != 7 || report.VersionName != "1.2.3" {
		t.Errorf("identity from dump = %q %d %q", report.Package, report.VersionCode, report.VersionName)
	}
	if len(report.Permissions) != 1 || report.Permissions[0] != "android.permission.INTERNET" {
		t.Errorf("permissions from dump = %v", report.Permissions)
	}
}

func TestProjectTestsWithoutTestSources(t *testing.T) {
	dir := writeExtProject(t, extUIConfig)
	result, err := RunProjectTests(context.Background(), &config.Config{}, nil, dir)
	if err == nil || !strings.Contains(err.Error(), "no tests found in src/test/kotlin or src/test/java") {
		t.Fatalf("error = %v, want clear no-tests error", err)
	}
	if !strings.Contains(err.Error(), "src/test/kotlin/com/acme/myapp/AppTest.kt") {
		t.Errorf("error does not show where tests belong: %v", err)
	}
	if result.Project != "MyApp" || result.OK {
		t.Errorf("result = %+v", result)
	}

	// An existing but empty test directory is the same clear error.
	if err := os.MkdirAll(filepath.Join(dir, "src", "test", "kotlin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := RunProjectTests(context.Background(), &config.Config{}, nil, dir); err == nil || !strings.Contains(err.Error(), "no tests found") {
		t.Errorf("empty test dir error = %v", err)
	}

	if _, err := RunProjectTests(context.Background(), &config.Config{}, nil, t.TempDir()); err == nil {
		t.Errorf("tests ran without a project")
	}
}

func TestProjectTestsMissingTools(t *testing.T) {
	dir := writeExtProject(t, extUIConfig)
	writeExtFile(t, dir, "src/test/kotlin/com/acme/myapp/AppTest.kt", "package com.acme.myapp\n")
	ctx := context.Background()

	noCompiler := &fakeToolManager{kotlincErr: errors.New("missing")}
	if _, err := RunProjectTests(ctx, &config.Config{}, noCompiler, dir); err == nil || !strings.Contains(err.Error(), "compiler is missing") {
		t.Errorf("missing kotlinc error = %v", err)
	}

	noJava := &fakeToolManager{kotlinc: "kotlinc", javaErr: errors.New("missing")}
	if _, err := RunProjectTests(ctx, &config.Config{}, noJava, dir); err == nil || !strings.Contains(err.Error(), "JDK 21 is required") {
		t.Errorf("missing java error = %v", err)
	}
}

func TestLintConsoleProjectSkipsAndroidRules(t *testing.T) {
	dir := writeExtProject(t, `{"type":"console","name":"MyCli","version":"1.0.0","company":"acme","package":"com.acme.mycli"}`)
	writeExtFile(t, dir, ".gitignore", "secret/\n*.keystore\n")
	report, err := LintProject(dir, true)
	if err != nil {
		t.Fatal(err)
	}
	if !report.OK || len(report.Findings) != 0 {
		t.Errorf("console lint = %+v, want clean without a manifest", report)
	}
}

func TestAnalyzeDebuggableTrue(t *testing.T) {
	manifest := binaryManifest([]struct {
		name  string
		attrs []binaryAttr
	}{
		{"manifest", []binaryAttr{stringAttr("package", "com.acme.myapp")}},
		{"application", []binaryAttr{boolAttr("debuggable", true)}},
	})
	path := writePackage(t, "app.apk", map[string][]byte{
		"AndroidManifest.xml": manifest,
		"classes.dex":         []byte("dex body"),
	})
	report, err := AnalyzePackage(context.Background(), nil, nil, path)
	if err != nil {
		t.Fatal(err)
	}
	if report.Debuggable == nil || !*report.Debuggable {
		t.Errorf("debuggable = %v, want explicit true", report.Debuggable)
	}
}
