package entity

import "testing"

// Template lookup ignores case and records the canonical spelling:
// the user wrote webLab, and weblab/WEBLAB must select the same
// template instead of failing on capitalization.
func TestLookupNamedTemplateCaseInsensitive(t *testing.T) {
	for input, want := range map[string]string{
		"simple":  "simple",
		"SIMPLE":  "simple",
		"counter": "counter",
		"Counter": "counter",
		"javaLab": "javaLab",
		"JAVALAB": "javaLab",
		"webLab":  "webLab",
		"weblab":  "webLab",
		"WEBLAB":  "webLab",
		" webLab": "webLab",
	} {
		tmpl, ok := LookupNamedTemplate(input)
		if !ok || tmpl.Name != want {
			t.Errorf("LookupNamedTemplate(%q) = %q, %v; want %q", input, tmpl.Name, ok, want)
		}
	}
	for _, input := range []string{"", "bogus", "web-lab", "console", "ui_apk"} {
		if _, ok := LookupNamedTemplate(input); ok {
			t.Errorf("LookupNamedTemplate(%q) succeeded, want unknown", input)
		}
	}
}

// The catalog is the contract the CLI lists: names, default app
// names and the type/framework each template implies.
func TestNamedTemplateCatalog(t *testing.T) {
	want := []NamedTemplate{
		{Name: "simple", DefaultName: "notify", Type: ProjectTypeUIAPK, Framework: UIFrameworkXML},
		{Name: "counter", DefaultName: "Counter", Type: ProjectTypeUIAPK, Framework: UIFrameworkCompose},
		{Name: "javaLab", DefaultName: "JavaLab", Type: ProjectTypeUIAPK, Framework: UIFrameworkXML, Language: LanguageJava},
		{Name: "webLab", DefaultName: "WebLab", Type: ProjectTypeWebApp},
	}
	if len(NamedTemplates) != len(want) {
		t.Fatalf("catalog has %d templates, want %d", len(NamedTemplates), len(want))
	}
	for i, w := range want {
		got := NamedTemplates[i]
		if got.Name != w.Name || got.DefaultName != w.DefaultName || got.Type != w.Type || got.Framework != w.Framework || got.EffectiveLanguage() != w.EffectiveLanguage() {
			t.Errorf("template %d = %+v, want %+v", i, got, w)
		}
		if got.Description == "" {
			t.Errorf("template %s has no description for the listing", got.Name)
		}
	}
	if names := NamedTemplateNames(); names != "simple, counter, javaLab, webLab" {
		t.Errorf("NamedTemplateNames() = %q", names)
	}
}

// A recorded template that no longer matches the project type is
// cleaned on normalize (hand-edited config), never kept as a false
// origin; a matching one is canonicalized.
func TestNormalizeTemplateField(t *testing.T) {
	p := &Project{Type: ProjectTypeUIAPK, UIFramework: UIFrameworkXML, Template: "SIMPLE"}
	p.NormalizeTypeFields()
	if p.Template != "simple" {
		t.Errorf("matching template = %q, want canonical simple", p.Template)
	}
	p = &Project{Type: ProjectTypeWebApp, Template: "simple"}
	p.NormalizeTypeFields()
	if p.Template != "" {
		t.Errorf("mismatched template kept: %q", p.Template)
	}
	p = &Project{Type: ProjectTypeConsole, Template: "counter"}
	p.NormalizeTypeFields()
	if p.Template != "" {
		t.Errorf("console template kept: %q", p.Template)
	}
}
