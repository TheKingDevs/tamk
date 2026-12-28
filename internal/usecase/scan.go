package usecase

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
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

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/tools"
)

// ScanFinding is one validated or candidate security observation.
// Severity (impact if real) and confidence (how sure the scan is)
// are separate on purpose: a decompiler guess about a critical
// flaw is not the same as a manifest flag anyone can read.
type ScanFinding struct {
	ID          string `json:"id"`
	Severity    string `json:"severity"`   // critical, high, medium, low, info
	Confidence  string `json:"confidence"` // high, medium, low
	Category    string `json:"category"`
	Title       string `json:"title"`
	Evidence    string `json:"evidence"`
	Location    string `json:"location,omitempty"`
	AttackPath  string `json:"attackPath"`
	Remediation string `json:"remediation"`
	// Owner is where the fix belongs: project (the app's own
	// code/config), template (a tamk starter), tamk (the
	// generator/hardening), platform (Android ceiling) or unknown.
	Owner string `json:"owner"`
}

// ScanToolStatus records one external analysis tool: present and
// used, present and failed, or absent with the exact setup step.
// A skipped deep scan is reported, never silently implied.
type ScanToolStatus struct {
	Name    string `json:"name"`
	Status  string `json:"status"` // used, failed, skipped
	Version string `json:"version,omitempty"`
	Detail  string `json:"detail,omitempty"`
}

// ScanPlanStep is one ordered correction an agent can execute
// with the normal tools, plus how to prove it closed.
type ScanPlanStep struct {
	Order     int    `json:"order"`
	FindingID string `json:"findingId"`
	Action    string `json:"action"`
	Owner     string `json:"owner"`
	Verify    string `json:"verify"`
}

// ScanReport is the versioned result of ScanPackage. There is no
// aggregate score: a number would hide which finding matters.
type ScanReport struct {
	SchemaVersion int              `json:"schemaVersion"`
	File          string           `json:"file"`
	Kind          string           `json:"kind"`
	Size          int64            `json:"size"`
	SHA256        string           `json:"sha256"`
	Package       string           `json:"package,omitempty"`
	VersionName   string           `json:"versionName,omitempty"`
	MinSDK        int              `json:"minSdk,omitempty"`
	TargetSDK     int              `json:"targetSdk,omitempty"`
	Debuggable    *bool            `json:"debuggable,omitempty"`
	Signature     string           `json:"signature,omitempty"`
	Deep          bool             `json:"deep"`
	Summary       map[string]int   `json:"summary"`
	Findings      []ScanFinding    `json:"findings"`
	Tools         []ScanToolStatus `json:"tools"`
	Plan          []ScanPlanStep   `json:"plan"`
	Notes         []string         `json:"notes,omitempty"`
}

// ScanOptions controls the deep pass. Tool paths come from the
// environment (TAMK_JADX, TAMK_APKTOOL), a managed tools directory
// or PATH; tamk never downloads them silently during a scan.
type ScanOptions struct {
	Deep        bool
	JadxPath    string
	ApktoolPath string
	// WorkDir is the parent for the isolated deep-scan scratch
	// directory. Empty uses the system temp directory. The MCP
	// adapter passes a workspace-confined directory.
	WorkDir string
	Timeout time.Duration
}

const (
	scanSeverityCritical = "critical"
	scanSeverityHigh     = "high"
	scanSeverityMedium   = "medium"
	scanSeverityLow      = "low"
	scanSeverityInfo     = "info"
	scanOwnerProject     = "project"
	scanOwnerTemplate    = "template"
	scanOwnerTamk        = "tamk"
	scanOwnerPlatform    = "platform"
	scanManifestName     = "AndroidManifest.xml"
	scanCategoryManifest = "manifest"
)

const (
	scanMaxEntries       = 20000
	scanMaxEntryBytes    = 64 << 20
	scanMaxTextBytes     = 4 << 20
	scanMaxStringsPerDex = 200000
)

// ScanPackage audits an APK/AAB the owner built or is authorized
// to inspect. The embedded pass always runs and never executes
// package code or uploads the artifact anywhere. With Deep, jadx
// (logic) and apktool (resources/smali) run in an isolated
// scratch directory when available and their output is crossed
// with the embedded findings; absence is reported with the setup
// step, not hidden.
func ScanPackage(ctx context.Context, cfg *config.Config, manager tools.ToolManager, path string, opts ScanOptions) (ScanReport, error) {
	info, err := os.Stat(path)
	if err != nil {
		return ScanReport{}, err
	}
	kind := strings.ToLower(strings.TrimPrefix(filepath.Ext(path), "."))
	if kind != "apk" && kind != "aab" {
		return ScanReport{}, fmt.Errorf("scan expects an .apk or .aab file, got %s", filepath.Base(path))
	}
	if opts.Timeout <= 0 {
		opts.Timeout = 10 * time.Minute
	}
	report := ScanReport{
		SchemaVersion: 1, File: filepath.Base(path), Kind: kind,
		Size: info.Size(), Deep: opts.Deep,
		Summary:  map[string]int{},
		Findings: []ScanFinding{}, Tools: []ScanToolStatus{}, Plan: []ScanPlanStep{},
	}
	if sum, err := hashFileSHA256(path); err == nil {
		report.SHA256 = sum
	}
	analyze, err := AnalyzePackage(ctx, cfg, manager, path)
	if err != nil {
		return ScanReport{}, err
	}
	report.Package = analyze.Package
	report.VersionName = analyze.VersionName
	report.MinSDK = analyze.MinSDK
	report.TargetSDK = analyze.TargetSDK
	report.Debuggable = analyze.Debuggable
	report.Signature = analyze.Signature

	scan := &packageScan{report: &report, analyze: analyze, kind: kind}
	if err := scan.embedded(path); err != nil {
		return ScanReport{}, err
	}
	if kind == "aab" {
		report.Notes = append(report.Notes, "AAB scan reads the bundle archive; the installed split APKs can differ, so scan a built APK for the full embedded pass")
	}
	if opts.Deep {
		scan.deep(ctx, cfg, path, opts)
	} else {
		report.Tools = append(report.Tools,
			ScanToolStatus{Name: "jadx", Status: "skipped", Detail: "deep scan not requested; pass --deep (CLI) or deep=true (MCP)"},
			ScanToolStatus{Name: "apktool", Status: "skipped", Detail: "deep scan not requested; pass --deep (CLI) or deep=true (MCP)"})
	}
	scan.finish()
	return report, nil
}

type packageScan struct {
	report  *ScanReport
	analyze AnalyzeReport
	kind    string
	seen    map[string]bool
}

func (s *packageScan) add(finding ScanFinding) {
	if s.seen == nil {
		s.seen = map[string]bool{}
	}
	key := finding.ID + "|" + finding.Location + "|" + finding.Evidence
	if s.seen[key] {
		return
	}
	s.seen[key] = true
	s.report.Findings = append(s.report.Findings, finding)
}

