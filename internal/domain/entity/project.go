// Package entity holds the domain entities.
package entity

type ProjectType string

const (
	ProjectTypeWebApp  ProjectType = "webapp"
	ProjectTypeUIAPK   ProjectType = "ui_apk"
	ProjectTypeConsole ProjectType = "console"
)

type WebContentMode string

const (
	WebContentInternal WebContentMode = "internal"
	WebContentExternal WebContentMode = "external"
)

type UIFramework string

// Language is the project's primary source language. Mixed means
// Kotlin and Java sources compile together; the build always
// discovers the actual sources, so adding a .java file to a Kotlin
// project (or the reverse) works without editing the config, and
// this field records intent for creation, doctor and listings.
type Language string

const (
	LanguageKotlin Language = "kotlin"
	LanguageJava   Language = "java"
	LanguageMixed  Language = "mixed"
)

// UsesKotlin reports whether the language needs the Kotlin compiler.
func (l Language) UsesKotlin() bool { return l != LanguageJava }

// UsesJava reports whether the language needs javac for app sources
// (generated sources are Java in every project).
func (l Language) UsesJava() bool { return l == LanguageJava || l == LanguageMixed }

const (
	UIFrameworkXML     UIFramework = "xml"
	UIFrameworkCompose UIFramework = "compose"
)

type Project struct {
	Name string
	Type ProjectType
	// Template is the canonical named template the project was
	// created from ("simple", "counter", "webLab"), recorded in
	// tamk.config so the origin is visible. Empty for projects
	// created by --type or before named templates existed; the
	// build never depends on it.
	Template       string
	Language       Language
	Version        string
	VersionCode    int
	Company        string
	PackageName    string
	Dependencies   []string
	Profiles       map[string]BuildProfile
	Capabilities   []WebCapability
	OTA            *OTAConfig
	TemplateOrigin *TemplateOrigin

	WebURL  string
	WebMode WebContentMode
	// AuthReturnURL is the deep link (custom scheme) or verified
	// https app link the site redirects to after a sign-in that ran
	// in a Custom Tab, so control returns to this app instead of
	// staying in the browser tab. External WebApp only.
	AuthReturnURL string
	// IconSource records where an external WebApp's launcher icon
	// came from: "site" (the site's favicon), "local" (a file the
	// user chose) or "default" (the bundled artwork). Empty means a
	// project created before the origin was recorded; its icon is
	// never touched automatically. Only a "site" icon follows
	// web_url edits. Which web_url the current icon belongs to is
	// local build state (a hash in the project's cache directory),
	// not config: it would only duplicate web_url here.
	IconSource   string
	UIFramework  UIFramework
	KeystorePath string
	// LegacyIconSourceURL is the icon origin URL older configs
	// recorded next to icon_source. It is read on load so the
	// origin can migrate into the local state file, and it is
	// never written back: the next config save drops the field.
	LegacyIconSourceURL string

	MinSDK    int
	TargetSDK int

	Security SecurityConfig `json:"security,omitempty"`

	CreatedAt string
	UpdatedAt string
}

// Launcher icon origins recorded in tamk.config (external WebApp
// only; see Project.IconSource).
const (
	IconSourceSite    = "site"
	IconSourceLocal   = "local"
	IconSourceDefault = "default"
)

// NormalizeTypeFields drops fields that do not belong to the project
// type, so a tamk.config never carries another engine's settings:
// web_url/web_mode/auth_return_url exist only on WebApp (the return
// link and the icon origin only on external ones), ui_framework only
// on ui_apk, and console projects carry no Android SDK levels. It
// runs on save and on load, so a config written by an older version
// (which leaked web_url into every project) is cleaned in memory
// instead of breaking the build.
func (p *Project) NormalizeTypeFields() {
	switch p.Type {
	case ProjectTypeWebApp:
		p.UIFramework = ""
		if p.WebMode != WebContentExternal {
			p.WebMode = WebContentInternal
			p.AuthReturnURL = ""
			p.IconSource = ""
			p.LegacyIconSourceURL = ""
			if p.WebURL == "" {
				p.WebURL = "file:///android_asset/index.html"
			}
		}
	case ProjectTypeUIAPK:
		p.WebURL = ""
		p.WebMode = ""
		p.AuthReturnURL = ""
		p.IconSource = ""
		p.LegacyIconSourceURL = ""
		if p.UIFramework != UIFrameworkCompose {
			p.UIFramework = UIFrameworkXML
		}
	case ProjectTypeConsole:
		p.WebURL = ""
		p.WebMode = ""
		p.AuthReturnURL = ""
		p.IconSource = ""
		p.LegacyIconSourceURL = ""
		p.UIFramework = ""
		p.MinSDK = 0
		p.TargetSDK = 0
	}
	if p.Type == ProjectTypeConsole {
		p.Capabilities = nil
		p.OTA = nil
	}
	if p.Type != ProjectTypeWebApp || p.WebMode != WebContentInternal {
		p.OTA = nil
	}
	if p.Type != ProjectTypeWebApp {
		p.Capabilities = nil
	}
	if p.VersionCode < 1 {
		p.VersionCode = 1
	}
	switch p.Language {
	case LanguageJava, LanguageMixed:
	case LanguageKotlin, "":
		p.Language = LanguageKotlin
	default:
		p.Language = LanguageKotlin
	}
	if p.Type == ProjectTypeWebApp {
		// The WebApp runtime and activity are Kotlin today; Java
		// sources added by hand still compile (mixed discovery),
		// but the recorded primary language stays honest.
		if p.Language == LanguageJava {
			p.Language = LanguageMixed
		}
	}
	if p.UIFramework == UIFrameworkCompose && p.Language == LanguageJava {
		p.Language = LanguageMixed
	}
	// A recorded template only survives when it still matches the
	// type (and framework) it implies, in canonical spelling: a
	// hand-edited or stale config must not claim an origin the
	// project does not have, and cleaning it never breaks a build.
	if p.Template != "" {
		tmpl, ok := LookupNamedTemplate(p.Template)
		if !ok || tmpl.Type != p.Type || tmpl.Framework != p.UIFramework || (tmpl.Language != "" && tmpl.Language != p.Language) {
			p.Template = ""
		} else {
			p.Template = tmpl.Name
		}
	}
}
