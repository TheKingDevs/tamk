package usecase

import (
	"archive/zip"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/download"
)

// Finding is one lint result. Severity is error, warning or info.
type Finding struct {
	Code     string `json:"code"`
	Severity string `json:"severity"`
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message"`
	Help     string `json:"help,omitempty"`
}

type LintReport struct {
	SchemaVersion int       `json:"schemaVersion"`
	Project       string    `json:"project"`
	OK            bool      `json:"ok"`
	Findings      []Finding `json:"findings"`
}

// LintProject checks the project as written, without executing any
// of its code. It is tamk's own rule set, not Android Lint, and the
// output says so: claiming the official tool's coverage would be a
// false promise.
func LintProject(projectPath string, strict bool) (LintReport, error) {
	repo := filesystem.NewProjectRepository()
	project, err := repo.Load(context.Background(), projectPath)
	if err != nil {
		return LintReport{}, err
	}
	report := LintReport{SchemaVersion: 1, Project: project.Name, OK: true, Findings: []Finding{}}
	add := func(code, severity, file, message, help string) {
		report.Findings = append(report.Findings, Finding{Code: code, Severity: severity, File: file, Message: message, Help: help})
	}
	if project.Type != entity.ProjectTypeConsole {
		if project.MinSDK > project.TargetSDK && project.TargetSDK > 0 {
			add("sdk-order", "error", "tamk.config", fmt.Sprintf("min_sdk %d is above target_sdk %d", project.MinSDK, project.TargetSDK), "lower min_sdk or raise target_sdk")
		}
		if project.TargetSDK > 0 && project.TargetSDK < 35 {
			add("target-sdk", "warning", "tamk.config", fmt.Sprintf("target_sdk %d is below current store requirements", project.TargetSDK), "raise target_sdk and retest edge-to-edge behavior")
		}
		manifestPath := filepath.Join(projectPath, "AndroidManifest.xml")
		data, err := os.ReadFile(manifestPath)
		if err != nil {
			add("manifest-missing", "error", "AndroidManifest.xml", "AndroidManifest.xml is missing", "restore it from the template or recreate the project")
		} else {
			lintManifest(data, project, add)
		}
		lintXMLFiles(projectPath, add)
	}
	if project.Type == entity.ProjectTypeWebApp && project.WebMode == entity.WebContentExternal {
		if strings.HasPrefix(project.WebURL, "http://") {
			add("web-cleartext", "warning", "tamk.config", "web_url uses http; the site and its cookies travel unencrypted", "use the https URL")
		}
	}
	if project.OTA != nil && strings.HasPrefix(project.OTA.UpdateURL, "http://") {
		add("ota-cleartext", "warning", "tamk.config", "ota.update_url uses http; release builds refuse OTA over http", "serve the manifest and bundle over https")
	}
	for _, name := range project.SortedProfileNames() {
		profile, err := project.ResolveBuildProfile(name, false)
		if err != nil {
			add("profile-invalid", "error", "tamk.config", err.Error(), "fix the profile definition")
			continue
		}
		if profile.Keystore != "" {
			if _, err := os.Stat(filepath.Join(projectPath, filepath.FromSlash(profile.Keystore))); err != nil {
				add("profile-keystore", "warning", "tamk.config", fmt.Sprintf("profile %q keystore %s does not exist yet", name, profile.Keystore), "create it before building that profile")
			}
		}
	}
	lintSecrets(projectPath, add)
	lintSources(projectPath, project, add)
	for _, finding := range report.Findings {
		if finding.Severity == "error" || (strict && finding.Severity == "warning") {
			report.OK = false
		}
	}
	return report, nil
}

func lintManifest(data []byte, project *entity.Project, add func(code, severity, file, message, help string)) {
	root, err := parseManifest(data)
	if err != nil {
		add("manifest-xml", "error", "AndroidManifest.xml", "AndroidManifest.xml is not well-formed XML: "+err.Error(), "fix the XML syntax")
		return
	}
	if pkg := root.attr("package"); pkg != "" && pkg != project.PackageName {
		add("package-mismatch", "error", "AndroidManifest.xml", fmt.Sprintf("manifest package %s does not match tamk.config package %s", pkg, project.PackageName), "rename both together, including source directories")
	}
	app := root.child(componentApplication)
	if app == nil {
		add("application-missing", "error", "AndroidManifest.xml", "the manifest declares no application element", "restore the application element from the template")
		return
	}
	if app.attr("android:debuggable") == attrTrue {
		add("debuggable", "warning", "AndroidManifest.xml", "android:debuggable is true; distribution builds force it off, debug builds keep it", "remove the attribute and use --debug for debuggable builds")
	}
	if app.attr("android:allowBackup") == attrTrue {
		add("allow-backup", "warning", "AndroidManifest.xml", "android:allowBackup is true; app data can be extracted through backup", "set it to false unless backup is a deliberate feature")
	}
	if app.attr("android:usesCleartextTraffic") == attrTrue {
		add("cleartext", "warning", "AndroidManifest.xml", "cleartext traffic is enabled for the whole app", "prefer https, or scope the exception in a network security config")
	}
	for _, child := range root.Children {
		if child.Name == "uses-permission" {
			name := child.attr("android:name")
			if name == "android.permission.READ_SMS" || name == "android.permission.SEND_SMS" ||
				name == "android.permission.READ_CALL_LOG" || name == "android.permission.ACCESS_BACKGROUND_LOCATION" {
				add("sensitive-permission", "warning", "AndroidManifest.xml", "sensitive permission declared: "+name, "stores review these closely; keep only what the app truly needs")
			}
		}
	}
	for _, child := range app.Children {
		switch child.Name {
		case componentActivity, componentActivityAlias, componentService, componentReceiver:
			if child.child("intent-filter") != nil && child.attr("android:exported") == "" {
				add("exported-missing", "error", "AndroidManifest.xml", child.Name+" "+child.attr("android:name")+" has an intent-filter but no android:exported", "declare android:exported explicitly")
			}
			if child.attr("android:exported") == attrTrue && child.child("intent-filter") == nil && child.Name != componentActivity {
				add("exported-no-filter", "warning", "AndroidManifest.xml", child.Name+" "+child.attr("android:name")+" is exported without an intent-filter", "export only components other apps must reach")
			}
		}
	}
}

