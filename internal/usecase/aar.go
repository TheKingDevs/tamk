package usecase

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// AAR (Android library archive) support.
//
// An AAR is a zip with a fixed layout: classes.jar (plus optional
// libs/*.jar), res/, assets/, jni/<abi>/*.so, AndroidManifest.xml,
// R.txt (the resource symbols the library was compiled against) and
// proguard.txt (consumer keep rules). Extraction is selective and
// contained: only those entries land on disk, zip-slip and symlink
// entries are rejected, and sizes are bounded, because AARs are
// downloaded code.

type aarLibrary struct {
	// Label identifies the library in errors ("androidx.core:core:1.20.0"
	// or the file name for a manually installed AAR).
	Label         string
	Package       string
	Dir           string
	ClassesJars   []string
	ResDir        string
	AssetsDir     string
	JNIDir        string
	ManifestData  []byte
	RTxtData      []byte
	ProguardData  []byte
	MinCompileSDK compileSDK
	Depth         int
}

const (
	maxAARFileBytes  = 256 << 20
	maxAARTotalBytes = 512 << 20
)

// aarEntryAllowed reports whether an AAR entry is extracted. lint.jar,
// public.txt, baseline profiles and license files are build-time or
// informational and never reach the APK.
func aarEntryAllowed(name string) bool {
	switch name {
	case "AndroidManifest.xml", "classes.jar", "R.txt", "proguard.txt",
		"META-INF/com/android/build/gradle/aar-metadata.properties":
		return true
	}
	if strings.HasPrefix(name, "res/") || strings.HasPrefix(name, "assets/") ||
		strings.HasPrefix(name, "jni/") {
		return true
	}
	if strings.HasPrefix(name, "libs/") && strings.HasSuffix(name, ".jar") &&
		!strings.Contains(strings.TrimPrefix(name, "libs/"), "/") {
		return true
	}
	return false
}

// extractAAR unpacks aarPath into destDir (atomically, via a sibling
// temp directory) and describes the result. An existing complete
// extraction is reused: AARs are immutable per coordinate+version, so
// the cache never needs invalidation beyond the version in the path.
func extractAAR(aarPath, destDir, label string) (*aarLibrary, error) {
	if _, err := os.Stat(filepath.Join(destDir, ".tamk-complete")); err != nil {
		if err := extractAARFresh(aarPath, destDir); err != nil {
			return nil, fmt.Errorf("%s: %w", label, err)
		}
	}
	lib := &aarLibrary{Label: label, Dir: destDir}
	if data, err := os.ReadFile(filepath.Join(destDir, "AndroidManifest.xml")); err == nil {
		lib.ManifestData = data
		if root, err := parseManifest(data); err == nil {
			lib.Package = root.attr("package")
		}
	}
	if data, err := os.ReadFile(filepath.Join(destDir, "R.txt")); err == nil {
		lib.RTxtData = data
	}
	if data, err := os.ReadFile(filepath.Join(destDir, "proguard.txt")); err == nil {
		lib.ProguardData = data
	}
	if data, err := os.ReadFile(filepath.Join(destDir, "META-INF", "com", "android", "build", "gradle", "aar-metadata.properties")); err == nil {
		lib.MinCompileSDK = parseAARMetadataMinCompileSDK(string(data))
	}
	if jar := filepath.Join(destDir, "classes.jar"); fileExists(jar) {
		lib.ClassesJars = append(lib.ClassesJars, jar)
	}
	if libs, err := filepath.Glob(filepath.Join(destDir, "libs", "*.jar")); err == nil {
		sort.Strings(libs)
		lib.ClassesJars = append(lib.ClassesJars, libs...)
	}
	if dirExists(filepath.Join(destDir, "res")) {
		lib.ResDir = filepath.Join(destDir, "res")
	}
	if dirExists(filepath.Join(destDir, "assets")) {
		lib.AssetsDir = filepath.Join(destDir, "assets")
	}
	if dirExists(filepath.Join(destDir, "jni")) {
		lib.JNIDir = filepath.Join(destDir, "jni")
	}
	return lib, nil
}