func hashFileSHA256(path string) (string, error) {
	file, err := os.Open(path) // #nosec G304 -- artifact the owner pointed scan at
	if err != nil {
		return "", err
	}
	defer file.Close()
	h := sha256.New()
	if _, err := io.Copy(h, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// --- embedded pass -------------------------------------------------

type manifestElement struct {
	Name     string
	Attrs    map[string]string
	Children []*manifestElement
}

func (e *manifestElement) child(name string) *manifestElement {
	for _, child := range e.Children {
		if child.Name == name {
			return child
		}
	}
	return nil
}

func (s *packageScan) embedded(path string) error {
	reader, err := zip.OpenReader(path)
	if err != nil {
		return fmt.Errorf("%s is not a readable package: %w", filepath.Base(path), err)
	}
	defer reader.Close()
	if len(reader.File) > scanMaxEntries {
		return fmt.Errorf("package has %d entries, above the scan limit", len(reader.File))
	}
	var manifestData []byte
	var dexStrings []string
	var textBlobs []scanTextBlob
	nativeLibs := []string{}
	abis := map[string]bool{}
	for _, entry := range reader.File {
		name := entry.Name
		if entry.UncompressedSize64 > scanMaxEntryBytes && !strings.HasSuffix(name, ".so") {
			s.add(ScanFinding{
				ID: "package-oversized-entry", Severity: scanSeverityLow, Confidence: scanSeverityHigh, Category: "package",
				Title: "Unusually large uncompressed entry", Evidence: fmt.Sprintf("%s expands to %d bytes", name, entry.UncompressedSize64),
				Location: name, AttackPath: "zip-bomb style entries exhaust disk/memory in naive extractors and scanners",
				Remediation: "confirm the entry is intentional; keep extraction caps in tooling", Owner: scanOwnerProject,
			})
		}
		switch {
		case name == scanManifestName && s.kind == "apk":
			manifestData = readZipEntry(entry, 8<<20)
		case strings.HasSuffix(name, ".dex") && (strings.HasPrefix(filepath.Base(name), "classes") || strings.Contains(name, "/dex/")):
			data := readZipEntry(entry, scanMaxEntryBytes)
			dexStrings = append(dexStrings, extractDEXStrings(data)...)
			s.scanSourceMetadata(name, data)
		case strings.HasSuffix(name, ".so"):
			nativeLibs = append(nativeLibs, name)
			parts := strings.Split(name, "/")
			for i, part := range parts {
				if part == "lib" && i+1 < len(parts) {
					abis[parts[i+1]] = true
				}
			}
		case isScannableTextEntry(name):
			data := readZipEntry(entry, scanMaxTextBytes)
			if len(data) > 0 && isMostlyText(data) {
				textBlobs = append(textBlobs, scanTextBlob{location: name, text: string(data)})
			}
		}
		if strings.HasSuffix(name, "mapping.txt") {
			s.add(ScanFinding{
				ID: "r8-mapping-in-package", Severity: scanSeverityHigh, Confidence: scanSeverityHigh, Category: "obfuscation",
				Title: "R8 mapping file inside the package", Evidence: name + " deobfuscates every renamed class",
				Location: name, AttackPath: "anyone with the package reverses obfuscation name by name",
				Remediation: "keep mapping.txt with the release record, never inside the APK/AAB; rebuild with tamk", Owner: scanOwnerTamk,
			})
		}
		if strings.HasSuffix(name, ".keystore") || strings.HasSuffix(name, ".jks") || strings.HasSuffix(name, ".p12") {
			s.add(ScanFinding{
				ID: "keystore-in-package", Severity: scanSeverityCritical, Confidence: scanSeverityHigh, Category: "secrets",
				Title: "Signing keystore inside the package", Evidence: name,
				Location: name, AttackPath: "anyone extracting the package can sign updates as the owner if the password is known or weak",
				Remediation: "remove the keystore from the project assets, rotate the signing key if it shipped, and rebuild", Owner: scanOwnerProject,
			})
		}
	}
	if manifestData != nil {
		if root, err := parseManifestTree(manifestData); err == nil {
			s.scanManifest(root)
		} else {
			s.report.Notes = append(s.report.Notes, "binary manifest could not be parsed fully: "+err.Error())
		}
	}
	s.scanPermissions()
	s.scanSignature()
	s.scanDEXIndicators(dexStrings)
	for _, blob := range textBlobs {
		s.scanTextSecrets(blob.location, blob.text)
		s.scanTextEndpoints(blob.location, blob.text)
	}
	// DEX strings also carry endpoints and secret-shaped values.
	s.scanTextSecrets("classes.dex strings", strings.Join(dexStrings, "\n"))
	s.scanTextEndpoints("classes.dex strings", strings.Join(dexStrings, "\n"))
	s.scanNativeLibs(nativeLibs, abis)
	s.scanObfuscation(dexStrings)
	return nil
}

type scanTextBlob struct {
	location string
	text     string
}

func isScannableTextEntry(name string) bool {
	if strings.HasPrefix(name, "META-INF/") {
		return false
	}
	for _, prefix := range []string{"assets/", "res/raw/", "res/xml/", "base/assets/", "base/res/raw/", "base/res/xml/"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".properties") || strings.HasSuffix(name, ".txt")
}

func isMostlyText(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	sample := data
	if len(sample) > 4096 {
		sample = sample[:4096]
	}
	printable := 0
	for _, b := range sample {
		if b == '\n' || b == '\r' || b == '\t' || (b >= 0x20 && b < 0x7f) || b >= 0x80 {
			printable++
		}
	}
	return printable*100/len(sample) > 90
}

// parseManifestTree reads binary Android XML into an element tree.
// Bounds-checked like the analyze reader; malformed input errors.
func parseManifestTree(data []byte) (*manifestElement, error) {
	if len(data) < 8 || binary.LittleEndian.Uint16(data[0:2]) != 0x0003 {
		return nil, fmt.Errorf("not a binary AndroidManifest.xml")
	}
	var pool []string
	var stack []*manifestElement
	var root *manifestElement
	offset := 8
	for offset+8 <= len(data) {
		chunkType := binary.LittleEndian.Uint16(data[offset : offset+2])
		headerSize := int(binary.LittleEndian.Uint16(data[offset+2 : offset+4]))
		chunkSize := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		if chunkSize < 8 || offset+chunkSize > len(data) {
			return nil, fmt.Errorf("corrupt chunk at offset %d", offset)
		}
		chunk := data[offset : offset+chunkSize]
		switch chunkType {
		case 0x0001:
			parsed, err := parseStringPool(chunk, headerSize)
			if err != nil {
				return nil, err
			}
			pool = parsed
		case 0x0102: // start element
			element := parseManifestElement(chunk, headerSize, pool)
			if element != nil {
				if len(stack) > 0 {
					parent := stack[len(stack)-1]
					parent.Children = append(parent.Children, element)
				} else if root == nil {
					root = element
				}
				stack = append(stack, element)
			}
		case 0x0103: // end element
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		}
		offset += chunkSize
	}
	if root == nil {
		return nil, fmt.Errorf("no root element")
	}
	return root, nil
}

func parseManifestElement(chunk []byte, headerSize int, pool []string) *manifestElement {
	if len(chunk) < headerSize+20 {
		return nil
	}
	ext := chunk[headerSize:]
	name := poolString(pool, binary.LittleEndian.Uint32(ext[4:8]))
	attributeStart := int(binary.LittleEndian.Uint16(ext[8:10]))
	attributeSize := int(binary.LittleEndian.Uint16(ext[10:12]))
	attributeCount := int(binary.LittleEndian.Uint16(ext[12:14]))
	element := &manifestElement{Name: name, Attrs: map[string]string{}}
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
			case 0x03:
				value = poolString(pool, dataValue)
			case 0x10, 0x11:
				value = strconv.Itoa(int(int32(dataValue))) // #nosec G115 -- manifest ints are signed 32-bit
			case 0x12:
				if dataValue != 0 {
					value = attrTrue
				} else {
					value = attrFalse
				}
			case 0x01:
				value = fmt.Sprintf("@%08x", dataValue)
			}
		}
		element.Attrs[attrName] = value
	}
	return element
}