func lintXMLFiles(projectPath string, add func(code, severity, file, message, help string)) {
	resDir := filepath.Join(projectPath, "res")
	_ = filepath.Walk(resDir, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 || !strings.HasSuffix(path, ".xml") {
			return nil
		}
		data, err := os.ReadFile(path) // #nosec G304,G122 -- walking the project's own res directory; symlinks are skipped earlier in this walk
		if err != nil {
			return nil
		}
		if _, err := parseManifest(data); err != nil {
			rel, _ := filepath.Rel(projectPath, path)
			add("xml-malformed", "error", filepath.ToSlash(rel), "not well-formed XML: "+err.Error(), "fix the XML syntax")
		}
		return nil
	})
}

// lintSources applies the source rules that make sense for both
// languages without pretending to be Android Lint: recorded
// language vs the files on disk, Java file/class and package
// shape, cleartext URLs, and debug output that would ship.
func lintSources(projectPath string, project *entity.Project, add func(code, severity, file, message, help string)) {
	var kotlinFiles, javaFiles []string
	if project.Type == entity.ProjectTypeConsole {
		srcDir := filepath.Join(projectPath, "src")
		for _, f := range collectSourcesByExt(srcDir, ".kt") {
			if !strings.Contains(filepath.ToSlash(f), "/src/test/") {
				kotlinFiles = append(kotlinFiles, f)
			}
		}
		for _, f := range collectSourcesByExt(srcDir, ".java") {
			if !strings.Contains(filepath.ToSlash(f), "/src/test/") {
				javaFiles = append(javaFiles, f)
			}
		}
	} else {
		sources := discoverProjectSources(projectPath,
			filepath.Join(projectPath, "src", "main", "kotlin"))
		kotlinFiles, javaFiles = sources.kotlin, sources.java
	}
	if len(kotlinFiles)+len(javaFiles) > 0 {
		switch project.Language {
		case entity.LanguageJava:
			if len(javaFiles) == 0 {
				add("language-mismatch", "warning", "tamk.config",
					"language is java but no Java sources were found",
					"add sources under src/main/java or set language to kotlin/mixed")
			} else if len(kotlinFiles) > 0 && project.Type != entity.ProjectTypeWebApp &&
				project.UIFramework != entity.UIFrameworkCompose {
				add("language-mismatch", "warning", "tamk.config",
					"language is java but Kotlin sources are present; the build compiles both (mixed)",
					"set language to mixed so the config matches the sources")
			}
		case entity.LanguageMixed:
			if len(javaFiles) == 0 || len(kotlinFiles) == 0 {
				add("language-mismatch", "info", "tamk.config",
					"language is mixed but only one language has sources",
					"add the other language or record the single language")
			}
		default:
			if len(kotlinFiles) == 0 && len(javaFiles) > 0 {
				add("language-mismatch", "warning", "tamk.config",
					"language is kotlin but only Java sources were found; the build compiles them as Java",
					"set language to java so the config matches the sources")
			}
		}
	}
	scan := func(files []string, java bool) {
		for _, file := range files {
			data, err := os.ReadFile(file) // #nosec G304 -- project sources discovered above
			if err != nil {
				continue
			}
			rel, _ := filepath.Rel(projectPath, file)
			rel = filepath.ToSlash(rel)
			text := string(data)
			if java {
				if !strings.Contains(text, "package ") {
					add("java-package", "warning", rel,
						"Java source has no package declaration",
						"declare the project package (or a subpackage) at the top")
				}
				base := strings.TrimSuffix(filepath.Base(file), ".java")
				if strings.Contains(text, "public class ") &&
					!strings.Contains(text, "public class "+base) &&
					!strings.Contains(text, "public final class "+base) &&
					!strings.Contains(text, "public abstract class "+base) {
					add("java-class-file", "error", rel,
						"public class name does not match the file name "+base+".java",
						"rename the class or the file so they match")
				}
				if strings.Contains(text, "printStackTrace()") {
					add("print-stack-trace", "warning", rel,
						"printStackTrace() writes to stderr and is lost in release",
						"log through TamkLog instead")
				}
			}
			if strings.Contains(text, "\"http://") && !strings.Contains(text, "http://schemas.android.com") {
				add("source-cleartext", "warning", rel,
					"hardcoded http:// URL in source; traffic would be unencrypted",
					"use https, or scope a deliberate exception in the network security config")
			}
			if project.Type != entity.ProjectTypeConsole {
				if strings.Contains(text, "System.out.") || strings.Contains(text, "System.err.") {
					add("system-out", "warning", rel,
						"System.out/System.err output is not captured by 'tamk logs'",
						"log through TamkLog instead")
				}
				if strings.Contains(text, "Log.d(") || strings.Contains(text, "Log.v(") {
					add("debug-log", "info", rel,
						"debug/verbose Log calls are stripped from distribution builds",
						"use TamkLog for records that must survive release")
				}
			}
		}
	}
	scan(kotlinFiles, false)
	scan(javaFiles, true)
}