func extractAARFresh(aarPath, destDir string) error {
	reader, err := zip.OpenReader(aarPath)
	if err != nil {
		return fmt.Errorf("open AAR: %w", err)
	}
	defer reader.Close()

	parent := filepath.Dir(destDir)
	if err := os.MkdirAll(parent, 0o755); err != nil {
		return err
	}
	tmpDir, err := os.MkdirTemp(parent, ".tamk-aar-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	var total int64
	for _, f := range reader.File {
		name := filepath.ToSlash(f.Name)
		if !aarEntryAllowed(name) {
			continue
		}
		if f.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("AAR entry %q is a symlink", name)
		}
		target := filepath.Join(tmpDir, filepath.FromSlash(name))
		if target != tmpDir && !strings.HasPrefix(target, tmpDir+string(os.PathSeparator)) {
			return fmt.Errorf("AAR entry %q escapes destination", name)
		}
		if f.FileInfo().IsDir() {
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
			continue
		}
		if f.UncompressedSize64 > maxAARFileBytes {
			return fmt.Errorf("AAR entry %q exceeds %d bytes", name, maxAARFileBytes)
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
		if err != nil {
			rc.Close()
			return err
		}
		written, copyErr := io.Copy(out, io.LimitReader(rc, maxAARFileBytes+1))
		rc.Close()
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		if closeErr != nil {
			return closeErr
		}
		if written > maxAARFileBytes {
			return fmt.Errorf("AAR entry %q exceeds %d bytes", name, maxAARFileBytes)
		}
		total += written
		if total > maxAARTotalBytes {
			return fmt.Errorf("AAR extracted size exceeds %d bytes", maxAARTotalBytes)
		}
	}
	if err := os.WriteFile(filepath.Join(tmpDir, ".tamk-complete"), []byte("ok\n"), 0o644); err != nil {
		return err
	}
	// Another build may have completed this extraction while we
	// worked (parallel builds share the cache): keep theirs, drop
	// ours. Only a partial previous extraction is replaced.
	if _, err := os.Stat(filepath.Join(destDir, ".tamk-complete")); err == nil {
		return nil
	}
	if err := os.RemoveAll(destDir); err != nil {
		return err
	}
	if err := os.Rename(tmpDir, destDir); err != nil {
		if _, statErr := os.Stat(filepath.Join(destDir, ".tamk-complete")); statErr == nil {
			return nil
		}
		return err
	}
	return nil
}

// parseAARMetadataMinCompileSDK reads both halves of the compile
// level an AAR declares: minCompileSdk and minCompileMinorSdk. The
// minor is not decoration — Compose 1.13.1 declares 37.1, and
// dropping it compiled those libraries against the 37.0 jar.
func parseAARMetadataMinCompileSDK(data string) compileSDK {
	var sdk compileSDK
	for _, line := range strings.Split(data, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		n, err := strconv.Atoi(strings.TrimSpace(value))
		if err != nil {
			continue
		}
		switch key {
		case "minCompileSdk":
			sdk.Major = n
		case "minCompileMinorSdk":
			sdk.Minor = n
		}
	}
	return sdk
}

func fileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

func dirExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

// --- AndroidManifest.xml model and merge ---

const (
	androidNS = "http://schemas.android.com/apk/res/android"
	toolsNS   = "http://schemas.android.com/tools"
)

type manifestAttr struct {
	Name  string // prefix:local, or local
	Value string
}

// Manifest element names for the components tamk inspects and
// rewrites, shared so the merge, hardening and quality passes can
// never disagree on a spelling.
const (
	componentApplication   = "application"
	componentActivity      = "activity"
	componentActivityAlias = "activity-alias"
	componentService       = "service"
	componentReceiver      = "receiver"
	componentProvider      = "provider"
)

type manifestNode struct {
	Name     string
	Attrs    []manifestAttr
	NSDecls  []manifestAttr // xmlns:prefix declarations (root only)
	Children []*manifestNode
	Text     string
}

func (n *manifestNode) attr(name string) string {
	for _, a := range n.Attrs {
		if a.Name == name {
			return a.Value
		}
	}
	return ""
}

func (n *manifestNode) setAttr(name, value string) {
	for i := range n.Attrs {
		if n.Attrs[i].Name == name {
			n.Attrs[i].Value = value
			return
		}
	}
	n.Attrs = append(n.Attrs, manifestAttr{Name: name, Value: value})
}

func (n *manifestNode) child(name string) *manifestNode {
	for _, c := range n.Children {
		if c.Name == name {
			return c
		}
	}
	return nil
}

// parseManifest parses a manifest into a node tree preserving attribute
// order. Namespace URIs become their conventional prefixes.
func parseManifest(data []byte) (*manifestNode, error) {
	decoder := xml.NewDecoder(bytes.NewReader(data))
	prefixes := map[string]string{androidNS: "android", toolsNS: "tools"}
	var stack []*manifestNode
	var root *manifestNode
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("parse AndroidManifest.xml: %w", err)
		}
		switch tok := token.(type) {
		case xml.StartElement:
			node := &manifestNode{Name: tok.Name.Local}
			for _, attr := range tok.Attr {
				switch attr.Name.Space {
				case "xmlns":
					// Namespace declaration: remember the prefix so
					// attributes in that namespace keep it, and keep
					// the declaration for serialization.
					prefixes[attr.Value] = attr.Name.Local
					node.NSDecls = append(node.NSDecls, manifestAttr{Name: "xmlns:" + attr.Name.Local, Value: attr.Value})
				case "":
					node.Attrs = append(node.Attrs, manifestAttr{Name: attr.Name.Local, Value: attr.Value})
				default:
					prefix := prefixes[attr.Name.Space]
					if prefix == "" {
						prefix = "ns" + strconv.Itoa(len(prefixes))
						prefixes[attr.Name.Space] = prefix
					}
					node.Attrs = append(node.Attrs, manifestAttr{Name: prefix + ":" + attr.Name.Local, Value: attr.Value})
				}
			}
			if len(stack) > 0 {
				parent := stack[len(stack)-1]
				parent.Children = append(parent.Children, node)
			} else if root == nil {
				root = node
			}
			stack = append(stack, node)
		case xml.EndElement:
			if len(stack) > 0 {
				stack = stack[:len(stack)-1]
			}
		case xml.CharData:
			if len(stack) > 0 {
				if text := strings.TrimSpace(string(tok)); text != "" {
					stack[len(stack)-1].Text += text
				}
			}
		}
	}
	if root == nil {
		return nil, fmt.Errorf("empty AndroidManifest.xml")
	}
	return root, nil
}