func (s *packageScan) scanManifest(root *manifestElement) {
	pkg := root.Attrs["package"]
	app := root.child(componentApplication)
	if app == nil {
		s.add(ScanFinding{
			ID: "manifest-no-application", Severity: scanSeverityMedium, Confidence: scanSeverityHigh, Category: scanCategoryManifest,
			Title: "Manifest declares no application element", Evidence: "no <application> in AndroidManifest.xml",
			Location: scanManifestName, AttackPath: "broken or hand-crafted package; behavior is undefined",
			Remediation: "rebuild from the project with tamk", Owner: scanOwnerProject,
		})
		return
	}
	attrs := app.Attrs
	if attrs["debuggable"] == attrTrue {
		s.add(ScanFinding{
			ID: "manifest-debuggable", Severity: scanSeverityHigh, Confidence: scanSeverityHigh, Category: scanCategoryManifest,
			Title: "App is debuggable", Evidence: "android:debuggable=true",
			Location: scanManifestName, AttackPath: "anyone with USB/adb access attaches a debugger, reads memory and bypasses checks at runtime",
			Remediation: "ship a release build (tamk build without --debug); debuggable builds are for the owner's device only", Owner: scanOwnerProject,
		})
	}
	if attrs["allowBackup"] == attrTrue {
		s.add(ScanFinding{
			ID: "manifest-allow-backup", Severity: scanSeverityMedium, Confidence: scanSeverityHigh, Category: scanCategoryManifest,
			Title: "Backup extraction allowed", Evidence: "android:allowBackup=true",
			Location: scanManifestName, AttackPath: "adb backup extracts app-private data without root on older Android versions",
			Remediation: "set allowBackup=false or ship strict backup/data-extraction rules excluding sensitive data", Owner: scanOwnerProject,
		})
	}
	if attrs["usesCleartextTraffic"] == attrTrue {
		s.add(ScanFinding{
			ID: "manifest-cleartext", Severity: scanSeverityMedium, Confidence: scanSeverityHigh, Category: "network",
			Title: "Cleartext traffic enabled app-wide", Evidence: "android:usesCleartextTraffic=true",
			Location: scanManifestName, AttackPath: "network observers read and modify http traffic, including tokens",
			Remediation: "use https everywhere; scope any exception in a network security config", Owner: scanOwnerProject,
		})
	}
	if attrs["networkSecurityConfig"] == "" && s.analyze.TargetSDK >= 28 {
		s.add(ScanFinding{
			ID: "manifest-no-network-config", Severity: scanSeverityInfo, Confidence: scanSeverityMedium, Category: "network",
			Title: "No network security config", Evidence: "no android:networkSecurityConfig; platform defaults apply (cleartext off for targetSdk 28+)",
			Location: scanManifestName, AttackPath: "defaults are safe today; an explicit config pins intent against future edits",
			Remediation: "ship an explicit network security config (tamk templates do)", Owner: scanOwnerTemplate,
		})
	}
	if attrs["requestLegacyExternalStorage"] == attrTrue {
		s.add(ScanFinding{
			ID: "manifest-legacy-storage", Severity: scanSeverityLow, Confidence: scanSeverityHigh, Category: scanCategoryManifest,
			Title: "Legacy external storage requested", Evidence: "android:requestLegacyExternalStorage=true",
			Location: scanManifestName, AttackPath: "broad shared-storage access exposes files to other apps",
			Remediation: "migrate to scoped storage / MediaStore", Owner: scanOwnerProject,
		})
	}
	guardFound := false
	for _, child := range app.Children {
		name := child.Attrs["name"]
		switch child.Name {
		case componentActivity, componentActivityAlias, componentService, componentReceiver, componentProvider:
			exported := child.Attrs["exported"]
			hasFilter := child.child("intent-filter") != nil
			permission := child.Attrs["permission"]
			isLauncher := false
			deepLinks := []string{}
			for _, filter := range child.Children {
				if filter.Name != "intent-filter" {
					continue
				}
				for _, node := range filter.Children {
					if node.Name == "category" && strings.HasSuffix(node.Attrs["name"], "LAUNCHER") {
						isLauncher = true
					}
					if node.Name == "data" && node.Attrs["scheme"] != "" {
						link := node.Attrs["scheme"] + "://" + node.Attrs["host"] + node.Attrs["path"]
						deepLinks = append(deepLinks, link)
					}
				}
			}
			if exported == attrTrue && !isLauncher && permission == "" {
				severity := scanSeverityMedium
				if child.Name == componentProvider {
					severity = scanSeverityHigh
				}
				s.add(ScanFinding{
					ID: "component-exported", Severity: severity, Confidence: scanSeverityHigh, Category: "components",
					Title:       "Exported " + child.Name + " without a permission",
					Evidence:    name + " is android:exported=true with no android:permission",
					Location:    scanManifestName,
					AttackPath:  "any installed app can invoke this component directly, bypassing the app's own UI flow and its checks",
					Remediation: "export only what other apps must reach, guard it with a signature-level permission, and validate every intent extra", Owner: scanOwnerProject,
				})
			}
			if exported == "" && hasFilter && s.analyze.TargetSDK >= 31 {
				s.add(ScanFinding{
					ID: "component-exported-implicit", Severity: scanSeverityLow, Confidence: scanSeverityHigh, Category: "components",
					Title:       "Component with intent-filter but no explicit exported flag",
					Evidence:    name + " relies on platform defaults",
					Location:    scanManifestName,
					AttackPath:  "implicit export state surprises reviewers and differs across Android versions",
					Remediation: "declare android:exported explicitly on every component with an intent-filter", Owner: scanOwnerProject,
				})
			}
			for _, link := range deepLinks {
				autoVerify := ""
				for _, filter := range child.Children {
					if filter.Attrs["autoVerify"] == attrTrue {
						autoVerify = " (autoVerify)"
					}
				}
				s.add(ScanFinding{
					ID: "deep-link", Severity: scanSeverityInfo, Confidence: scanSeverityHigh, Category: "components",
					Title: "Deep link entry point", Evidence: link + autoVerify + " -> " + name,
					Location:    scanManifestName,
					AttackPath:  "any app or web page can open this link with attacker-chosen parameters; unvalidated parameters become actions",
					Remediation: "validate and allowlist deep-link parameters; require confirmation for state-changing links", Owner: scanOwnerProject,
				})
			}
			if child.Name == componentProvider {
				if grant := child.Attrs["grantUriPermissions"]; grant == attrTrue {
					s.add(ScanFinding{
						ID: "provider-grant-uri", Severity: scanSeverityMedium, Confidence: scanSeverityHigh, Category: "components",
						Title: "FileProvider grants URI permissions", Evidence: name + " android:grantUriPermissions=true, authorities=" + child.Attrs["authorities"],
						Location:    scanManifestName,
						AttackPath:  "granted URIs hand other apps read/write access to shared files; broad provider paths widen the blast radius",
						Remediation: "keep provider paths scoped to the exact shared directory and grant per-URI, time-boxed access", Owner: scanOwnerProject,
					})
				}
				if pkg != "" && isGuardClass(pkg, name) {
					guardFound = true
				}
			}
			if pkg != "" && isGuardClass(pkg, name) {
				guardFound = true
			}
		}
	}
	if pkg != "" && (isGuardClass(pkg, attrs["name"]) || isGuardClass(pkg, attrs["appComponentFactory"])) {
		guardFound = true
	}
	if s.kind == "apk" && s.analyze.Debuggable != nil && !*s.analyze.Debuggable {
		if guardFound {
			s.add(ScanFinding{
				ID: "tamk-guard-present", Severity: scanSeverityInfo, Confidence: scanSeverityHigh, Category: "tamper",
				Title: "tamk signature guard present", Evidence: "guard provider/application/factory declared with illegible names",
				Location:    scanManifestName,
				AttackPath:  "re-signing a modified copy changes the certificate; the guard detects it before app code runs, but an attacker with smali access can remove the guard declarations themselves",
				Remediation: "keep the guard; treat it as tamper evidence that raises cost, not as DRM", Owner: scanOwnerPlatform,
			})
		} else {
			s.add(ScanFinding{
				ID: "tamk-guard-absent", Severity: scanSeverityMedium, Confidence: scanSeverityMedium, Category: "tamper",
				Title: "No tamk signature guard in a release package", Evidence: "no guard provider/application/factory found in the manifest",
				Location:    scanManifestName,
				AttackPath:  "a modified, re-signed copy runs without any in-app tamper signal",
				Remediation: "build distribution packages with tamk release hardening; if this package was not built by tamk, add an equivalent signature check", Owner: scanOwnerTamk,
			})
		}
	}
	if s.analyze.MinSDK > 0 && s.analyze.MinSDK < 24 {
		s.add(ScanFinding{
			ID: "sdk-min-low", Severity: scanSeverityLow, Confidence: scanSeverityHigh, Category: scanOwnerPlatform,
			Title: "Very old minimum SDK", Evidence: fmt.Sprintf("minSdk %d", s.analyze.MinSDK),
			Location: scanManifestName, AttackPath: "old Android versions lack modern permission, backup and TLS behavior",
			Remediation: "raise min_sdk to 24+ unless old devices are a deliberate market", Owner: scanOwnerProject,
		})
	}
	if s.analyze.TargetSDK > 0 && s.analyze.TargetSDK < 35 {
		s.add(ScanFinding{
			ID: "sdk-target-low", Severity: scanSeverityLow, Confidence: scanSeverityHigh, Category: scanOwnerPlatform,
			Title: "Target SDK below current platform behavior", Evidence: fmt.Sprintf("targetSdk %d", s.analyze.TargetSDK),
			Location: scanManifestName, AttackPath: "older target levels keep legacy storage, background and permission semantics",
			Remediation: "raise target_sdk and retest edge-to-edge, permissions and background behavior", Owner: scanOwnerProject,
		})
	}
}