func lintSecrets(projectPath string, add func(code, severity, file, message, help string)) {
	gitignore, _ := os.ReadFile(filepath.Join(projectPath, ".gitignore"))
	ignored := string(gitignore)
	for _, required := range []string{"secret/", "*.keystore"} {
		if !strings.Contains(ignored, required) {
			add("gitignore-secret", "warning", ".gitignore", ".gitignore does not cover "+required, "add secret/ and *.keystore so signing keys are never committed")
			break
		}
	}
	configData, err := os.ReadFile(filepath.Join(projectPath, "tamk.config"))
	if err == nil {
		text := strings.ToLower(string(configData))
		for _, marker := range []string{"password", "api_key", "apikey", "secret_key", "private_key"} {
			if strings.Contains(text, marker) {
				add("config-secret", "error", "tamk.config", "tamk.config appears to contain a secret field ("+marker+")", "secrets belong on the server or in the environment, never in the project config")
				break
			}
		}
	}
}

// AnalyzeReport describes one APK or AAB without installing it.
type AnalyzeReport struct {
	SchemaVersion int              `json:"schemaVersion"`
	File          string           `json:"file"`
	Kind          string           `json:"kind"`
	Size          int64            `json:"size"`
	Partial       bool             `json:"partial"`
	Package       string           `json:"package,omitempty"`
	VersionName   string           `json:"versionName,omitempty"`
	VersionCode   int              `json:"versionCode,omitempty"`
	MinSDK        int              `json:"minSdk,omitempty"`
	TargetSDK     int              `json:"targetSdk,omitempty"`
	Debuggable    *bool            `json:"debuggable,omitempty"`
	Permissions   []string         `json:"permissions,omitempty"`
	Components    map[string]int   `json:"components,omitempty"`
	NativeLibs    []string         `json:"nativeLibs,omitempty"`
	Categories    map[string]int64 `json:"categories"`
	DexCount      int              `json:"dexCount"`
	Signature     string           `json:"signature,omitempty"`
	Warnings      []string         `json:"warnings,omitempty"`
}

// AnalyzePackage streams the archive: entries are counted and sized
// without extracting anything to disk, with caps on entry count and
// uncompressed size because the input is untrusted.
func AnalyzePackage(ctx context.Context, cfg *config.Config, manager tools.ToolManager, path string) (AnalyzeReport, error) {
	info, err := os.Stat(path)
	if err != nil {
		return AnalyzeReport{}, err
	}
	kind := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if kind != "apk" && kind != "aab" {
		return AnalyzeReport{}, fmt.Errorf("analyze expects an .apk or .aab file, got %s", filepath.Base(path))
	}
	reader, err := zip.OpenReader(path)
	if err != nil {
		return AnalyzeReport{}, fmt.Errorf("%s is not a readable package: %w", filepath.Base(path), err)
	}
	defer reader.Close()
	if len(reader.File) > 20000 {
		return AnalyzeReport{}, fmt.Errorf("package has %d entries, above the analysis limit", len(reader.File))
	}
	report := AnalyzeReport{
		SchemaVersion: 1,
		File:          filepath.Base(path),
		Kind:          kind,
		Size:          info.Size(),
		Categories:    map[string]int64{},
		Components:    map[string]int{},
	}
	var totalUncompressed int64
	var manifestData []byte
	for _, entry := range reader.File {
		if entry.UncompressedSize64 > 512<<20 {
			report.Warnings = append(report.Warnings, "entry "+entry.Name+" is unusually large uncompressed")
		}
		totalUncompressed += int64(entry.UncompressedSize64) // #nosec G115 -- capped by the total check below
		if totalUncompressed > 2<<30 {
			return AnalyzeReport{}, fmt.Errorf("package expands beyond the analysis limit")
		}
		category := analyzeCategory(entry.Name)
		report.Categories[category] += int64(entry.CompressedSize64) // #nosec G115 -- sizes fit int64
		if strings.HasSuffix(entry.Name, ".dex") && (strings.HasPrefix(entry.Name, "classes") || strings.Contains(entry.Name, "/dex/")) {
			report.DexCount++
		}
		if strings.HasPrefix(entry.Name, "lib/") || strings.Contains(entry.Name, "/lib/") {
			if strings.HasSuffix(entry.Name, ".so") {
				report.NativeLibs = append(report.NativeLibs, entry.Name)
			}
		}
		if entry.Name == "AndroidManifest.xml" && kind == "apk" {
			manifestData = readZipEntry(entry, 8<<20)
		}
		if strings.HasSuffix(entry.Name, "mapping.txt") {
			report.Warnings = append(report.Warnings, "a R8 mapping file is inside the package; never publish it")
		}
	}
	sort.Strings(report.NativeLibs)
	if kind == "apk" && manifestData != nil {
		if err := parseBinaryManifest(manifestData, &report); err != nil {
			report.Partial = true
			report.Warnings = append(report.Warnings, "manifest could not be parsed: "+err.Error())
		}
	}
	if kind == "aab" {
		report.Partial = true
		report.Warnings = append(report.Warnings, "bundle manifest details need the bundle tool; sizes and categories are exact")
		if manager != nil {
			if bundletool, err := manager.Bundletool(ctx); err == nil {
				if dump := runAnalyzeTool(ctx, toolArgv(bundletool), "dump", "manifest", "--bundle", path); dump != "" {
					parseBundleManifestDump(dump, &report)
					report.Partial = false
					report.Warnings = nil
				}
			}
		}
	}
	if manager != nil && kind == "apk" {
		if signer, err := manager.ApkSigner(ctx); err == nil {
			out := runAnalyzeTool(ctx, toolArgv(signer), "verify", "--verbose", "--print-certs", path)
			report.Signature = summarizeSignature(out)
		}
		if report.Signature == "" {
			report.Partial = true
			report.Warnings = append(report.Warnings, "signature could not be verified here; run 'tamk setup' for the signing tool")
		}
	}
	return report, nil
}

