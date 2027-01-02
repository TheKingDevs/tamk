package entity

import (
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"
)

func boolPtr(v bool) *bool { return &v }

func TestProfileDefaultsResolve(t *testing.T) {
	project := &Project{Profiles: DefaultBuildProfiles()}

	development, err := project.ResolveBuildProfile("development", false)
	if err != nil {
		t.Fatalf("development: %v", err)
	}
	if !development.Debug || development.PackageSuffix != ".dev" || development.VersionNameSuffix != "-dev" {
		t.Errorf("development = %+v, want debuggable with .dev/-dev suffixes", development)
	}

	staging, err := project.ResolveBuildProfile("staging", false)
	if err != nil {
		t.Fatalf("staging: %v", err)
	}
	if staging.Debug || staging.PackageSuffix != ".staging" || staging.VersionNameSuffix != "-staging" {
		t.Errorf("staging = %+v, want release with .staging/-staging suffixes", staging)
	}

	production, err := project.ResolveBuildProfile("production", false)
	if err != nil {
		t.Fatalf("production: %v", err)
	}
	if production.Debug || production.PackageSuffix != "" || production.VersionNameSuffix != "" || production.Target != "apk" {
		t.Errorf("production = %+v, want plain release apk", production)
	}
}

func TestProfileBuiltinsAndEmptyName(t *testing.T) {
	project := &Project{}
	cases := []struct {
		name      string
		debugFlag bool
		wantName  string
		wantDebug bool
	}{
		{"", false, "release", false},
		{"", true, "debug", true},
		{"debug", false, "debug", true},
		{"release", false, "release", false},
		{"  DEBUG  ", true, "debug", true},
		{"Release", false, "release", false},
	}
	for _, tc := range cases {
		got, err := project.ResolveBuildProfile(tc.name, tc.debugFlag)
		if err != nil {
			t.Errorf("ResolveBuildProfile(%q, %v): %v", tc.name, tc.debugFlag, err)
			continue
		}
		if got.Name != tc.wantName || got.Debug != tc.wantDebug || got.Target != "apk" {
			t.Errorf("ResolveBuildProfile(%q, %v) = %+v, want name %q debug %v", tc.name, tc.debugFlag, got, tc.wantName, tc.wantDebug)
		}
	}
}

func TestProfileInheritanceOverrides(t *testing.T) {
	project := &Project{Profiles: map[string]BuildProfile{
		"base": {
			Extends:           "release",
			APIURL:            "https://api.example.com",
			PackageSuffix:     ".base",
			VersionNameSuffix: "-base",
			Keystore:          "secret/base.keystore",
			Target:            "aab",
			Guardian:          boolPtr(true),
		},
		"child": {
			Extends:       "base",
			APIURL:        "https://staging.example.com",
			PackageSuffix: ".child",
			Guardian:      boolPtr(false),
		},
	}}
	got, err := project.ResolveBuildProfile("child", false)
	if err != nil {
		t.Fatal(err)
	}
	if got.APIURL != "https://staging.example.com" || got.PackageSuffix != ".child" {
		t.Errorf("child overrides not applied: %+v", got)
	}
	if got.VersionNameSuffix != "-base" || got.Keystore != "secret/base.keystore" || got.Target != "aab" {
		t.Errorf("child did not inherit unset fields: %+v", got)
	}
	if got.Guardian {
		t.Errorf("child guardian = true, want explicit false to override the parent")
	}
	if got.Debug {
		t.Errorf("child debug = true, want release inheritance")
	}
}

func TestProfileDebuggableOverride(t *testing.T) {
	project := &Project{Profiles: map[string]BuildProfile{
		"local": {Extends: "release", Debuggable: boolPtr(true), APIURL: "http://localhost:8080"},
		"hard":  {Extends: "debug", Debuggable: boolPtr(false), APIURL: "http://localhost:8080"},
	}}
	local, err := project.ResolveBuildProfile("local", true)
	if err != nil {
		t.Fatalf("local with --debug: %v", err)
	}
	if !local.Debug {
		t.Errorf("local = %+v, want debuggable override to win over release parent", local)
	}
	if _, err := project.ResolveBuildProfile("hard", false); err == nil || !strings.Contains(err.Error(), "http api_url in a release build") {
		t.Errorf("hard error = %v, want http refused once debuggable is turned off", err)
	}
}

