package repository

import (
	"testing"

	"github.com/TheKingDevs/tamk/internal/domain/valueobject"
)

// The update channel matrix: a stable build is never pushed
// onto a prerelease, a prerelease build updates to the next
// prerelease or the stable after it, drafts never count, and
// neither the same version nor a downgrade is ever offered.
func TestSelectBestReleaseChannelMatrix(t *testing.T) {
	releases := []githubRelease{
		{TagName: "v2.0.0-beta.3", Prerelease: true},
		{TagName: "v2.0.0-beta.2", Prerelease: true},
		{TagName: "v1.9.0"},
		{TagName: "v2.1.0-beta.1", Prerelease: true, Draft: true},
	}
	for _, tc := range []struct {
		current string
		want    string
	}{
		{"1.8.0", "v1.9.0"},               // stable -> stable, prereleases ignored
		{"1.9.0", ""},                     // stable -> prerelease never offered
		{"2.0.0-beta.2", "v2.0.0-beta.3"}, // beta -> next beta
		{"2.0.0-beta.3", ""},              // same version
		{"2.0.1-beta.1", ""},              // downgrade never offered
	} {
		current, err := valueobject.ParseVersion(tc.current)
		if err != nil {
			t.Fatal(err)
		}
		best := selectBestRelease(releases, current)
		got := ""
		if best != nil {
			got = best.TagName
		}
		if got != tc.want {
			t.Errorf("current %s: best = %q, want %q", tc.current, got, tc.want)
		}
	}

	// Beta -> the stable release after it wins over more betas.
	withStable := append([]githubRelease{{TagName: "v2.0.0"}}, releases...)
	current, _ := valueobject.ParseVersion("2.0.0-beta.3")
	if best := selectBestRelease(withStable, current); best == nil || best.TagName != "v2.0.0" {
		t.Errorf("beta -> stable: best = %+v, want v2.0.0", best)
	}
	// A draft is never installable, even as the only newer tag.
	current, _ = valueobject.ParseVersion("2.0.0-beta.3")
	if best := selectBestRelease([]githubRelease{{TagName: "v2.1.0-beta.1", Prerelease: true, Draft: true}}, current); best != nil {
		t.Errorf("draft offered: %+v", best)
	}
}