func analyzeCategory(name string) string {
	switch {
	case strings.HasSuffix(name, ".dex"):
		return "dex"
	case strings.HasPrefix(name, "res/") || strings.Contains(name, "/res/") || name == "resources.arsc" || strings.HasSuffix(name, "resources.pb"):
		return "resources"
	case strings.HasPrefix(name, "assets/") || strings.Contains(name, "/assets/"):
		return "assets"
	case strings.HasPrefix(name, "lib/") || strings.Contains(name, "/lib/"):
		return "native"
	case strings.HasSuffix(name, "AndroidManifest.xml"):
		return "manifest"
	case strings.HasPrefix(name, "META-INF/"):
		return "signature"
	default:
		return "other"
	}
}

func readZipEntry(entry *zip.File, limit int64) []byte {
	rc, err := entry.Open()
	if err != nil {
		return nil
	}
	defer rc.Close()
	data, _ := io.ReadAll(io.LimitReader(rc, limit))
	return data
}

func runAnalyzeTool(ctx context.Context, argv []string, args ...string) string {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	full := append(append([]string(nil), argv...), args...)
	cmd := exec.CommandContext(ctx, full[0], full[1:]...) // #nosec G204 -- resolved build tool, fixed argv
	out, err := cmd.CombinedOutput()
	if err != nil && len(out) == 0 {
		return ""
	}
	return string(out)
}

func summarizeSignature(out string) string {
	if out == "" {
		return ""
	}
	var schemes []string
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if strings.Contains(line, "Verified using v") && strings.Contains(line, "scheme") && strings.HasSuffix(line, "true") {
			schemes = append(schemes, strings.TrimSuffix(strings.TrimPrefix(line, "Verified using "), ": true"))
		}
		if strings.Contains(line, "SHA-256 digest:") {
			schemes = append(schemes, "cert "+strings.TrimSpace(strings.SplitN(line, ":", 2)[1]))
		}
	}
	if len(schemes) == 0 {
		if strings.Contains(out, "DOES NOT VERIFY") {
			return "does not verify"
		}
		return ""
	}
	return strings.Join(schemes, "; ")
}

func parseBundleManifestDump(dump string, report *AnalyzeReport) {
	// bundletool prints the proto manifest as XML-ish text; values
	// are quoted attributes, possibly last on the line before ">".
	attr := func(line, key string) string {
		idx := strings.Index(line, key)
		if idx < 0 {
			return ""
		}
		rest := line[idx+len(key):]
		if strings.HasPrefix(rest, "\"") {
			rest = rest[1:]
			if end := strings.Index(rest, "\""); end >= 0 {
				return rest[:end]
			}
			return rest
		}
		fields := strings.FieldsFunc(rest, func(r rune) bool {
			return r == ' ' || r == '\t' || r == '>' || r == '/'
		})
		if len(fields) == 0 {
			return ""
		}
		return fields[0]
	}
	for _, line := range strings.Split(dump, "\n") {
		line = strings.TrimSpace(line)
		if value := attr(line, "package="); value != "" && report.Package == "" {
			report.Package = value
		}
		if value := attr(line, "versionName="); value != "" {
			report.VersionName = value
		}
		if value := attr(line, "versionCode="); value != "" {
			report.VersionCode, _ = strconv.Atoi(value)
		}
		if value := attr(line, "minSdkVersion="); value != "" {
			report.MinSDK, _ = strconv.Atoi(value)
		}
		if value := attr(line, "targetSdkVersion="); value != "" {
			report.TargetSDK, _ = strconv.Atoi(value)
		}
		if strings.Contains(line, "uses-permission") {
			if value := attr(line, "name="); value != "" {
				report.Permissions = append(report.Permissions, value)
			}
		}
	}
}