func (n *manifestNode) writeXML(buf *bytes.Buffer, indent string) {
	buf.WriteString(indent + "<" + n.Name)
	for _, a := range n.NSDecls {
		buf.WriteString(" " + a.Name + "=\"" + escapeXMLAttr(a.Value) + "\"")
	}
	for _, a := range n.Attrs {
		buf.WriteString(" " + a.Name + "=\"" + escapeXMLAttr(a.Value) + "\"")
	}
	if len(n.Children) == 0 && n.Text == "" {
		buf.WriteString(" />\n")
		return
	}
	buf.WriteString(">")
	if n.Text != "" {
		buf.WriteString(escapeXMLText(n.Text))
	}
	if len(n.Children) > 0 {
		buf.WriteString("\n")
		for _, child := range n.Children {
			child.writeXML(buf, indent+"    ")
		}
		buf.WriteString(indent)
	}
	buf.WriteString("</" + n.Name + ">\n")
}

var xmlAttrEscaper = strings.NewReplacer(
	"&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;",
)

func escapeXMLAttr(s string) string { return xmlAttrEscaper.Replace(s) }
func escapeXMLText(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// mergeManifests merges library manifests into the app manifest.
//
// Rules (the app always wins):
//   - root attributes (package, versionCode/Name) come from the app;
//   - uses-sdk: minSdkVersion is the maximum of app and libraries (a
//     library cannot run below its own minimum), targetSdkVersion is
//     the app's when set;
//   - application attributes: app wins, libraries fill gaps (this is
//     how androidx.core's appComponentFactory reaches the final APK);
//   - application children (activity, service, receiver, provider,
//     meta-data, ...) and top-level permission/feature elements are
//     keyed by android:name: the first element wins for attributes it
//     sets, later elements with the same key fill attribute gaps and
//     merge their children (meta-data, intent-filter, ...) instead of
//     being dropped whole — several libraries declare the same
//     provider with different meta-data children, and every child
//     must survive the merge;
//   - ${applicationId} placeholders in library manifests expand to the
//     app package, and relative class names (.Foo) in library
//     manifests expand against the library package;
//   - tools:node="remove" in the app drops the matching library
//     element; other tools:* attributes are stripped;
//   - a library activity/service/receiver with an intent-filter but no
//     android:exported gets exported="false" so targetSdk 31+ builds
//     do not fail on old libraries.
func mergeManifests(appData []byte, libs []*aarLibrary) ([]byte, error) {
	app, err := mergeManifestTree(appData, libs)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	buf.WriteString("<?xml version=\"1.0\" encoding=\"utf-8\"?>\n")
	app.writeXML(&buf, "")
	return buf.Bytes(), nil
}

func mergeManifestTree(appData []byte, libs []*aarLibrary) (*manifestNode, error) {
	return mergeManifestTreeForApplication(appData, libs, "")
}

func mergeManifestTreeForApplication(appData []byte, libs []*aarLibrary, applicationPackage string) (*manifestNode, error) {
	app, err := parseManifest(appData)
	if err != nil {
		return nil, err
	}
	appPackage := app.attr("package")
	if appPackage == "" {
		return nil, fmt.Errorf("app AndroidManifest.xml has no package attribute")
	}
	if applicationPackage == "" {
		applicationPackage = appPackage
	}
	expandApplicationPlaceholders(app, appPackage, applicationPackage)

	// Collect app-side removals first.
	removed := map[string]bool{}
	collectRemovals(app, removed)
	stripToolsAttrs(app)

	var libNSDecls []manifestAttr
	appSDK := app.child("uses-sdk")
	appApplication := app.child(componentApplication)

	for _, lib := range libs {
		if len(lib.ManifestData) == 0 {
			continue
		}
		libRoot, err := parseManifest(lib.ManifestData)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", lib.Label, err)
		}
		prepareLibraryManifest(libRoot, lib.Package, appPackage)
		libNSDecls = append(libNSDecls, libRoot.NSDecls...)

		for _, child := range libRoot.Children {
			switch child.Name {
			case "uses-sdk":
				mergeUsesSDK(app, appSDK, child)
				appSDK = app.child("uses-sdk")
			case componentApplication:
				if appApplication == nil {
					app.Children = append(app.Children, child)
					appApplication = child
					continue
				}
				for _, attr := range child.Attrs {
					if appApplication.attr(attr.Name) == "" {
						appApplication.setAttr(attr.Name, attr.Value)
					}
				}
				for _, element := range child.Children {
					if removed[elementKey(element)] {
						continue
					}
					if existing := findElement(appApplication.Children, element); existing != nil {
						mergeManifestElement(existing, element, removed)
					} else {
						appApplication.Children = append(appApplication.Children, element)
					}
				}
			default:
				if removed[elementKey(child)] {
					continue
				}
				if existing := findElement(app.Children, child); existing != nil {
					// Same-key top-level elements (e.g. <queries>)
					// merge their children instead of the first
					// element replacing the library's whole.
					mergeManifestElement(existing, child, removed)
					continue
				}
				app.Children = append(app.Children, child)
			}
		}
	}

	// Exported defaults for merged components.
	if appApplication != nil {
		for _, element := range appApplication.Children {
			switch element.Name {
			case componentActivity, componentActivityAlias, componentService, componentReceiver:
				if element.attr("android:exported") == "" && element.child("intent-filter") != nil {
					element.setAttr("android:exported", "false")
				}
			}
		}
	}

	// Namespace declarations: the app's win, libraries fill gaps
	// (a library element may use a prefix only its manifest declared).
	declared := map[string]bool{"xmlns:tools": true}
	decls := []manifestAttr{{Name: "xmlns:android", Value: androidNS}}
	declared["xmlns:android"] = true
	for _, decl := range append(append([]manifestAttr(nil), app.NSDecls...), libNSDecls...) {
		if !declared[decl.Name] {
			declared[decl.Name] = true
			decls = append(decls, decl)
		}
	}
	app.NSDecls = decls
	return app, nil
}