func TestProfileResolutionErrors(t *testing.T) {
	project := &Project{Profiles: map[string]BuildProfile{
		"loop-a": {Extends: "loop-b"},
		"loop-b": {Extends: "loop-a"},
		"self":   {Extends: "self"},
		"orphan": {Extends: "missing"},
	}}
	cases := []struct {
		name    string
		wantSub string
	}{
		{"loop-a", "cycle"},
		{"self", "cycle"},
		{"orphan", `unknown build profile "missing"`},
		{"nope", `unknown build profile "nope"`},
		{"1bad", "invalid build profile"},
		{"bad name", "invalid build profile"},
		{"bad.name", "invalid build profile"},
		{strings.Repeat("a", 33), "invalid build profile"},
	}
	for _, tc := range cases {
		if _, err := project.ResolveBuildProfile(tc.name, false); err == nil || !strings.Contains(err.Error(), tc.wantSub) {
			t.Errorf("ResolveBuildProfile(%q) error = %v, want substring %q", tc.name, err, tc.wantSub)
		}
	}
}

func TestProfileDebugFlagConflict(t *testing.T) {
	project := &Project{Profiles: DefaultBuildProfiles()}
	for _, name := range []string{"release", "staging", "production"} {
		if _, err := project.ResolveBuildProfile(name, true); err == nil || !strings.Contains(err.Error(), "--debug conflicts") {
			t.Errorf("%s with --debug error = %v, want conflict", name, err)
		}
	}
	if _, err := project.ResolveBuildProfile("development", true); err != nil {
		t.Errorf("development with --debug: %v", err)
	}
}

func TestProfileValidation(t *testing.T) {
	cases := []struct {
		name    string
		profile BuildProfile
		wantSub string // empty means valid
	}{
		{"https release", BuildProfile{Extends: "release", APIURL: "https://api.example.com"}, ""},
		{"http debug", BuildProfile{Extends: "debug", APIURL: "http://192.168.0.10:3000"}, ""},
		{"http release", BuildProfile{Extends: "release", APIURL: "http://api.example.com"}, "http api_url in a release build"},
		{"api credentials", BuildProfile{Extends: "release", APIURL: "https://user:pass@api.example.com"}, "invalid api_url"},
		{"api scheme", BuildProfile{Extends: "release", APIURL: "ftp://api.example.com"}, "invalid api_url"},
		{"api no host", BuildProfile{Extends: "release", APIURL: "https:///path"}, "invalid api_url"},
		{"suffix ok", BuildProfile{Extends: "release", PackageSuffix: ".staging.beta"}, ""},
		{"suffix no dot", BuildProfile{Extends: "release", PackageSuffix: "staging"}, "invalid package_suffix"},
		{"suffix uppercase", BuildProfile{Extends: "release", PackageSuffix: ".Staging"}, "invalid package_suffix"},
		{"suffix trailing dot", BuildProfile{Extends: "release", PackageSuffix: ".staging."}, "invalid package_suffix"},
		{"version suffix ok", BuildProfile{Extends: "release", VersionNameSuffix: "-rc.1"}, ""},
		{"version suffix space", BuildProfile{Extends: "release", VersionNameSuffix: "-rc 1"}, "invalid version_name_suffix"},
		{"version suffix long", BuildProfile{Extends: "release", VersionNameSuffix: strings.Repeat("x", 33)}, "invalid version_name_suffix"},
		{"target both", BuildProfile{Extends: "release", Target: "apk,aab"}, ""},
		{"target bad", BuildProfile{Extends: "release", Target: "ipa"}, "invalid target"},
		{"keystore inside", BuildProfile{Extends: "release", Keystore: "secret/staging.keystore"}, ""},
		{"keystore absolute", BuildProfile{Extends: "release", Keystore: "/tmp/staging.keystore"}, "inside the project"},
		{"keystore parent", BuildProfile{Extends: "release", Keystore: "../staging.keystore"}, "inside the project"},
		{"keystore nested escape", BuildProfile{Extends: "release", Keystore: "secret/../../staging.keystore"}, "inside the project"},
	}
	for _, tc := range cases {
		project := &Project{Profiles: map[string]BuildProfile{"candidate": tc.profile}}
		_, err := project.ResolveBuildProfile("candidate", false)
		if tc.wantSub == "" && err != nil {
			t.Errorf("%s: unexpected error %v", tc.name, err)
		}
		if tc.wantSub != "" && (err == nil || !strings.Contains(err.Error(), tc.wantSub)) {
			t.Errorf("%s: error = %v, want substring %q", tc.name, err, tc.wantSub)
		}
	}
}