// parseBinaryManifest reads the Android binary XML format far enough
// for package identity, SDK levels, permissions and component
// counts. It is a reader for untrusted input: every offset is
// bounds-checked and malformed input is an error, never a panic.
func parseBinaryManifest(data []byte, report *AnalyzeReport) error {
	if len(data) < 8 || binary.LittleEndian.Uint16(data[0:2]) != 0x0003 {
		return fmt.Errorf("not a binary AndroidManifest.xml")
	}
	var stringsPool []string
	offset := 8
	for offset+8 <= len(data) {
		chunkType := binary.LittleEndian.Uint16(data[offset : offset+2])
		headerSize := int(binary.LittleEndian.Uint16(data[offset+2 : offset+4]))
		chunkSize := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		if chunkSize < 8 || offset+chunkSize > len(data) {
			return fmt.Errorf("corrupt chunk at offset %d", offset)
		}
		chunk := data[offset : offset+chunkSize]
		switch chunkType {
		case 0x0001: // string pool
			pool, err := parseStringPool(chunk, headerSize)
			if err != nil {
				return err
			}
			stringsPool = pool
		case 0x0102: // start element
			parseStartElement(chunk, headerSize, stringsPool, report)
		}
		offset += chunkSize
	}
	return nil
}

func parseStringPool(chunk []byte, headerSize int) ([]string, error) {
	if len(chunk) < 28 {
		return nil, fmt.Errorf("short string pool")
	}
	count := int(binary.LittleEndian.Uint32(chunk[8:12]))
	flags := binary.LittleEndian.Uint32(chunk[16:20])
	stringsStart := int(binary.LittleEndian.Uint32(chunk[20:24]))
	utf8Pool := flags&(1<<8) != 0
	offsetsAt := headerSize
	if offsetsAt+count*4 > len(chunk) || stringsStart > len(chunk) {
		return nil, fmt.Errorf("string pool offsets out of range")
	}
	pool := make([]string, count)
	for i := 0; i < count; i++ {
		rel := int(binary.LittleEndian.Uint32(chunk[offsetsAt+i*4 : offsetsAt+i*4+4]))
		at := stringsStart + rel
		if at < 0 || at >= len(chunk) {
			pool[i] = ""
			continue
		}
		if utf8Pool {
			pool[i] = readUTF8PoolString(chunk[at:])
		} else {
			pool[i] = readUTF16PoolString(chunk[at:])
		}
	}
	return pool, nil
}

func readUTF8PoolString(data []byte) string {
	if len(data) < 2 {
		return ""
	}
	pos := 0
	readLen := func() int {
		if pos >= len(data) {
			return 0
		}
		value := int(data[pos])
		pos++
		if value&0x80 != 0 && pos < len(data) {
			value = ((value & 0x7f) << 8) | int(data[pos])
			pos++
		}
		return value
	}
	_ = readLen() // character count
	byteLen := readLen()
	if pos+byteLen > len(data) {
		byteLen = len(data) - pos
	}
	if byteLen < 0 {
		return ""
	}
	return string(data[pos : pos+byteLen])
}

func readUTF16PoolString(data []byte) string {
	if len(data) < 2 {
		return ""
	}
	length := int(binary.LittleEndian.Uint16(data[0:2]))
	pos := 2
	if length&0x8000 != 0 {
		if len(data) < 4 {
			return ""
		}
		length = ((length & 0x7fff) << 16) | int(binary.LittleEndian.Uint16(data[2:4]))
		pos = 4
	}
	if pos+length*2 > len(data) {
		length = (len(data) - pos) / 2
	}
	units := make([]uint16, length)
	for i := 0; i < length; i++ {
		units[i] = binary.LittleEndian.Uint16(data[pos+i*2 : pos+i*2+2])
	}
	return string(utf16.Decode(units))
}

func poolString(pool []string, index uint32) string {
	if index == 0xffffffff || int(index) >= len(pool) {
		return ""
	}
	return pool[index]
}

