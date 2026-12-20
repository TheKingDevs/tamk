package bundled

import (
	"bytes"
	"image/png"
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
	if _, err := Template("security/kotlin", "GuardianBridge.kt.tmpl"); err != nil {
		t.Errorf("security template: %v", err)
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

// Every official template credits the organization on its surface, and
// each Android type carries its own adaptive launcher icon instead of
// the prototype purple square.
func TestTemplateCreditsAndLauncherIcons(t *testing.T) {
	for _, tc := range []struct{ typ, name string }{
		{"ui_apk", "xml/activity_main.xml.tmpl"},
		{"ui_apk", "kotlin/MainActivityCompose.kt.tmpl"},
		{"webapp", "index.html.tmpl"},
		{"webapp", "xml/strings.xml.tmpl"},
		{"console", "Main.kt.tmpl"},
	} {
		data, err := Template(tc.typ, tc.name)
		if err != nil {
			t.Fatalf("Template(%q, %q): %v", tc.typ, tc.name, err)
		}
		if !strings.Contains(string(data), "Desenvolvido pela TheKingDevs") {
			t.Errorf("%s/%s missing organization credit", tc.typ, tc.name)
		}
	}
	// Each Android type carries its own launcher artwork: an adaptive
	// foreground PNG at every density plus square and round fallback
	// mipmaps for pre-API 26 launchers, over a background in the color
	// the artwork was drawn on (white for the XML bell and the Compose
	// counter, black for the WebApp globe).
	wantBackground := map[string]string{
		"xml": "#FFFFFF", "compose": "#FFFFFF", "webapp": "#000000",
	}
	foregroundSizes := map[string]int{
		"mdpi": 108, "hdpi": 162, "xhdpi": 216, "xxhdpi": 324, "xxxhdpi": 432,
	}
	fallbackSizes := map[string]int{
		"mdpi": 48, "hdpi": 72, "xhdpi": 96, "xxhdpi": 144, "xxxhdpi": 192,
	}
	for _, tc := range []struct{ typ, kind string }{
		{"ui_apk", "xml"},
		{"ui_apk", "compose"},
		{"webapp", "webapp"},
	} {
		background, err := Template(tc.typ, "xml/icon_"+tc.kind+"_background.xml.tmpl")
		if err != nil {
			t.Fatalf("%s icon background: %v", tc.kind, err)
		}
		if !strings.Contains(string(background), wantBackground[tc.kind]) {
			t.Errorf("%s background = %s, want fill %s", tc.kind, background, wantBackground[tc.kind])
		}
		adaptive, err := Template(tc.typ, "xml/icon_"+tc.kind+"_adaptive.xml.tmpl")
		if err != nil {
			t.Fatalf("%s adaptive icon: %v", tc.kind, err)
		}
		if !strings.Contains(string(adaptive), "<adaptive-icon") ||
			!strings.Contains(string(adaptive), "@drawable/ic_launcher_foreground") {
			t.Errorf("%s adaptive icon malformed:\n%s", tc.kind, adaptive)
		}
		for dpi, size := range foregroundSizes {
			data, err := Template(tc.typ, "icons/"+tc.kind+"/foreground-"+dpi+".png")
			if err != nil {
				t.Fatalf("%s foreground %s: %v", tc.kind, dpi, err)
			}
			cfg, err := png.DecodeConfig(bytes.NewReader(data))
			if err != nil || cfg.Width != size || cfg.Height != size {
				t.Errorf("%s foreground %s = %dx%d (%v), want %dx%d",
					tc.kind, dpi, cfg.Width, cfg.Height, err, size, size)
			}
		}
		for dpi, size := range fallbackSizes {
			for _, name := range []string{"launcher-", "launcher-round-"} {
				data, err := Template(tc.typ, "icons/"+tc.kind+"/"+name+dpi+".png")
				if err != nil {
					t.Fatalf("%s %s%s: %v", tc.kind, name, dpi, err)
				}
				cfg, err := png.DecodeConfig(bytes.NewReader(data))
				if err != nil || cfg.Width != size || cfg.Height != size {
					t.Errorf("%s %s%s = %dx%d (%v), want %dx%d",
						tc.kind, name, dpi, cfg.Width, cfg.Height, err, size, size)
				}
			}
		}
	}
}

// The install page ships inside the binary as real files; a lone
// executable must serve it without an asset tree next to it.
func TestInstallPageEmbedded(t *testing.T) {
	for name, marker := range map[string]string{
		"install/index.html.tmpl": "{{.AppName}}",
		"install/install.css":     "prefers-color-scheme",
		"install/install.js":      "tamk-install-theme",
	} {
		data, err := Page(name)
		if err != nil {
			t.Fatalf("Page(%q): %v", name, err)
		}
		if !strings.Contains(string(data), marker) {
			t.Errorf("Page(%q) missing %q", name, marker)
		}
	}
	for _, name := range []string{"../templates/webapp/index.html.tmpl", "/etc/passwd", `install\install.css`, ""} {
		if _, err := Page(name); err == nil {
			t.Errorf("Page(%q) accepted, want rejection", name)
		}
	}
}
