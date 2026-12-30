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

// git-describe development builds keep their base channel:
// the stable one is never offered the beta, the beta one is
// offered the next beta, and neither is offered its own tag.
func TestSelectBestReleaseDescribeBuilds(t *testing.T) {
	releases := []githubRelease{
		{TagName: "v2.0.0-beta.5", Prerelease: true},
		{TagName: "v1.0.0"},
	}
	for _, tc := range []struct{ current, want string }{
		{"1.0.0-177-g06f745c", ""},      // stable dev: beta never offered, own tag is older
		{"2.0.0-beta.5-3-gabcdef0", ""}, // beta dev past beta.5: nothing newer yet
		{"2.0.0-beta.4-9-gabcdef0", "v2.0.0-beta.5"},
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
	// The stable-channel no-target answer names the newest
	// prerelease, drafts excluded, only when it is newer.
	current, _ := valueobject.ParseVersion("1.0.0-177-g06f745c")
	if pre := newestPrerelease(releases, current); pre == nil || pre.TagName != "v2.0.0-beta.5" {
		t.Errorf("newestPrerelease = %+v, want v2.0.0-beta.5", pre)
	}
	withDraft := append([]githubRelease{{TagName: "v2.1.0-beta.1", Prerelease: true, Draft: true}}, releases...)
	if pre := newestPrerelease(withDraft, current); pre == nil || pre.TagName != "v2.0.0-beta.5" {
		t.Errorf("newestPrerelease with draft = %+v, want v2.0.0-beta.5", pre)
	}
	ahead, _ := valueobject.ParseVersion("3.0.0")
	if pre := newestPrerelease(releases, ahead); pre != nil {
		t.Errorf("newestPrerelease ahead = %+v, want nil", pre)
	}
}