func parseStartElement(chunk []byte, headerSize int, pool []string, report *AnalyzeReport) {
	// ResXMLTree_node (16 bytes) + ResXMLTree_attrExt (20 bytes).
	if len(chunk) < headerSize+20 {
		return
	}
	ext := chunk[headerSize:]
	if len(ext) < 20 {
		return
	}
	name := poolString(pool, binary.LittleEndian.Uint32(ext[4:8]))
	attributeStart := int(binary.LittleEndian.Uint16(ext[8:10]))
	attributeSize := int(binary.LittleEndian.Uint16(ext[10:12]))
	attributeCount := int(binary.LittleEndian.Uint16(ext[12:14]))
	attrs := map[string]string{}
	for i := 0; i < attributeCount; i++ {
		at := headerSize + attributeStart + i*attributeSize
		if attributeSize < 20 || at+20 > len(chunk) {
			break
		}
		attr := chunk[at : at+20]
		attrName := poolString(pool, binary.LittleEndian.Uint32(attr[4:8]))
		rawValue := poolString(pool, binary.LittleEndian.Uint32(attr[8:12]))
		dataType := attr[15]
		dataValue := binary.LittleEndian.Uint32(attr[16:20])
		value := rawValue
		if value == "" {
			switch dataType {
			case 0x03: // string
				value = poolString(pool, dataValue)
			case 0x10, 0x11: // int dec/hex
				value = strconv.Itoa(int(int32(dataValue))) // #nosec G115 -- manifest ints are signed 32-bit
			case 0x12: // boolean
				if dataValue != 0 {
					value = attrTrue
				} else {
					value = attrFalse
				}
			}
		}
		attrs[attrName] = value
	}
	switch name {
	case "manifest":
		report.Package = attrs["package"]
		report.VersionName = attrs["versionName"]
		report.VersionCode, _ = strconv.Atoi(attrs["versionCode"])
	case "uses-sdk":
		report.MinSDK, _ = strconv.Atoi(attrs["minSdkVersion"])
		report.TargetSDK, _ = strconv.Atoi(attrs["targetSdkVersion"])
	case "uses-permission", "uses-permission-sdk-23":
		if permission := attrs["name"]; permission != "" {
			report.Permissions = append(report.Permissions, permission)
		}
	case componentApplication:
		if value, ok := attrs["debuggable"]; ok {
			debuggable := value == attrTrue
			report.Debuggable = &debuggable
		}
	case componentActivity, componentActivityAlias, componentService, componentReceiver, componentProvider:
		report.Components[name]++
	}
}

// JUnit console runner pin. The digest is computed from the artifact
// served by Maven Central; bumping the version requires recomputing.
const (
	junitConsoleVersion = "1.11.4"
	junitConsoleURL     = "https://repo1.maven.org/maven2/org/junit/platform/junit-platform-console-standalone/" + junitConsoleVersion + "/junit-platform-console-standalone-" + junitConsoleVersion + ".jar"
	junitConsoleSHA256  = "b016ef6b1c3454d6d7c2c88ce081dabf289699686af6622d6e4e2e1b54b4a2fc"
)

type ProjectTestResult struct {
	SchemaVersion int    `json:"schemaVersion"`
	Project       string `json:"project"`
	OK            bool   `json:"ok"`
	Output        string `json:"output"`
	// Confinement is the note naming how the test JVM ran:
	// Landlock-confined on the Gecko line's Linux, unconfined
	// (and named as such) where confinement is unavailable.
	// Empty when the platform makes no claim.
	Confinement string `json:"confinement,omitempty"`
}

