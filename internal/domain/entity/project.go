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

const (
	UIFrameworkXML     UIFramework = "xml"
	UIFrameworkCompose UIFramework = "compose"
)

type Project struct {
	Name        string
	Type        ProjectType
	Version     string
	Company     string
	PackageName string

	WebURL  string
	WebMode WebContentMode
	// AuthReturnURL is the deep link (custom scheme) or verified
	// https app link the site redirects to after a sign-in that ran
	// in a Custom Tab, so control returns to this app instead of
	// staying in the browser tab. External WebApp only.
	AuthReturnURL string
	UIFramework   UIFramework
	KeystorePath  string

	MinSDK    int
	TargetSDK int

	Security SecurityConfig `json:"security,omitempty"`

	CreatedAt string
	UpdatedAt string
}

// NormalizeTypeFields drops fields that do not belong to the project
// type, so a tamk.config never carries another engine's settings:
// web_url/web_mode/auth_return_url exist only on WebApp (the return
// link only on external ones), ui_framework only on ui_apk,
// and console projects carry no Android SDK levels. It runs on save
// and on load, so a config written by an older version (which leaked
// web_url into every project) is cleaned in memory instead of
// breaking the build.
func (p *Project) NormalizeTypeFields() {
	switch p.Type {
	case ProjectTypeWebApp:
		p.UIFramework = ""
		if p.WebMode != WebContentExternal {
			p.WebMode = WebContentInternal
			p.AuthReturnURL = ""
			if p.WebURL == "" {
				p.WebURL = "file:///android_asset/index.html"
			}
		}
	case ProjectTypeUIAPK:
		p.WebURL = ""
		p.WebMode = ""
		p.AuthReturnURL = ""
		if p.UIFramework != UIFrameworkCompose {
			p.UIFramework = UIFrameworkXML
		}
	case ProjectTypeConsole:
		p.WebURL = ""
		p.WebMode = ""
		p.AuthReturnURL = ""
		p.UIFramework = ""
		p.MinSDK = 0
		p.TargetSDK = 0
	}
}
