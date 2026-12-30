package valueobject

import (
	"testing"
)

func TestParseVersion_Valid(t *testing.T) {
	tests := []struct {
		input   string
		major   int
		minor   int
		patch   int
		wantErr bool
	}{
		{"1.0.0", 1, 0, 0, false},
		{"2026.3.0", 2026, 3, 0, false},
		{"0.0.1", 0, 0, 1, false},
		{"2.1.3-beta", 2, 1, 3, false},
		{"1.0.0-alpha.1", 1, 0, 0, false},
	}

	for _, tt := range tests {
		t.Run(tt.input, func(t *testing.T) {
			v, err := ParseVersion(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseVersion() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if err == nil {
				if v.Major != tt.major || v.Minor != tt.minor || v.Patch != tt.patch {
					t.Errorf("ParseVersion() = %d.%d.%d, want %d.%d.%d",
						v.Major, v.Minor, v.Patch, tt.major, tt.minor, tt.patch)
				}
			}
		})
	}
}

func TestParseVersion_Invalid(t *testing.T) {
	invalid := []string{
		"", "1", "1.0", "abc", "1.0.0.0", "v1.0.0", "01.0.0",
		"1.0.0-177-g", "1.0.0--g06f745c", "dev", "1.0.0-",
	}

	for _, v := range invalid {
		t.Run(v, func(t *testing.T) {
			_, err := ParseVersion(v)
			if err == nil {
				t.Errorf("expected error for input %q", v)
			}
		})
	}
}

func TestVersion_String(t *testing.T) {
	v, _ := ParseVersion("1.2.3")
	if v.String() != "1.2.3" {
		t.Errorf("String() = %s, want 1.2.3", v.String())
	}

	v, _ = ParseVersion("1.2.3-rc1")
	if v.String() != "1.2.3-rc1" {
		t.Errorf("String() = %s, want 1.2.3-rc1", v.String())
	}
}

func TestVersion_GreaterThan(t *testing.T) {
	tests := []struct {
		a, b string
		want bool
	}{
		{"2.0.0", "1.0.0", true},
		{"1.1.0", "1.0.0", true},
		{"1.0.1", "1.0.0", true},
		{"1.0.0", "1.0.0", false},
		{"1.0.0", "2.0.0", false},
		{"2.0.0", "2.0.0-beta.3", true},
		{"2.0.0-beta.3", "2.0.0-beta.2", true},
		{"2.0.0-beta.2", "2.0.0-beta.3", false},
		{"2.0.0-beta", "2.0.0-alpha", true},
		{"2.0.0-beta.10", "2.0.0-beta.2", true},
		{"2.0.0-rc.1", "2.0.0-beta.9", true},
		{"2.0.0-beta.3", "2.0.0-beta.3", false},
	}

	for _, tt := range tests {
		t.Run(tt.a+">"+tt.b, func(t *testing.T) {
			a, _ := ParseVersion(tt.a)
			b, _ := ParseVersion(tt.b)
			if got := a.GreaterThan(b); got != tt.want {
				t.Errorf("GreaterThan() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseVersion_Stamps(t *testing.T) {
	for input, want := range map[string]string{
		"2.0.0-beta.3":            "2.0.0-beta.3",
		"2.0.0-beta-5-gabc1234":   "2.0.0-beta",
		"1.0.0-55-g7f7cdd3":       "1.0.0",
		"1.0.0-55-g7f7cdd3-dirty": "1.0.0",
		"2.0.0-beta+build.7":      "2.0.0-beta",
		"2.0.0-beta-2":            "2.0.0-beta-2",
		// git-describe development builds: the channel comes
		// from the base, stable or beta.
		"1.0.0-177-g06f745c":      "1.0.0",
		"2.0.0-beta.5-3-gabcdef0": "2.0.0-beta.5",
		"1.0.0+177.g06f745c":      "1.0.0",
		"1.0.0-dirty":             "1.0.0",
		"2.0.0-beta.5-dirty":      "2.0.0-beta.5",
	} {
		v, err := ParseVersion(input)
		if err != nil || v.String() != want {
			t.Errorf("ParseVersion(%q) = %s, %v; want %s", input, v, err, want)
		}
	}
}

// A git-describe build orders after its own tag and before
// any later release, on both channels, so the updater never
// offers it its own tag or a downgrade.
func TestVersion_GreaterThanDescribe(t *testing.T) {
	for _, tt := range []struct {
		a, b string
		want bool
	}{
		{"1.0.0-177-g06f745c", "1.0.0", true},
		{"1.0.0", "1.0.0-177-g06f745c", false},
		{"1.0.0-177-g06f745c", "1.0.0-55-g7f7cdd3", true},
		{"1.0.1", "1.0.0-177-g06f745c", true},
		{"1.0.0-177-g06f745c", "1.0.1", false},
		{"2.0.0-beta.5-3-gabcdef0", "2.0.0-beta.5", true},
		{"2.0.0-beta.6", "2.0.0-beta.5-3-gabcdef0", true},
		{"2.0.0", "2.0.0-beta.5-3-gabcdef0", true},
		{"2.0.0-beta.5-3-gabcdef0", "2.0.0", false},
		{"1.0.0+177.g06f745c", "1.0.0", true},
		{"1.0.0-177-g06f745c-dirty", "1.0.0", true},
	} {
		a, err := ParseVersion(tt.a)
		if err != nil {
			t.Fatalf("ParseVersion(%q): %v", tt.a, err)
		}
		b, err := ParseVersion(tt.b)
		if err != nil {
			t.Fatalf("ParseVersion(%q): %v", tt.b, err)
		}
		if got := a.GreaterThan(b); got != tt.want {
			t.Errorf("%s > %s = %v, want %v", tt.a, tt.b, got, tt.want)
		}
	}
	// The channel is the base version's: a stable describe
	// build is not a prerelease, a beta one still is.
	stable, _ := ParseVersion("1.0.0-177-g06f745c")
	if stable.Prerelease != "" || stable.Describe != 177 {
		t.Errorf("stable describe = %+v, want prerelease empty, describe 177", stable)
	}
	beta, _ := ParseVersion("2.0.0-beta.5-3-gabcdef0")
	if beta.Prerelease != "beta.5" || beta.Describe != 3 {
		t.Errorf("beta describe = %+v, want prerelease beta.5, describe 3", beta)
	}
}