var dangerousPermissions = map[string]string{
	"android.permission.READ_SMS":                   "reads SMS, including one-time codes",
	"android.permission.SEND_SMS":                   "sends SMS at the user's cost",
	"android.permission.RECEIVE_SMS":                "intercepts incoming SMS",
	"android.permission.READ_CALL_LOG":              "reads call history",
	"android.permission.RECORD_AUDIO":               "records the microphone",
	"android.permission.CAMERA":                     "uses the camera",
	"android.permission.ACCESS_FINE_LOCATION":       "precise location",
	"android.permission.ACCESS_BACKGROUND_LOCATION": "background location",
	"android.permission.READ_CONTACTS":              "reads contacts",
	"android.permission.BIND_ACCESSIBILITY_SERVICE": "accessibility service can read and drive other apps",
	"android.permission.SYSTEM_ALERT_WINDOW":        "draws over other apps (tapjacking surface)",
	"android.permission.REQUEST_INSTALL_PACKAGES":   "installs other packages",
	"android.permission.MANAGE_EXTERNAL_STORAGE":    "all-files access",
	"android.permission.QUERY_ALL_PACKAGES":         "enumerates installed apps",
}

func (s *packageScan) scanPermissions() {
	for _, permission := range s.analyze.Permissions {
		if why, ok := dangerousPermissions[permission]; ok {
			s.add(ScanFinding{
				ID: "permission-dangerous", Severity: scanSeverityMedium, Confidence: scanSeverityHigh, Category: "permissions",
				Title: "Sensitive permission declared", Evidence: permission + " — " + why,
				Location:    scanManifestName,
				AttackPath:  "the permission widens what compromised or over-collecting code can reach; stores review these closely",
				Remediation: "keep only permissions the app truly needs, request at the moment of use, and justify in store declarations", Owner: scanOwnerProject,
			})
		}
	}
}

func (s *packageScan) scanSignature() {
	sig := s.analyze.Signature
	switch {
	case strings.Contains(sig, "does not verify"):
		s.add(ScanFinding{
			ID: "signature-invalid", Severity: scanSeverityCritical, Confidence: scanSeverityHigh, Category: "signing",
			Title: "Package signature does not verify", Evidence: sig,
			Location: s.report.File, AttackPath: "the package was modified after signing or is corrupt; Android refuses or distrusts it",
			Remediation: "rebuild and re-sign from source; never ship a package that fails verification", Owner: scanOwnerProject,
		})
	case sig == "" && s.kind == "apk":
		s.add(ScanFinding{
			ID: "signature-unverified", Severity: scanSeverityInfo, Confidence: scanSeverityLow, Category: "signing",
			Title: "Signature could not be verified here", Evidence: "signing tool unavailable in this environment",
			Location: s.report.File, AttackPath: "unknown: run tamk setup so apksigner can verify schemes and certificate",
			Remediation: "run 'tamk setup' and rescan", Owner: scanOwnerTamk,
		})
	case strings.Contains(sig, "v1 scheme") && !strings.Contains(sig, "v2 scheme") && !strings.Contains(sig, "v3 scheme"):
		s.add(ScanFinding{
			ID: "signature-v1-only", Severity: scanSeverityMedium, Confidence: scanSeverityHigh, Category: "signing",
			Title: "Only JAR (v1) signing", Evidence: sig,
			Location: s.report.File, AttackPath: "v1 does not cover the whole archive; entries can be altered in ways v2/v3 would catch (Janus-class issues on old Android)",
			Remediation: "sign with v2+v3 schemes (tamk release builds do)", Owner: scanOwnerTamk,
		})
	default:
		if sig != "" {
			s.add(ScanFinding{
				ID: "signature-ok", Severity: scanSeverityInfo, Confidence: scanSeverityHigh, Category: "signing",
				Title: "Signature verified", Evidence: sig,
				Location: s.report.File, AttackPath: "modification after signing breaks verification; the remaining path is re-signing with a different key, which the guard and update rules detect",
				Remediation: "protect the keystore; whoever holds it signs as the owner", Owner: scanOwnerPlatform,
			})
		}
	}
}