func elementKey(n *manifestNode) string {
	return n.Name + "\x00" + n.attr("android:name")
}

func findElement(children []*manifestNode, want *manifestNode) *manifestNode {
	key := elementKey(want)
	for _, child := range children {
		if elementKey(child) == key {
			return child
		}
	}
	return nil
}

// mergeManifestElement folds src into dst, two elements that share the
// same key (element name + android:name). dst wins for attributes it
// already sets; src fills gaps. Children merge recursively by key, so
// meta-data declared by different libraries under the same provider
// all survive. Unkeyed children (intent-filter, intent) accumulate
// unless an identical one is already present.
func mergeManifestElement(dst, src *manifestNode, removed map[string]bool) {
	for _, attr := range src.Attrs {
		if dst.attr(attr.Name) == "" {
			dst.setAttr(attr.Name, attr.Value)
		}
	}
	for _, child := range src.Children {
		if removed[elementKey(child)] {
			continue
		}
		if child.attr("android:name") == "" {
			if !hasIdenticalChild(dst.Children, child) {
				dst.Children = append(dst.Children, child)
			}
			continue
		}
		if existing := findElement(dst.Children, child); existing != nil {
			mergeManifestElement(existing, child, removed)
		} else {
			dst.Children = append(dst.Children, child)
		}
	}
}