// RunProjectTests compiles main and test sources (Kotlin, Java or
// both) with the project classpath and runs JUnit 5 tests on the
// JVM. Tests execute project code, so the compilers and the test
// JVM run with the allowlisted environment and a scratch home
// (see child_run.go); on Linux the Gecko line also
// Landlock-confines them to the project and the scratch, and the
// result note names the confinement that actually applied. Code
// that calls Android APIs at runtime hits the platform stubs and
// fails; instrumented tests need a device and are not faked here.
func RunProjectTests(ctx context.Context, cfg *config.Config, manager tools.ToolManager, projectPath string) (ProjectTestResult, error) {
	repo := filesystem.NewProjectRepository()
	project, err := repo.Load(ctx, projectPath)
	if err != nil {
		return ProjectTestResult{}, err
	}
	result := ProjectTestResult{SchemaVersion: 1, Project: project.Name}
	pkgPath := strings.ReplaceAll(project.PackageName, ".", "/")
	testKotlin := collectSourcesByExt(filepath.Join(projectPath, "src", "test", "kotlin"), ".kt")
	testJava := collectSourcesByExt(filepath.Join(projectPath, "src", "test", "java"), ".java")
	// Test sources may also sit in the other language root.
	testKotlin = append(testKotlin, collectSourcesByExt(filepath.Join(projectPath, "src", "test", "java"), ".kt")...)
	testJava = append(testJava, collectSourcesByExt(filepath.Join(projectPath, "src", "test", "kotlin"), ".java")...)
	if len(testKotlin)+len(testJava) == 0 {
		return result, fmt.Errorf("no tests found in src/test/kotlin or src/test/java: add JUnit 5 tests there, for example src/test/java/%s/AppTest.java or src/test/kotlin/%s/AppTest.kt", pkgPath, pkgPath)
	}
	var mainKotlin, mainJava []string
	if project.Type == entity.ProjectTypeConsole {
		srcDir := filepath.Join(projectPath, "src")
		for _, f := range collectSourcesByExt(srcDir, ".kt") {
			if !strings.Contains(filepath.ToSlash(f), "/src/test/") {
				mainKotlin = append(mainKotlin, f)
			}
		}
		for _, f := range collectSourcesByExt(srcDir, ".java") {
			if !strings.Contains(filepath.ToSlash(f), "/src/test/") {
				mainJava = append(mainJava, f)
			}
		}
	} else {
		sources := discoverProjectSources(projectPath,
			filepath.Join(projectPath, "src", "main", "kotlin"))
		mainKotlin, mainJava = sources.kotlin, sources.java
	}
	needsKotlin := len(mainKotlin)+len(testKotlin) > 0
	kotlinc := ""
	if needsKotlin {
		var err error
		kotlinc, err = manager.KotlinCompiler(ctx)
		if err != nil {
			return result, fmt.Errorf("the code compiler is missing: run 'tamk setup'")
		}
	}
	java, err := manager.Java(ctx)
	if err != nil {
		return result, fmt.Errorf("a JDK 21 is required to run tests: %s", tools.JDKInstallGuidance())
	}
	javac, err := tools.ResolveJavac(cfg.ToolsDir)
	if err != nil && len(mainJava)+len(testJava) > 0 {
		return result, fmt.Errorf("a JDK 21 is required to compile Java tests: %s", tools.JDKInstallGuidance())
	}
	junitJar, err := ensureJUnitConsole(ctx, cfg)
	if err != nil {
		return result, err
	}
	tempDir, err := config.TempDir()
	if err != nil {
		return result, err
	}
	scratch, err := os.MkdirTemp(tempDir, "tamk-test-*")
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(scratch)
	classes := filepath.Join(scratch, "classes")
	if err := os.MkdirAll(classes, 0o755); err != nil {
		return result, err
	}
	classpathParts := []string{junitJar, classes}
	if needsKotlin {
		if stdlib := kotlinStdlibJar(kotlinc); stdlib != "" {
			classpathParts = append(classpathParts, stdlib)
		}
	}
	kotlinFiles := append(append([]string(nil), mainKotlin...), testKotlin...)
	javaFiles := append(append([]string(nil), mainJava...), testJava...)
	if project.Type != entity.ProjectTypeConsole {
		// Compile main sources the way the build does: the same
		// dependency graph and compile-SDK android.jar, plus the
		// sources tamk generates on every build (TamkLog,
		// TamkBuildProfile, in the project's language) and a stub
		// R carrying every referenced resource id.
		buildUC := &BuildProjectUseCase{cfg: cfg, projRepo: repo}
		env, err := buildUC.prepareBuildEnvironment(ctx, project, projectPath)
		if err != nil {
			return result, err
		}
		sdkPath := cfg.SDKPath
		if env.sdk.after(compileSDK{Major: 30}) {
			sdkPath, err = ensurePlatformJar(ctx, cfg, env.sdk)
			if err != nil {
				return result, err
			}
		}
		if fileExists(sdkPath) {
			classpathParts = append(classpathParts, sdkPath)
		}
		classpathParts = append(classpathParts, env.classesJars()...)
		writeLog := writeAppLogSource
		writeProfile := writeBuildProfileSource
		if !needsKotlin {
			writeLog = writeAppLogJavaSource
			writeProfile = writeBuildProfileJavaSource
		}
		if logSrc, err := writeLog(scratch, project.PackageName); err == nil {
			kotlinFiles = append(kotlinFiles, collectSourcesByExt(logSrc, ".kt")...)
			javaFiles = append(javaFiles, collectSourcesByExt(logSrc, ".java")...)
		}
		profile, err := project.ResolveBuildProfile("debug", true)
		if err != nil {
			return result, err
		}
		if profileSrc, err := writeProfile(scratch, project, profile); err == nil {
			kotlinFiles = append(kotlinFiles, collectSourcesByExt(profileSrc, ".kt")...)
			javaFiles = append(javaFiles, collectSourcesByExt(profileSrc, ".java")...)
		}
		roots := []string{
			filepath.Join(projectPath, "src", "main", "kotlin"),
			filepath.Join(projectPath, "src", "main", "java"),
			filepath.Join(projectPath, "src", "test", "kotlin"),
			filepath.Join(projectPath, "src", "test", "java"),
		}
		if rSrc, err := writeStubRSource(scratch, project.PackageName, roots); err == nil && rSrc != "" {
			javaFiles = append(javaFiles, collectSourcesByExt(rSrc, ".java")...)
		}
	}
	classpath := strings.Join(classpathParts, string(os.PathListSeparator))
	// Every child below (compilers, then the test JVM) gets the
	// same confinement spec: read the project and the classpath,
	// write only inside the scratch.
	childReadPaths := append([]string{projectPath}, classpathParts...)
	prepareTestChild := func(cmd *exec.Cmd, argv []string) string {
		cmd.Dir = projectPath
		return prepareChild(cmd, childSpec{argv: argv, readPaths: childReadPaths, scratch: scratch, subject: "the test JVM"})
	}
	if needsKotlin {
		// Kotlin first with Java sources as symbol inputs, the
		// same order as the build, so cross-references resolve.
		compileArgs := append(append([]string(nil), kotlinFiles...), javaFiles...)
		compileArgs = append(compileArgs, "-cp", classpath, "-d", classes, "-jvm-target", "17")
		compileArgv := kotlincArgv(kotlinc, cfg.ToolsDir)
		fullArgv := append(append([]string(nil), compileArgv...), compileArgs...)
		compileCmd := exec.CommandContext(ctx, fullArgv[0], fullArgv[1:]...) // #nosec G204 -- resolved compiler, fixed argv
		prepareTestChild(compileCmd, fullArgv)
		if out, err := compileCmd.CombinedOutput(); err != nil {
			result.Output = strings.TrimSpace(string(out))
			return result, fmt.Errorf("tests did not compile:\n%s", tailLines(result.Output, 30))
		}
	}
	if len(javaFiles) > 0 {
		run := func(cmd *exec.Cmd) ([]byte, error) {
			prepareTestChild(cmd, append([]string{cmd.Path}, cmd.Args[1:]...))
			return cmd.CombinedOutput()
		}
		if err := compileJavaSources(ctx, javac, classpath, classes, javaFiles, true, run); err != nil {
			result.Output = strings.TrimSpace(err.Error())
			return result, fmt.Errorf("tests did not compile:\n%s", tailLines(result.Output, 30))
		}
	}
	runArgv := jvmScratchArgv([]string{java, "-jar", junitJar, "execute",
		"--class-path", classpath,
		"--scan-class-path", classes,
		"--details", "summary",
		"--fail-if-no-tests",
	}, scratch)
	runCmd := exec.CommandContext(ctx, runArgv[0], runArgv[1:]...) // #nosec G204 -- resolved JDK, fixed argv
	result.Confinement = strings.TrimPrefix(prepareTestChild(runCmd, runArgv), "; ")
	out, runErr := runCmd.CombinedOutput()
	result.Output = strings.TrimSpace(string(out))
	result.OK = runErr == nil
	if runErr != nil {
		return result, fmt.Errorf("tests failed:\n%s", tailLines(result.Output, 40))
	}
	return result, nil
}