// extractDEXStrings pulls printable ASCII/UTF-8 runs out of a DEX.
// It is a string table approximation, bounded and allocation-safe
// on hostile input.
func extractDEXStrings(data []byte) []string {
	var out []string
	start := -1
	for i := 0; i <= len(data); i++ {
		printable := i < len(data) && ((data[i] >= 0x20 && data[i] < 0x7f) || data[i] == '\t')
		if printable && start < 0 {
			start = i
		}
		if !printable && start >= 0 {
			if i-start >= 4 && i-start <= 512 {
				out = append(out, string(data[start:i]))
				if len(out) >= scanMaxStringsPerDex {
					return out
				}
			}
			start = -1
		}
	}
	return out
}

func (s *packageScan) scanSourceMetadata(name string, data []byte) {
	// SourceFile / line-number debug info survives as readable
	// file names in the string table of unstripped DEX.
	if bytes.Contains(data, []byte(".kt")) || bytes.Contains(data, []byte(".java")) {
		s.add(ScanFinding{
			ID: "dex-source-metadata", Severity: scanSeverityLow, Confidence: scanSeverityMedium, Category: "obfuscation",
			Title: "Source file names present in DEX", Evidence: name + " string table contains .kt/.java source names",
			Location: name, AttackPath: "source names map obfuscated classes back to the original file layout for a decompiler reader",
			Remediation: "ship release builds with debug metadata stripped (tamk does); keep debug builds off distribution channels", Owner: scanOwnerTamk,
		})
	}
}

type dexIndicator struct {
	id, severity, confidence, category, title, attack, remediation, owner string
	patterns                                                              []string
}

var dexIndicators = []dexIndicator{
	{
		id: "dex-webview-js-bridge", severity: scanSeverityHigh, confidence: scanSeverityMedium, category: "webview",
		title:       "WebView JavaScript bridge surface",
		attack:      "addJavascriptInterface exposes native methods to page JavaScript; any XSS or hostile page in the WebView reaches them",
		remediation: "expose the smallest bridge possible, check the page origin on every call, and never load untrusted content into a bridged WebView",
		owner:       scanOwnerProject,
		patterns:    []string{"addJavascriptInterface", "JavascriptInterface"},
	},
	{
		id: "dex-webview-js-enabled", severity: scanSeverityLow, confidence: scanSeverityMedium, category: "webview",
		title:       "WebView JavaScript surface present",
		attack:      "JavaScript in a WebView that loads remote or user content is an XSS-to-native path when combined with bridges or file access; the string table cannot tell whether file access was enabled or explicitly disabled",
		remediation: "enable JavaScript only for trusted content; keep file/content access disabled unless required (deep scan confirms the values)",
		owner:       scanOwnerProject,
		patterns:    []string{"setJavaScriptEnabled"},
	},
	{
		id: "dex-webview-file-access", severity: scanSeverityMedium, confidence: scanSeverityLow, category: "webview",
		title:       "WebView file-access setters present",
		attack:      "allowUniversalAccessFromFileURLs=true lets file-origin pages read any origin; presence of the setter does not prove it was enabled",
		remediation: "confirm the value with a deep scan; keep allowFileAccess and universal access from file URLs disabled",
		owner:       scanOwnerProject,
		patterns:    []string{"setAllowUniversalAccessFromFileURLs", "setAllowFileAccessFromFileURLs"},
	},
	{
		id: "dex-dynamic-loading", severity: scanSeverityMedium, confidence: scanSeverityMedium, category: "code-loading",
		title:       "Dynamic code loading indicators",
		attack:      "DexClassLoader/PathClassLoader can load code outside the signed package, bypassing review and signature guarantees",
		remediation: "load only signed, hash-pinned code from app-private storage; prefer shipping code in the package",
		owner:       scanOwnerProject,
		patterns:    []string{"DexClassLoader", "PathClassLoader", "InMemoryDexClassLoader", "loadDex"},
	},
	{
		id: "dex-reflection", severity: scanSeverityLow, confidence: scanSeverityMedium, category: "code-loading",
		title:       "Reflection into platform internals",
		attack:      "reflective access to hidden APIs breaks across Android versions and can reach privileged surfaces",
		remediation: "use public APIs; where reflection is unavoidable, guard by SDK level and fail closed",
		owner:       scanOwnerProject,
		patterns:    []string{"setAccessible", "getDeclaredMethod", "getDeclaredField"},
	},
	{
		id: "dex-weak-crypto", severity: scanSeverityMedium, confidence: scanSeverityMedium, category: "crypto",
		title:       "Weak cryptography indicators",
		attack:      "DES/RC4/ECB/MD5/SHA-1 in security roles are breakable or leak plaintext structure",
		remediation: "use AES-GCM or ChaCha20-Poly1305 with AndroidKeyStore keys; SHA-256+ for integrity",
		owner:       scanOwnerProject,
		patterns:    []string{"DESede", "\"DES/", "RC4", "AES/ECB", "MessageDigest.getInstance(\"MD5\")", "\"MD5\"", "\"SHA-1\"", "\"SHA1\""},
	},
	{
		id: "dex-tls-trust-all", severity: scanSeverityHigh, confidence: scanSeverityMedium, category: "network",
		title:       "TLS verification bypass indicators",
		attack:      "a trust-all TrustManager or permissive HostnameVerifier accepts any certificate, enabling man-in-the-middle on every connection",
		remediation: "use platform TLS verification; pin certificates for first-party endpoints when warranted",
		owner:       scanOwnerProject,
		patterns:    []string{"X509TrustManager", "checkServerTrusted", "HostnameVerifier", "ALLOW_ALL_HOSTNAME_VERIFIER", "setHostnameVerifier"},
	},
	{
		id: "dex-root-debug-checks", severity: scanSeverityInfo, confidence: scanSeverityMedium, category: "tamper",
		title:       "Root/debug environment checks present",
		attack:      "checks raise analysis cost but run on the attacker's device and can be hooked or patched out",
		remediation: "keep checks as signals, never as the only control; enforce sensitive decisions server-side",
		owner:       scanOwnerPlatform,
		patterns:    []string{"/system/bin/su", "/system/xbin/su", "isDebuggerConnected", "test-keys", "magisk", "frida"},
	},
	{
		id: "dex-sql-string-build", severity: scanSeverityMedium, confidence: scanSeverityLow, category: "storage",
		title:       "SQL built from strings",
		attack:      "rawQuery/execSQL with concatenated input is SQL injection into the app database",
		remediation: "use bound parameters (selectionArgs) everywhere; never concatenate user input into SQL",
		owner:       scanOwnerProject,
		patterns:    []string{"rawQuery", "execSQL"},
	},
	{
		id: "dex-runtime-exec", severity: scanSeverityMedium, confidence: scanSeverityMedium, category: "code-loading",
		title:       "Shell command execution indicators",
		attack:      "Runtime.exec/ProcessBuilder with attacker-influenced arguments is command injection",
		remediation: "avoid shelling out; when unavoidable, use fixed argv without a shell and validate every argument",
		owner:       scanOwnerProject,
		patterns:    []string{"Runtime.getRuntime().exec", "ProcessBuilder", "/system/bin/sh"},
	},
	{
		id: "dex-world-readable", severity: scanSeverityMedium, confidence: scanSeverityMedium, category: "storage",
		title:       "World-readable/writable storage mode",
		attack:      "MODE_WORLD_READABLE/WRITABLE shares app-private files with every app",
		remediation: "use MODE_PRIVATE and share through a scoped FileProvider",
		owner:       scanOwnerProject,
		patterns:    []string{"MODE_WORLD_READABLE", "MODE_WORLD_WRITEABLE", "MODE_WORLD_WRITABLE"},
	},
}