func hasIdenticalChild(children []*manifestNode, want *manifestNode) bool {
	var wantBuf bytes.Buffer
	want.writeXML(&wantBuf, "")
	for _, child := range children {
		if child.Name != want.Name {
			continue
		}
		var buf bytes.Buffer
		child.writeXML(&buf, "")
		if buf.String() == wantBuf.String() {
			return true
		}
	}
	return false
}

func collectRemovals(n *manifestNode, removed map[string]bool) {
	kept := n.Children[:0]
	for _, child := range n.Children {
		if child.attr("tools:node") == "remove" {
			removed[elementKey(child)] = true
			continue
		}
		collectRemovals(child, removed)
		kept = append(kept, child)
	}
	n.Children = kept
}

func stripToolsAttrs(n *manifestNode) {
	kept := n.Attrs[:0]
	for _, a := range n.Attrs {
		if strings.HasPrefix(a.Name, "tools:") {
			continue
		}
		kept = append(kept, a)
	}
	n.Attrs = kept
	for _, child := range n.Children {
		stripToolsAttrs(child)
	}
}

func mergeUsesSDK(app, appSDK, libSDK *manifestNode) {
	if appSDK == nil {
		clone := *libSDK
		clone.Attrs = append([]manifestAttr(nil), libSDK.Attrs...)
		app.Children = append([]*manifestNode{&clone}, app.Children...)
		return
	}
	libMin, _ := strconv.Atoi(libSDK.attr("android:minSdkVersion"))
	appMin, _ := strconv.Atoi(appSDK.attr("android:minSdkVersion"))
	if libMin > appMin {
		appSDK.setAttr("android:minSdkVersion", strconv.Itoa(libMin))
	}
	if appSDK.attr("android:targetSdkVersion") == "" && libSDK.attr("android:targetSdkVersion") != "" {
		appSDK.setAttr("android:targetSdkVersion", libSDK.attr("android:targetSdkVersion"))
	}
}

// prepareLibraryManifest expands placeholders and relative class names
// in a library manifest and strips build-only attributes.
func prepareLibraryManifest(root *manifestNode, libPackage, appPackage string) {
	if libPackage == "" {
		libPackage = root.attr("package")
	}
	var walk func(n *manifestNode)
	walk = func(n *manifestNode) {
		for i := range n.Attrs {
			value := strings.ReplaceAll(n.Attrs[i].Value, "${applicationId}", appPackage)
			n.Attrs[i].Value = value
		}
		switch n.Name {
		case componentApplication, componentActivity, componentActivityAlias, componentService, componentReceiver, componentProvider, "instrumentation":
			if name := n.attr("android:name"); strings.HasPrefix(name, ".") && libPackage != "" {
				n.setAttr("android:name", libPackage+name)
			}
			if target := n.attr("android:targetActivity"); strings.HasPrefix(target, ".") && libPackage != "" {
				n.setAttr("android:targetActivity", libPackage+target)
			}
		}
		for _, child := range n.Children {
			walk(child)
		}
	}
	walk(root)
	stripToolsAttrs(root)
}

