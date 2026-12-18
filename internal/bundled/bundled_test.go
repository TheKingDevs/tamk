package bundled

import (
	"strings"
	"testing"
)

// The templates the wizard needs must be inside the binary: creating a
// Compose project from a lone executable is the regression this
// package exists to prevent.
func TestTemplateEmbedded(t *testing.T) {
	data, err := Template("ui_apk", "xml/AndroidManifestCompose.xml.tmpl")
	if err != nil {
		t.Fatalf("compose manifest template: %v", err)
	}
	if !strings.Contains(string(data), "<manifest") {
		t.Errorf("compose manifest template does not look like a manifest:\n%s", data)
	}
	for _, tc := range []struct{ typ, name string }{
		{"ui_apk", "xml/AndroidManifest.xml.tmpl"},
		{"ui_apk", "kotlin/MainActivityCompose.kt.tmpl"},
		{"webapp", "index.html.tmpl"},
		{"console", "Main.kt.tmpl"},
	} {
		if _, err := Template(tc.typ, tc.name); err != nil {
			t.Errorf("Template(%q, %q): %v", tc.typ, tc.name, err)
		}
	}
	if _, err := SecurityTemplate("GuardianBridge.kt.tmpl"); err != nil {
		t.Errorf("SecurityTemplate: %v", err)
	}
}

func TestTemplateRejectsTraversal(t *testing.T) {
	for _, tc := range []struct{ typ, name string }{
		{"ui_apk", "../webapp/index.html.tmpl"},
		{"../ui_apk", "xml/AndroidManifest.xml.tmpl"},
		{"ui_apk", "/etc/passwd"},
		{"ui_apk", `xml\AndroidManifest.xml.tmpl`},
		{"", "Main.kt.tmpl"},
		{"console", ""},
		{"console", "./Main.kt.tmpl"},
		{"console", "a//Main.kt.tmpl"},
	} {
		if _, err := Template(tc.typ, tc.name); err == nil {
			t.Errorf("Template(%q, %q) succeeded, want validation error", tc.typ, tc.name)
		}
	}
	if _, err := Template("ui_apk", "xml/DoesNotExist.xml.tmpl"); err == nil {
		t.Error("missing template succeeded, want error")
	}
}

func TestLibrariesJSONEmbedded(t *testing.T) {
	data := LibrariesJSON()
	if len(data) == 0 || !strings.Contains(string(data), `"kotlin-stdlib"`) {
		t.Errorf("embedded catalog looks wrong (%d bytes)", len(data))
	}
}