func (s *packageScan) scanDEXIndicators(dexStrings []string) {
	joined := "\n" + strings.Join(dexStrings, "\n") + "\n"
	for _, indicator := range dexIndicators {
		var hits []string
		for _, pattern := range indicator.patterns {
			if strings.Contains(joined, pattern) {
				hits = append(hits, pattern)
			}
		}
		if len(hits) == 0 {
			continue
		}
		s.add(ScanFinding{
			ID: indicator.id, Severity: indicator.severity, Confidence: indicator.confidence,
			Category: indicator.category, Title: indicator.title,
			Evidence: "DEX strings contain: " + strings.Join(hits, ", "),
			Location: "classes.dex", AttackPath: indicator.attack,
			Remediation: indicator.remediation, Owner: indicator.owner,
		})
	}
}

var secretPatterns = []struct {
	id, title string
	pattern   *regexp.Regexp
}{
	{"secret-private-key", "Private key material in the package", regexp.MustCompile(`-----BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY-----`)},
	{"secret-aws-key", "AWS access key id in the package", regexp.MustCompile(`AKIA[0-9A-Z]{16}`)},
	{"secret-google-api-key", "Google API key in the package", regexp.MustCompile(`AIza[0-9A-Za-z\-_]{35}`)},
	{"secret-github-token", "GitHub token in the package", regexp.MustCompile(`gh[pousr]_[0-9A-Za-z]{36,}`)},
	{"secret-jwt", "JWT-shaped token in the package", regexp.MustCompile(`eyJ[0-9A-Za-z\-_]{10,}\.eyJ[0-9A-Za-z\-_]{10,}\.[0-9A-Za-z\-_]{10,}`)},
	{"secret-assignment", "Secret-looking assignment in the package", regexp.MustCompile(`(?i)(api[_-]?key|secret|password|passwd|access[_-]?token|private[_-]?key)["\x27]?\s*[:=]\s*["'][^"'\s]{8,}["']`)},
	{"secret-bearer", "Bearer token in the package", regexp.MustCompile(`(?i)bearer\s+[0-9A-Za-z\-_\.]{20,}`)},
}

func secretFingerprint(value string) string {
	sum := sha256.Sum256([]byte(value))
	return "sha256:" + hex.EncodeToString(sum[:])[:12]
}

// scanTextSecrets reports secret-shaped values by fingerprint
// only. The value itself never enters the report, so the report
// is safe to hand to a model or attach to an issue.
func (s *packageScan) scanTextSecrets(location, text string) {
	for _, rule := range secretPatterns {
		for _, match := range rule.pattern.FindAllString(text, 5) {
			s.add(ScanFinding{
				ID: rule.id, Severity: scanSeverityHigh, Confidence: scanSeverityMedium, Category: "secrets",
				Title:       rule.title,
				Evidence:    "value redacted, fingerprint " + secretFingerprint(match) + ", length " + strconv.Itoa(len(match)),
				Location:    location,
				AttackPath:  "anyone with the package extracts the value; a secret inside an APK is public",
				Remediation: "rotate the credential now, move it server-side or to the environment, and rebuild; obfuscation does not protect embedded secrets",
				Owner:       scanOwnerProject,
			})
		}
	}
}

var endpointPattern = regexp.MustCompile(`https?://[0-9A-Za-z\-\.]+(?::[0-9]+)?(?:/[0-9A-Za-z\-_\./]*)?`)

func (s *packageScan) scanTextEndpoints(location, text string) {
	seen := map[string]bool{}
	var endpoints []string
	cleartext := []string{}
	for _, match := range endpointPattern.FindAllString(text, 200) {
		clean := redactURL(match)
		if seen[clean] {
			continue
		}
		seen[clean] = true
		if strings.HasPrefix(clean, "http://") && !strings.Contains(clean, "schemas.android.com") && !strings.Contains(clean, "www.w3.org") {
			cleartext = append(cleartext, clean)
		}
		if len(endpoints) < 20 {
			endpoints = append(endpoints, clean)
		}
	}
	if len(cleartext) > 0 {
		s.add(ScanFinding{
			ID: "endpoint-cleartext", Severity: scanSeverityMedium, Confidence: scanSeverityHigh, Category: "network",
			Title: "Cleartext http endpoints in the package", Evidence: strings.Join(cleartext, ", "),
			Location: location, AttackPath: "http traffic is readable and modifiable on the network path",
			Remediation: "move endpoints to https; remove dead http URLs", Owner: scanOwnerProject,
		})
	}
	if len(endpoints) > 0 {
		s.add(ScanFinding{
			ID: "endpoint-inventory", Severity: scanSeverityInfo, Confidence: scanSeverityHigh, Category: "network",
			Title: "Endpoints visible in the package", Evidence: strings.Join(endpoints, ", "),
			Location: location, AttackPath: "endpoint discovery is free for an attacker; security must not depend on URL secrecy",
			Remediation: "authenticate and authorize every endpoint server-side", Owner: scanOwnerPlatform,
		})
	}
}