// --- R class generation for libraries ---

type resourceSymbol struct {
	Type  string
	Name  string
	Value string // initializer from the app R.java (int or int[] literal)
	Array bool
}

var (
	rJavaClassPattern = regexp.MustCompile(`public static final class (\w+) \{`)
	// int[] (styleable) initializers span multiple lines inside braces.
	// Release links use --non-final-ids so the resource shrinker can
	// track R references; debug links keep final IDs. Accept both.
	rJavaFieldPattern = regexp.MustCompile(`(?s)public static (?:final )?(int\[\]|int) (\w+)\s*=\s*(\{.*?\}|[^;]+);`)
	rTxtPattern       = regexp.MustCompile(`^(int\[\]|int) (\w+) (\S+)`)
)

// parseAppRJava reads the R.java aapt2 generated for the app package:
// every resource symbol with its final ID.
func parseAppRJava(data []byte) map[string]resourceSymbol {
	symbols := map[string]resourceSymbol{}
	content := string(data)
	classes := rJavaClassPattern.FindAllStringSubmatchIndex(content, -1)
	for i, class := range classes {
		typeName := content[class[2]:class[3]]
		start := class[1]
		end := len(content)
		if i+1 < len(classes) {
			end = classes[i+1][0]
		}
		for _, m := range rJavaFieldPattern.FindAllStringSubmatch(content[start:end], -1) {
			value := strings.Join(strings.Fields(m[3]), " ")
			symbols[typeName+"/"+m[2]] = resourceSymbol{
				Type: typeName, Name: m[2], Value: value, Array: m[1] == "int[]",
			}
		}
	}
	return symbols
}

// parseRTxt reads an AAR R.txt: the symbols the library was compiled
// against (values are placeholders, final IDs come from the app link).
func parseRTxt(data []byte) []resourceSymbol {
	var symbols []resourceSymbol
	for _, line := range strings.Split(string(data), "\n") {
		m := rTxtPattern.FindStringSubmatch(strings.TrimSpace(line))
		if m == nil {
			continue
		}
		symbols = append(symbols, resourceSymbol{Type: m[2], Name: m[3], Array: m[1] == "int[]"})
	}
	return symbols
}

// generateLibraryRJava emits an R.java for a library package containing
// exactly the symbols in its R.txt, with the final IDs from the app
// link. Library bytecode references these fields by package, so without
// this class the APK crashes with NoClassDefFoundError. Fields are
// non-final, matching library R semantics. Symbols missing from the
// final link (resource removed by configuration filtering) are
// reported so the caller can warn.
func generateLibraryRJava(pkg string, rTxt []byte, appSymbols map[string]resourceSymbol) (string, []string) {
	byType := map[string][]resourceSymbol{}
	var missing []string
	for _, want := range parseRTxt(rTxt) {
		sym, ok := appSymbols[want.Type+"/"+want.Name]
		if !ok {
			missing = append(missing, want.Type+"/"+want.Name)
			continue
		}
		byType[sym.Type] = append(byType[sym.Type], sym)
	}
	types := make([]string, 0, len(byType))
	for t := range byType {
		types = append(types, t)
	}
	sort.Strings(types)

	var buf strings.Builder
	buf.WriteString("package " + pkg + ";\n\npublic final class R {\n")
	for _, t := range types {
		fields := byType[t]
		sort.Slice(fields, func(i, j int) bool { return fields[i].Name < fields[j].Name })
		buf.WriteString("  public static final class " + t + " {\n")
		for _, field := range fields {
			kind := "int"
			if field.Array {
				kind = "int[]"
			}
			buf.WriteString("    public static " + kind + " " + field.Name + " = " + field.Value + ";\n")
		}
		buf.WriteString("  }\n")
	}
	buf.WriteString("}\n")
	return buf.String(), missing
}