func TestProfileUnknownJSONFieldRefused(t *testing.T) {
	var profile BuildProfile
	if err := json.Unmarshal([]byte(`{"extends":"release","password":"hunter2"}`), &profile); err == nil {
		t.Errorf("profile with a password field decoded without error: %+v", profile)
	}
	var ota OTAConfig
	if err := json.Unmarshal([]byte(`{"update_url":"https://example.com","public_key":"x","private_key":"y"}`), &ota); err == nil {
		t.Errorf("ota config with a private_key field decoded without error: %+v", ota)
	}
	var origin TemplateOrigin
	if err := json.Unmarshal([]byte(`{"name":"a/b","version":"1","fingerprint":"f","extra":true}`), &origin); err == nil {
		t.Errorf("template origin with an unknown field decoded without error: %+v", origin)
	}
}

func TestCapabilityValidation(t *testing.T) {
	known := KnownWebCapabilities()
	want := []WebCapability{CapabilityShare, CapabilityClipboard, CapabilityVibrate, CapabilityDeviceInfo, CapabilitySecureStorage}
	if len(known) != len(want) {
		t.Fatalf("KnownWebCapabilities = %v, want %v", known, want)
	}
	for i := range want {
		if known[i] != want[i] {
			t.Errorf("KnownWebCapabilities[%d] = %q, want %q", i, known[i], want[i])
		}
	}
	if err := ValidateCapabilities(nil); err != nil {
		t.Errorf("no capabilities: %v", err)
	}
	if err := ValidateCapabilities(want); err != nil {
		t.Errorf("all known capabilities: %v", err)
	}
	if err := ValidateCapabilities([]WebCapability{"camera"}); err == nil || !strings.Contains(err.Error(), "unknown WebApp capability") {
		t.Errorf("unknown capability error = %v", err)
	}
	if err := ValidateCapabilities([]WebCapability{CapabilityShare, CapabilityShare}); err == nil || !strings.Contains(err.Error(), "duplicate WebApp capability") {
		t.Errorf("duplicate capability error = %v", err)
	}

	project := &Project{Capabilities: []WebCapability{CapabilityShare, CapabilitySecureStorage}}
	if !project.HasCapability(CapabilityShare) || !project.HasCapability(CapabilitySecureStorage) {
		t.Errorf("HasCapability missed a listed capability")
	}
	if project.HasCapability(CapabilityVibrate) {
		t.Errorf("HasCapability reported an unlisted capability as granted")
	}
}

func TestOTAConfigValidation(t *testing.T) {
	var nilConfig *OTAConfig
	if err := nilConfig.Validate(); err != nil {
		t.Errorf("nil OTA config: %v", err)
	}
	key := base64.StdEncoding.EncodeToString(make([]byte, 91))
	valid := &OTAConfig{UpdateURL: "https://updates.example.com/manifest.json", PublicKey: key, Channel: "staging", RuntimeVersion: 2}
	if err := valid.Validate(); err != nil {
		t.Errorf("valid OTA config: %v", err)
	}
	cases := []struct {
		name    string
		config  OTAConfig
		wantSub string
	}{
		{"bad scheme", OTAConfig{UpdateURL: "ftp://example.com", PublicKey: key}, "invalid ota.update_url"},
		{"credentials", OTAConfig{UpdateURL: "https://user:pass@example.com", PublicKey: key}, "invalid ota.update_url"},
		{"no host", OTAConfig{UpdateURL: "https:///manifest.json", PublicKey: key}, "invalid ota.update_url"},
		{"key not base64", OTAConfig{UpdateURL: "https://example.com", PublicKey: "!!!"}, "invalid ota.public_key"},
		{"key too short", OTAConfig{UpdateURL: "https://example.com", PublicKey: base64.StdEncoding.EncodeToString(make([]byte, 10))}, "invalid ota.public_key"},
		{"bad channel", OTAConfig{UpdateURL: "https://example.com", PublicKey: key, Channel: "Bad Channel"}, "invalid ota.channel"},
		{"negative runtime", OTAConfig{UpdateURL: "https://example.com", PublicKey: key, RuntimeVersion: -1}, "invalid ota.runtime_version"},
	}
	for _, tc := range cases {
		config := tc.config
		if err := config.Validate(); err == nil || !strings.Contains(err.Error(), tc.wantSub) {
			t.Errorf("%s: error = %v, want substring %q", tc.name, err, tc.wantSub)
		}
	}
}

