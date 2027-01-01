package entity

import "strings"

type Template struct {
	Name         string
	SourcePath   string
	DestPath     string
	Placeholders map[string]string
}

type TemplateMapping struct {
	Dest     string
	Template string
	Internal bool
	// Binary marks a template whose bytes ship as-is (launcher icon
	// PNGs): placeholder substitution never runs over binary content.
	Binary bool
}

// NamedTemplate is a ready-made starting point offered by
// `tamk create --template <name>` and by the wizard. A template is
// not a new project type: it implies one of the existing types (and,
// for ui_apk, one framework) plus a default app name, so every
// build/dev/install path keeps working exactly as it does for a
// project created with --type. Creating by --type stays available
// for the plain starters (including console, which has no named
// template).
type NamedTemplate struct {
	// Name is the canonical spelling shown in listings and stored
	// in tamk.config. Lookup is case-insensitive, so "weblab",
	// "WEBLAB" and "webLab" all select the webLab template; the
	// canonical spelling is what gets recorded.
	Name string
	// Aliases are former spellings still accepted on input. They
	// never appear in listings; the canonical Name is recorded.
	Aliases []string
	// DefaultName is the app name used when the user does not give
	// one. An informed name always wins.
	DefaultName string
	Type        ProjectType
	// Framework is the ui_apk framework the template implies; empty
	// for webapp.
	Framework UIFramework
	// Language is the primary source language the template
	// implies; empty means Kotlin (the historical templates).
	Language    Language
	Description string
}

// NamedTemplates is the catalog, in listing order.
var NamedTemplates = []NamedTemplate{
	{
		Name:        "simple",
		DefaultName: "notify",
		Type:        ProjectTypeUIAPK,
		Framework:   UIFrameworkXML,
		Description: "XML notification lab: every notification style, channels, light/dark theme",
	},
	{
		Name:        "counter",
		DefaultName: "Counter",
		Type:        ProjectTypeUIAPK,
		Framework:   UIFrameworkCompose,
		Description: "Compose tap counter",
	},
	{
		Name:        "tasker",
		Aliases:     []string{"taker", "javaLab"},
		DefaultName: "Tasker",
		Type:        ProjectTypeUIAPK,
		Framework:   UIFrameworkXML,
		Language:    LanguageJava,
		Description: "Tasker task inbox in Java: XML views, search, categories, persistence, dark/light theme, tests",
	},
	{
		Name:        "webLab",
		DefaultName: "WebLab",
		Type:        ProjectTypeWebApp,
		Description: "WebApp with internal assets or an external URL",
	},
}

// LookupNamedTemplate resolves a user-typed template name to its
// catalog entry. Matching ignores case and surrounding spaces; the
// returned entry always carries the canonical spelling.
func LookupNamedTemplate(name string) (NamedTemplate, bool) {
	name = strings.TrimSpace(name)
	for _, tmpl := range NamedTemplates {
		if strings.EqualFold(name, tmpl.Name) {
			return tmpl, true
		}
		for _, alias := range tmpl.Aliases {
			if strings.EqualFold(name, alias) {
				return tmpl, true
			}
		}
	}
	return NamedTemplate{}, false
}

// NamedTemplateNames lists the canonical names for error messages,
// e.g. "simple, counter, tasker, webLab".
func NamedTemplateNames() string {
	names := make([]string, len(NamedTemplates))
	for i, tmpl := range NamedTemplates {
		names[i] = tmpl.Name
	}
	return strings.Join(names, ", ")
}

// TypeLabel names the engine a template implies, the way listings
// show it: "ui_apk (xml)", "ui_apk (compose)" or "webapp".
func (t NamedTemplate) TypeLabel() string {
	label := string(t.Type)
	if t.Framework != "" {
		label += " (" + string(t.Framework) + ")"
	}
	if t.Language == LanguageJava {
		label += " · java"
	}
	return label
}

// EffectiveLanguage is the primary language a template creates.
func (t NamedTemplate) EffectiveLanguage() Language {
	if t.Language != "" {
		return t.Language
	}
	return LanguageKotlin
}