func (s *packageScan) scanNativeLibs(libs []string, abis map[string]bool) {
	if len(libs) == 0 {
		return
	}
	abiList := make([]string, 0, len(abis))
	for abi := range abis {
		abiList = append(abiList, abi)
	}
	sort.Strings(abiList)
	s.add(ScanFinding{
		ID: "native-libs", Severity: scanSeverityInfo, Confidence: scanSeverityHigh, Category: "native",
		Title: "Native libraries shipped", Evidence: fmt.Sprintf("%d .so files, ABIs: %s", len(libs), strings.Join(abiList, ", ")),
		Location: "lib/", AttackPath: "native code is disassemblable; symbols and strings in .so files leak logic and endpoints",
		Remediation: "strip native symbols in release, keep secrets server-side, and audit exported JNI surface", Owner: scanOwnerProject,
	})
}

func (s *packageScan) scanObfuscation(dexStrings []string) {
	if len(dexStrings) == 0 {
		return
	}
	readable := 0
	total := 0
	classLike := regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)+$`)
	for _, value := range dexStrings {
		if strings.Contains(value, "/") && !strings.Contains(value, " ") && len(value) > 8 {
			total++
			normalized := strings.ReplaceAll(strings.Trim(value, "L;"), "/", ".")
			if classLike.MatchString(normalized) && len(strings.Split(normalized, ".")) >= 3 {
				parts := strings.Split(normalized, ".")
				long := 0
				for _, part := range parts {
					if len(part) >= 4 {
						long++
					}
				}
				if long >= 2 {
					readable++
				}
			}
		}
	}
	if total == 0 {
		return
	}
	percent := readable * 100 / total
	severity := scanSeverityInfo
	title := "Obfuscation coverage looks effective"
	if percent > 40 {
		severity = scanSeverityMedium
		title = "Many readable class paths survive in DEX"
	}
	s.add(ScanFinding{
		ID: "obfuscation-coverage", Severity: severity, Confidence: scanSeverityMedium, Category: "obfuscation",
		Title:       title,
		Evidence:    fmt.Sprintf("%d%% of %d class-path strings keep readable multi-segment names", percent, total),
		Location:    "classes.dex",
		AttackPath:  "readable names turn decompilation into reading; obfuscation only slows analysis, it never creates secrecy",
		Remediation: "ship R8-obfuscated release builds; keep real secrets and authorization server-side", Owner: scanOwnerTamk,
	})
}

// --- deep pass: jadx + apktool -------------------------------------

func findScanTool(explicit, envName string, cfg *config.Config, names ...string) string {
	if explicit != "" {
		if _, err := os.Stat(explicit); err == nil {
			return explicit
		}
		return ""
	}
	if env := os.Getenv(envName); env != "" {
		if _, err := os.Stat(env); err == nil {
			return env
		}
		return ""
	}
	if cfg != nil {
		for _, name := range names {
			candidate := filepath.Join(cfg.ToolsDir, name)
			if _, err := os.Stat(candidate); err == nil {
				return candidate
			}
		}
	}
	for _, name := range names {
		if path, err := exec.LookPath(name); err == nil {
			return path
		}
	}
	return ""
}

func scanToolVersion(ctx context.Context, argv []string) string {
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...) // #nosec G204 -- resolved analysis tool
	out, _ := cmd.CombinedOutput()
	line := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if len(line) > 80 {
		line = line[:80]
	}
	return line
}

// toolArgvFor wraps a jar tool with the JDK when needed, matching
// how the build tools are invoked elsewhere.
func scanToolArgv(path string) []string {
	if strings.HasSuffix(strings.ToLower(path), ".jar") {
		java := "java"
		if home := os.Getenv("JAVA_HOME"); home != "" {
			candidate := filepath.Join(home, "bin", "java")
			if _, err := os.Stat(candidate); err == nil {
				java = candidate
			}
		}
		return []string{java, "-jar", path}
	}
	return []string{path}
}

func (s *packageScan) deep(ctx context.Context, cfg *config.Config, path string, opts ScanOptions) {
	if s.kind != "apk" {
		s.report.Tools = append(s.report.Tools,
			ScanToolStatus{Name: "jadx", Status: "skipped", Detail: "deep scan needs an APK; build one with 'tamk build' and scan it"},
			ScanToolStatus{Name: "apktool", Status: "skipped", Detail: "deep scan needs an APK; build one with 'tamk build' and scan it"})
		return
	}
	parent := opts.WorkDir
	if parent == "" {
		parent = os.TempDir()
	}
	scratch, err := os.MkdirTemp(parent, "tamk-scan-*")
	if err != nil {
		s.report.Notes = append(s.report.Notes, "deep scan scratch could not be created: "+err.Error())
		return
	}
	defer os.RemoveAll(scratch)

	jadx := findScanTool(opts.JadxPath, "TAMK_JADX", cfg, "jadx", "jadx.bat")
	if jadx == "" {
		s.report.Tools = append(s.report.Tools, ScanToolStatus{
			Name: "jadx", Status: "skipped",
			Detail: "jadx not found; install it from the official release and put it on PATH or set TAMK_JADX to its path, then rescan with --deep",
		})
	} else {
		s.runJadx(ctx, jadx, path, filepath.Join(scratch, "jadx"), opts.Timeout)
	}
	apktool := findScanTool(opts.ApktoolPath, "TAMK_APKTOOL", cfg, "apktool", "apktool.jar")
	if apktool == "" {
		s.report.Tools = append(s.report.Tools, ScanToolStatus{
			Name: "apktool", Status: "skipped",
			Detail: "apktool not found; install it from the official release and put it on PATH or set TAMK_APKTOOL to the jar/binary, then rescan with --deep",
		})
	} else {
		s.runApktool(ctx, apktool, path, filepath.Join(scratch, "apktool"), opts.Timeout)
	}
}

func (s *packageScan) runJadx(ctx context.Context, jadx, apkPath, outDir string, timeout time.Duration) {
	argv := append(scanToolArgv(jadx), "--no-res", "--no-imports", "-d", outDir, apkPath)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...) // #nosec G204 -- resolved jadx, fixed argv
	out, err := cmd.CombinedOutput()
	files := collectTextFiles(outDir, ".java", 4000)
	if len(files) == 0 {
		detail := strings.TrimSpace(string(out))
		if len(detail) > 300 {
			detail = detail[len(detail)-300:]
		}
		s.report.Tools = append(s.report.Tools, ScanToolStatus{Name: "jadx", Status: "failed", Detail: fmt.Sprintf("%v %s", err, detail)})
		return
	}
	version := scanToolVersion(ctx, append(scanToolArgv(jadx), "--version"))
	s.report.Tools = append(s.report.Tools, ScanToolStatus{
		Name: "jadx", Status: "used", Version: version,
		Detail: fmt.Sprintf("decompiled %d Java files; decompiler output is approximate around obfuscation, reflection and dynamic loading", len(files)),
	})
	s.scanDecompiled(files, "jadx")
}

func (s *packageScan) runApktool(ctx context.Context, apktool, apkPath, outDir string, timeout time.Duration) {
	argv := append(scanToolArgv(apktool), "d", "-f", "-o", outDir, apkPath)
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, argv[0], argv[1:]...) // #nosec G204 -- resolved apktool, fixed argv
	out, err := cmd.CombinedOutput()
	if _, statErr := os.Stat(filepath.Join(outDir, scanManifestName)); statErr != nil {
		detail := strings.TrimSpace(string(out))
		if len(detail) > 300 {
			detail = detail[len(detail)-300:]
		}
		s.report.Tools = append(s.report.Tools, ScanToolStatus{Name: "apktool", Status: "failed", Detail: fmt.Sprintf("%v %s", err, detail)})
		return
	}
	version := scanToolVersion(ctx, append(scanToolArgv(apktool), "--version"))
	s.report.Tools = append(s.report.Tools, ScanToolStatus{
		Name: "apktool", Status: "used", Version: version,
		Detail: "decoded manifest, resources and smali; a rebuild/resign tamper test needs an explicit emulator/device target and is not run by scan",
	})
	files := collectTextFiles(outDir, ".smali", 4000)
	files = append(files, collectTextFiles(filepath.Join(outDir, "res"), ".xml", 1000)...)
	if manifest, err := os.ReadFile(filepath.Join(outDir, scanManifestName)); err == nil { // #nosec G304 -- our scratch decode
		s.scanTextSecrets("apktool AndroidManifest.xml", string(manifest))
	}
	s.scanDecompiled(files, "apktool")
}

func collectTextFiles(root, suffix string, limit int) []scanTextBlob {
	var files []scanTextBlob
	var total int64
	_ = filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, suffix) || len(files) >= limit {
			return nil
		}
		info, err := entry.Info()
		if err != nil || info.Size() > scanMaxTextBytes || total > 128<<20 {
			return nil
		}
		data, err := os.ReadFile(path) // #nosec G304 G122 -- deep-scan scratch output in our isolated directory
		if err != nil {
			return nil
		}
		total += info.Size()
		rel, _ := filepath.Rel(root, path)
		files = append(files, scanTextBlob{location: filepath.ToSlash(rel), text: string(data)})
		return nil
	})
	return files
}

var decompiledRules = []struct {
	id, severity, title, attack, remediation string
	pattern                                  *regexp.Regexp
}{
	{"deep-webview-bridge-call", scanSeverityHigh, "JavaScript bridge registration in decompiled code",
		"native methods exposed to page JavaScript are reachable from any XSS in the WebView",
		"minimize the bridge, check origin per call, never bridge untrusted content",
		regexp.MustCompile(`addJavascriptInterface\s*\(`)},
	{"deep-trust-all", scanSeverityHigh, "Trust-all certificate verifier in decompiled code",
		"accepting every certificate enables man-in-the-middle on all connections",
		"use platform TLS verification; remove the custom TrustManager",
		regexp.MustCompile(`checkServerTrusted[^{]*\{\s*\}`)},
	{"deep-cleartext-url", scanSeverityMedium, "Cleartext URL in decompiled code",
		"http traffic is readable and modifiable on the network path",
		"move the endpoint to https",
		regexp.MustCompile(`"http://[^"]+"`)},
	{"deep-webview-file-access-on", scanSeverityHigh, "WebView universal file access enabled in decompiled code",
		"file-origin pages can read any origin, including app-private files reachable by URL",
		"disable allowUniversalAccessFromFileURLs and allowFileAccessFromFileURLs",
		regexp.MustCompile(`(allowUniversalAccessFromFileURLs|allowFileAccessFromFileURLs)\s*=\s*true|setAllow(UniversalAccess|FileAccess)FromFileURLs\(true\)`)},
	{"deep-dynamic-load", scanSeverityMedium, "Dynamic code loading in decompiled code",
		"code loaded outside the signed package bypasses review and signature guarantees",
		"ship code in the package or pin hash + signature of loaded code",
		regexp.MustCompile(`new (DexClassLoader|PathClassLoader|InMemoryDexClassLoader)\s*\(`)},
	{"deep-sql-concat", scanSeverityMedium, "SQL string concatenation in decompiled code",
		"concatenated SQL is injection into the app database",
		"use bound parameters everywhere",
		regexp.MustCompile(`(rawQuery|execSQL)\s*\([^)]*\+`)},
	{"deep-exec-concat", scanSeverityMedium, "Shell execution in decompiled code",
		"command execution with influenced arguments is command injection",
		"avoid shelling out; fixed argv, no shell, validated arguments",
		regexp.MustCompile(`(Runtime\.getRuntime\(\)\.exec|new ProcessBuilder)\s*\(`)},
}