func ensureJUnitConsole(ctx context.Context, cfg *config.Config) (string, error) {
	dest := filepath.Join(cfg.TAMKHome, "cache", "test", "junit-platform-console-standalone-"+junitConsoleVersion+".jar")
	if fileExists(dest) {
		if sum, err := fileSHA256(dest); err == nil && sum == junitConsoleSHA256 {
			return dest, nil
		}
		_ = os.Remove(dest)
	}
	if err := download.ToFileVerifiedWithProgress(ctx, junitConsoleURL, dest, 64<<20, junitConsoleSHA256, nil); err != nil {
		return "", fmt.Errorf("download the test runner (first test run needs network once): %w", err)
	}
	return dest, nil
}

func tailLines(text string, count int) string {
	lines := strings.Split(text, "\n")
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	return strings.Join(lines, "\n")
}

var rReferencePattern = regexp.MustCompile(`\bR\.([a-z_]+)\.([A-Za-z_][A-Za-z0-9_]*)`)

// writeStubRSource generates a stub R class with one int constant
// per R.<type>.<name> the sources reference, so JVM tests compile
// without running resource linking. Values are arbitrary distinct
// ids; tests must not assert on them.
func writeStubRSource(scratch, packageName string, sourceRoots []string) (string, error) {
	found := map[string]map[string]bool{}
	for _, root := range sourceRoots {
		_ = filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
			if err != nil || info.IsDir() || info.Mode()&os.ModeSymlink != 0 || (!strings.HasSuffix(path, ".kt") && !strings.HasSuffix(path, ".java")) {
				return nil
			}
			data, err := os.ReadFile(path) // #nosec G304,G122 -- project sources; symlinks are skipped earlier in this walk
			if err != nil {
				return nil
			}
			for _, match := range rReferencePattern.FindAllStringSubmatch(string(data), -1) {
				if found[match[1]] == nil {
					found[match[1]] = map[string]bool{}
				}
				found[match[1]][match[2]] = true
			}
			return nil
		})
	}
	if len(found) == 0 {
		return "", nil
	}
	types := make([]string, 0, len(found))
	for name := range found {
		types = append(types, name)
	}
	sort.Strings(types)
	var b strings.Builder
	b.WriteString("package " + packageName + ";\n\n")
	b.WriteString("/** Stub R generated by 'tamk test'; ids are arbitrary. */\n")
	b.WriteString("public final class R {\n")
	next := 0x7f000001
	for _, typeName := range types {
		names := make([]string, 0, len(found[typeName]))
		for name := range found[typeName] {
			names = append(names, name)
		}
		sort.Strings(names)
		b.WriteString("    public static final class " + typeName + " {\n")
		for _, name := range names {
			fmt.Fprintf(&b, "        public static final int %s = %d;\n", name, next)
			next++
		}
		b.WriteString("    }\n")
	}
	b.WriteString("}\n")
	dir := filepath.Join(scratch, "r-src", filepath.FromSlash(strings.ReplaceAll(packageName, ".", "/")))
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "R.java"), []byte(b.String()), 0o600); err != nil {
		return "", err
	}
	return filepath.Join(scratch, "r-src"), nil
}
