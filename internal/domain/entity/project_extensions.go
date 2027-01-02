package entity

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

// BuildProfile is one named build configuration in tamk.config. It
// deliberately carries no password: signing names a keystore only,
// and the password still comes from the prompt or the environment.
type BuildProfile struct {
	Extends           string `json:"extends,omitempty"`
	APIURL            string `json:"api_url,omitempty"`
	PackageSuffix     string `json:"package_suffix,omitempty"`
	VersionNameSuffix string `json:"version_name_suffix,omitempty"`
	Keystore          string `json:"keystore,omitempty"`
	Target            string `json:"target,omitempty"`
	Guardian          *bool  `json:"guardian,omitempty"`
	Debuggable        *bool  `json:"debuggable,omitempty"`
}

func (p *BuildProfile) UnmarshalJSON(data []byte) error {
	type alias BuildProfile
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var value alias
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	*p = BuildProfile(value)
	return nil
}

// ResolvedBuildProfile is the effective profile after inheritance.
type ResolvedBuildProfile struct {
	Name              string
	Debug             bool
	APIURL            string
	PackageSuffix     string
	VersionNameSuffix string
	Keystore          string
	Target            string
	Guardian          bool
}

var (
	profileNamePattern   = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)
	packageSuffixPattern = regexp.MustCompile(`^\.[a-z][a-z0-9_]*(\.[a-z][a-z0-9_]*)*$`)
	dependencyPattern    = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._+-]*:[A-Za-z0-9][A-Za-z0-9._+-]*:[A-Za-z0-9][A-Za-z0-9._+-]*$`)
)

// DefaultBuildProfiles are written into new Android projects. The
// development profile is debuggable and installs beside production;
// staging is a hardened build with its own application id.
func DefaultBuildProfiles() map[string]BuildProfile {
	return map[string]BuildProfile{
		"development": {Extends: "debug", PackageSuffix: ".dev", VersionNameSuffix: "-dev"},
		"staging":     {Extends: "release", PackageSuffix: ".staging", VersionNameSuffix: "-staging"},
		"production":  {Extends: "release"},
	}
}

// ResolveBuildProfile resolves name against built-ins and project
// profiles. Empty means the historical default: release, or debug
// when the caller explicitly asked for a debug build.
func (p *Project) ResolveBuildProfile(name string, debugFlag bool) (ResolvedBuildProfile, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		if debugFlag {
			name = "debug"
		} else {
			name = "release"
		}
	}
	if !profileNamePattern.MatchString(name) {
		return ResolvedBuildProfile{}, fmt.Errorf("invalid build profile %q: use lowercase letters, digits, '-' or '_'", name)
	}
	// debug and release are built in: a project profile with either
	// name (any case) would silently never apply, because the
	// built-in wins during resolution. Refuse it by name instead;
	// extending a built-in from another profile name is the way to
	// customize it. Sorted keys keep the error deterministic when
	// both are redefined.
	for _, defined := range p.SortedProfileNames() {
		if strings.EqualFold(defined, "debug") || strings.EqualFold(defined, "release") {
			return ResolvedBuildProfile{}, fmt.Errorf("build profile %q is built in and cannot be redefined: extend it from another profile name instead", defined)
		}
	}
	resolved := ResolvedBuildProfile{Name: name, Target: "apk"}
	seen := map[string]bool{}
	var apply func(string) error
	apply = func(current string) error {
		if seen[current] {
			return fmt.Errorf("build profile %q extends itself through a cycle", name)
		}
		seen[current] = true
		if current == "debug" || current == "release" {
			resolved.Debug = current == "debug"
			return nil
		}
		profile, ok := p.Profiles[current]
		if !ok {
			return fmt.Errorf("unknown build profile %q: define it under \"profiles\" in tamk.config or use debug, development, staging or production", current)
		}
		parent := strings.ToLower(strings.TrimSpace(profile.Extends))
		if parent == "" {
			parent = "release"
		}
		if err := apply(parent); err != nil {
			return err
		}
		if profile.APIURL != "" {
			resolved.APIURL = profile.APIURL
		}
		if profile.PackageSuffix != "" {
			resolved.PackageSuffix = profile.PackageSuffix
		}
		if profile.VersionNameSuffix != "" {
			resolved.VersionNameSuffix = profile.VersionNameSuffix
		}
		if profile.Keystore != "" {
			resolved.Keystore = profile.Keystore
		}
		if profile.Target != "" {
			resolved.Target = profile.Target
		}
		if profile.Guardian != nil {
			resolved.Guardian = *profile.Guardian
		}
		if profile.Debuggable != nil {
			resolved.Debug = *profile.Debuggable
		}
		return nil
	}
	if err := apply(name); err != nil {
		return ResolvedBuildProfile{}, err
	}
	if debugFlag && !resolved.Debug {
		return ResolvedBuildProfile{}, fmt.Errorf("--debug conflicts with profile %q, which is a release profile: drop one of them", name)
	}
	if err := resolved.Validate(); err != nil {
		return ResolvedBuildProfile{}, err
	}
	return resolved, nil
}

func (p ResolvedBuildProfile) Validate() error {
	if p.APIURL != "" {
		u, err := url.Parse(p.APIURL)
		if err != nil || u.Host == "" || (u.Scheme != "https" && u.Scheme != "http") || u.User != nil {
			return fmt.Errorf("profile %q has an invalid api_url: use an http(s) URL without credentials", p.Name)
		}
		if u.Scheme == "http" && !p.Debug {
			return fmt.Errorf("profile %q uses an http api_url in a release build: use https, or make the profile debuggable for local development", p.Name)
		}
	}
	if p.PackageSuffix != "" && !packageSuffixPattern.MatchString(p.PackageSuffix) {
		return fmt.Errorf("profile %q has an invalid package_suffix %q: use a suffix such as \".staging\"", p.Name, p.PackageSuffix)
	}
	if len(p.VersionNameSuffix) > 32 || strings.ContainsAny(p.VersionNameSuffix, " \t\r\n\"'<>") {
		return fmt.Errorf("profile %q has an invalid version_name_suffix", p.Name)
	}
	switch p.Target {
	case "", "apk", "aab", "apk,aab":
	default:
		return fmt.Errorf("profile %q has an invalid target %q: use apk, aab or apk,aab", p.Name, p.Target)
	}
	if p.Keystore != "" {
		// Reject absolute paths in either spelling on every OS: a
		// config cloned from Linux must not smuggle /etc/... past a
		// Windows build, nor C:\\... past a Linux one.
		slash := strings.ReplaceAll(p.Keystore, "\\", "/")
		clean := filepath.Clean(p.Keystore)
		if filepath.IsAbs(clean) || strings.HasPrefix(slash, "/") ||
			(len(slash) > 2 && slash[1] == ':' && slash[2] == '/') ||
			clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) ||
			strings.HasPrefix(slash, "../") {
			return fmt.Errorf("profile %q keystore must be a path inside the project, such as \"secret/staging.keystore\"", p.Name)
		}
	}
	return nil
}

// WebCapability names one native bridge capability. Capabilities are
// denied unless listed in tamk.config.
type WebCapability string

const (
	CapabilityShare         WebCapability = "share"
	CapabilityClipboard     WebCapability = "clipboard"
	CapabilityVibrate       WebCapability = "vibrate"
	CapabilityDeviceInfo    WebCapability = "device_info"
	CapabilitySecureStorage WebCapability = "secure_storage"
)

func KnownWebCapabilities() []WebCapability {
	return []WebCapability{CapabilityShare, CapabilityClipboard, CapabilityVibrate, CapabilityDeviceInfo, CapabilitySecureStorage}
}

func (p *Project) HasCapability(want WebCapability) bool {
	for _, capability := range p.Capabilities {
		if capability == want {
			return true
		}
	}
	return false
}

func ValidateCapabilities(capabilities []WebCapability) error {
	known := map[WebCapability]bool{}
	for _, capability := range KnownWebCapabilities() {
		known[capability] = true
	}
	seen := map[WebCapability]bool{}
	for _, capability := range capabilities {
		if !known[capability] {
			return fmt.Errorf("unknown WebApp capability %q: use share, clipboard, vibrate, device_info or secure_storage", capability)
		}
		if seen[capability] {
			return fmt.Errorf("duplicate WebApp capability %q in tamk.config", capability)
		}
		seen[capability] = true
	}
	return nil
}

// ValidateCapabilityScope refuses the sensitive capabilities on an
// external WebApp. The bridge checks the main-frame origin, but a
// JavaScript interface is reachable from iframes too, so clipboard
// reading and secure storage are internal-assets-only until the
// bridge can identify the calling frame.
func (p *Project) ValidateCapabilityScope() error {
	if p.Type != ProjectTypeWebApp || p.WebMode == WebContentInternal {
		return nil
	}
	for _, capability := range p.Capabilities {
		if capability == CapabilityClipboard || capability == CapabilitySecureStorage {
			return fmt.Errorf("capability %q is only available to internal WebApps; external WebApps may use share, vibrate and device_info", capability)
		}
	}
	return nil
}

// OTAConfig configures signed over-the-air updates for the local
// assets of an internal WebApp. It never carries native code.
type OTAConfig struct {
	UpdateURL      string `json:"update_url"`
	PublicKey      string `json:"public_key"`
	Channel        string `json:"channel,omitempty"`
	RuntimeVersion int    `json:"runtime_version,omitempty"`
}

func (c *OTAConfig) UnmarshalJSON(data []byte) error {
	type alias OTAConfig
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var value alias
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	*c = OTAConfig(value)
	return nil
}

func (c *OTAConfig) Validate() error {
	if c == nil {
		return nil
	}
	u, err := url.Parse(c.UpdateURL)
	if err != nil || u.Host == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return fmt.Errorf("invalid ota.update_url: use an http(s) URL without credentials")
	}
	key, err := base64.StdEncoding.DecodeString(c.PublicKey)
	if err != nil || len(key) < 50 || len(key) > 200 {
		return fmt.Errorf("invalid ota.public_key: use the base64 public key printed by 'tamk ota keygen'")
	}
	if c.Channel != "" && !profileNamePattern.MatchString(c.Channel) {
		return fmt.Errorf("invalid ota.channel %q", c.Channel)
	}
	if c.RuntimeVersion < 0 {
		return fmt.Errorf("invalid ota.runtime_version: use a positive integer")
	}
	return nil
}

// TemplateOrigin records a verified community template without
// pretending it is one of the built-in named templates.
type TemplateOrigin struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	Fingerprint string `json:"fingerprint"`
}

func (o *TemplateOrigin) UnmarshalJSON(data []byte) error {
	type alias TemplateOrigin
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var value alias
	if err := decoder.Decode(&value); err != nil {
		return err
	}
	*o = TemplateOrigin(value)
	return nil
}

func ValidateDependencies(dependencies []string) error {
	seen := map[string]bool{}
	for _, dependency := range dependencies {
		if !dependencyPattern.MatchString(dependency) || strings.Contains(dependency, "..") {
			return fmt.Errorf("invalid dependency %q: use group:artifact:version with a pinned version", dependency)
		}
		if seen[dependency] {
			return fmt.Errorf("duplicate dependency %q in tamk.config", dependency)
		}
		seen[dependency] = true
	}
	return nil
}

// SortedProfileNames returns profile names in stable order.
func (p *Project) SortedProfileNames() []string {
	names := make([]string, 0, len(p.Profiles))
	for name := range p.Profiles {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