func (s *packageScan) scanDecompiled(files []scanTextBlob, tool string) {
	for _, file := range files {
		s.scanTextSecrets(tool+" "+file.location, file.text)
		for _, rule := range decompiledRules {
			loc := rule.pattern.FindStringIndex(file.text)
			if loc != nil && rule.id == "deep-cleartext-url" && (strings.Contains(file.text[loc[0]:loc[1]], "schemas.android.com") || strings.Contains(file.text[loc[0]:loc[1]], "www.w3.org")) {
				loc = nil
			}
			if loc != nil {
				line := 1 + strings.Count(file.text[:loc[0]], "\n")
				s.add(ScanFinding{
					ID: rule.id, Severity: rule.severity, Confidence: scanSeverityMedium, Category: "deep",
					Title:      rule.title,
					Evidence:   tool + " output matches " + rule.pattern.String(),
					Location:   fmt.Sprintf("%s:%d", file.location, line),
					AttackPath: rule.attack, Remediation: rule.remediation, Owner: scanOwnerProject,
				})
			}
		}
	}
}

// finish sorts findings by severity then confidence, builds the
// summary and the ordered correction plan. Info findings are
// evidence, not plan steps.
func (s *packageScan) finish() {
	severityRank := map[string]int{scanSeverityCritical: 0, scanSeverityHigh: 1, scanSeverityMedium: 2, scanSeverityLow: 3, scanSeverityInfo: 4}
	confidenceRank := map[string]int{scanSeverityHigh: 0, scanSeverityMedium: 1, scanSeverityLow: 2}
	sort.SliceStable(s.report.Findings, func(i, j int) bool {
		a, b := s.report.Findings[i], s.report.Findings[j]
		if severityRank[a.Severity] != severityRank[b.Severity] {
			return severityRank[a.Severity] < severityRank[b.Severity]
		}
		if confidenceRank[a.Confidence] != confidenceRank[b.Confidence] {
			return confidenceRank[a.Confidence] < confidenceRank[b.Confidence]
		}
		return a.ID < b.ID
	})
	for _, finding := range s.report.Findings {
		s.report.Summary[finding.Severity]++
		if finding.Severity == scanSeverityInfo {
			continue
		}
		s.report.Plan = append(s.report.Plan, ScanPlanStep{
			Order:     len(s.report.Plan) + 1,
			FindingID: finding.ID,
			Action:    finding.Remediation,
			Owner:     finding.Owner,
			Verify:    "rebuild the package and rescan; finding " + finding.ID + " must be gone or explicitly accepted by the owner",
		})
	}
	if s.report.Findings == nil {
		s.report.Findings = []ScanFinding{}
	}
	if s.report.Plan == nil {
		s.report.Plan = []ScanPlanStep{}
	}
}