func TestValidateDependencies(t *testing.T) {
	valid := []string{
		"androidx.core:core-ktx:1.13.1",
		"com.google.code.gson:gson:2.11.0",
		"org.jetbrains.kotlin:kotlin-stdlib:2.0.21",
	}
	if err := ValidateDependencies(valid); err != nil {
		t.Errorf("valid dependencies: %v", err)
	}
	if err := ValidateDependencies(nil); err != nil {
		t.Errorf("no dependencies: %v", err)
	}
	invalid := []string{
		"gson",
		"com.google.code.gson:gson",
		"com.google.code.gson:gson:2.11.0:extra",
		"com.google.code.gson:gson:+",
		"com.google.code.gson:gson:[2.0,3.0)",
		"com..google:gson:2.11.0",
		":gson:2.11.0",
		"com.google.code.gson::2.11.0",
		"com.google.code.gson:gson:",
		"com.google.code.gson:gson:2.11.0 ",
	}
	for _, dependency := range invalid {
		if err := ValidateDependencies([]string{dependency}); err == nil {
			t.Errorf("dependency %q accepted, want refusal", dependency)
		}
	}
	duplicate := []string{"a.b:c:1.0", "a.b:c:1.0"}
	if err := ValidateDependencies(duplicate); err == nil || !strings.Contains(err.Error(), "duplicate dependency") {
		t.Errorf("duplicate dependency error = %v", err)
	}
}

func TestProfileSortedNames(t *testing.T) {
	project := &Project{Profiles: map[string]BuildProfile{
		"staging": {}, "development": {}, "production": {},
	}}
	got := project.SortedProfileNames()
	want := []string{"development", "production", "staging"}
	if len(got) != len(want) {
		t.Fatalf("SortedProfileNames = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("SortedProfileNames[%d] = %q, want %q", i, got[i], want[i])
		}
	}
	if names := (&Project{}).SortedProfileNames(); len(names) != 0 {
		t.Errorf("empty project profile names = %v", names)
	}
}

// debug and release are built in: redefining either in the project
// profiles (any case) is refused by name instead of silently never
// applying, while extending a built-in from another name keeps
// working.
func TestProfileBuiltinRedefinitionRefused(t *testing.T) {
	for _, defined := range []string{"debug", "release", "Debug", "RELEASE"} {
		project := &Project{Profiles: map[string]BuildProfile{
			defined: {PackageSuffix: ".custom"},
		}}
		_, err := project.ResolveBuildProfile("staging", false)
		if err == nil {
			t.Errorf("profiles.%s redefinition resolved without error", defined)
			continue
		}
		if !strings.Contains(err.Error(), `"`+defined+`"`) ||
			!strings.Contains(err.Error(), "built in and cannot be redefined") {
			t.Errorf("profiles.%s error = %v, want it named as built in and cannot be redefined", defined, err)
		}
	}
	extending := &Project{Profiles: map[string]BuildProfile{
		"development": {Extends: "debug", PackageSuffix: ".dev"},
		"staging":     {Extends: "release", PackageSuffix: ".staging"},
	}}
	if got, err := extending.ResolveBuildProfile("development", false); err != nil || !got.Debug {
		t.Errorf("extending debug = %+v, %v; want debuggable", got, err)
	}
	if got, err := extending.ResolveBuildProfile("staging", false); err != nil || got.Debug {
		t.Errorf("extending release = %+v, %v; want release", got, err)
	}
}
