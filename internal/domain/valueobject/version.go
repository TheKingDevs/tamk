package valueobject

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Semantic version with an optional prerelease and optional
// build metadata. The prerelease may itself contain hyphens,
// and a git-describe tail ("-177-g06f745c", optionally
// "-dirty") marks a development build past its tag: the
// channel comes from the base version (a stable base stays on
// the stable channel, a beta base on the beta channel) and
// the commit count orders it after the tag itself, before
// any later release. Builds stamped that way must parse, or
// `tamk update` breaks on exactly the binaries it ships.
var semverPattern = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// describeTail matches the git-describe suffix a build stamp
// may carry ("-177-g06f745c", optionally "-dirty"), capturing
// the commit count past the tag. It is stripped before
// parsing: left in, the prerelease group would swallow it
// and a stable development build would look like a
// prerelease on the wrong channel, ordering before its tag.
// The same count written as build metadata
// ("1.0.0+177.g06f745c") is accepted too, and a bare
// "-dirty" on an exact tag is a development build of that
// tag, never a prerelease named "dirty".
var describeTail = regexp.MustCompile(`-(\d+)-g[0-9a-f]+(-dirty)?$`)
var describeMetadata = regexp.MustCompile(`\+(\d+)\.g[0-9a-f]+(\.dirty)?$`)
var dirtyTail = regexp.MustCompile(`-dirty$`)

// malformedDescribe catches a describe-shaped tail with no
// commit hash ("1.0.0-177-g", "1.0.0--g06f745c"): valid
// prerelease characters, but no build stamps that, and
// accepting it would put a stable build on the prerelease
// channel by accident.
var malformedDescribe = regexp.MustCompile(`(-\d+-g($|[^0-9a-f])|--g[0-9a-f]+$)`)

type Version struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
	// Describe is the git-describe commit count past the tag
	// (177 in "1.0.0-177-g06f745c"); zero for a release build.
	Describe int
	Original string
}

func ParseVersion(v string) (Version, error) {
	if malformedDescribe.MatchString(v) {
		return Version{}, fmt.Errorf("invalid version %s: %w", v, ErrInvalidVersion)
	}
	describe := 0
	base := v
	if tail := describeTail.FindStringSubmatch(base); tail != nil {
		describe, _ = strconv.Atoi(tail[1])
		base = describeTail.ReplaceAllString(base, "")
	} else if tail := describeMetadata.FindStringSubmatch(base); tail != nil {
		describe, _ = strconv.Atoi(tail[1])
		base = describeMetadata.ReplaceAllString(base, "")
	}
	base = dirtyTail.ReplaceAllString(base, "")
	matches := semverPattern.FindStringSubmatch(base)
	if matches == nil {
		return Version{}, fmt.Errorf("invalid version %s: %w", v, ErrInvalidVersion)
	}

	major, err := strconv.Atoi(matches[1])
	if err != nil {
		return Version{}, fmt.Errorf("invalid version %s: %w", v, ErrInvalidVersion)
	}
	minor, err := strconv.Atoi(matches[2])
	if err != nil {
		return Version{}, fmt.Errorf("invalid version %s: %w", v, ErrInvalidVersion)
	}
	patch, err := strconv.Atoi(matches[3])
	if err != nil {
		return Version{}, fmt.Errorf("invalid version %s: %w", v, ErrInvalidVersion)
	}

	prerelease := matches[4]

	return Version{
		Major:      major,
		Minor:      minor,
		Patch:      patch,
		Prerelease: prerelease,
		Describe:   describe,
		Original:   v,
	}, nil
}

func (v Version) String() string {
	if v.Prerelease != "" {
		return fmt.Sprintf("%d.%d.%d-%s", v.Major, v.Minor, v.Patch, v.Prerelease)
	}
	return fmt.Sprintf("%d.%d.%d", v.Major, v.Minor, v.Patch)
}

// GreaterThan is full semantic-version ordering, prerelease
// included: a release is greater than its own prereleases
// (2.0.0 > 2.0.0-beta.3), and prereleases compare identifier
// by identifier (2.0.0-beta.3 > 2.0.0-beta.2 > 2.0.0-alpha).
// Build metadata and git-describe tails never affect the
// result, so a stamped build compares equal to its tag.
func (v Version) GreaterThan(other Version) bool {
	if v.Major != other.Major {
		return v.Major > other.Major
	}
	if v.Minor != other.Minor {
		return v.Minor > other.Minor
	}
	if v.Patch != other.Patch {
		return v.Patch > other.Patch
	}
	if v.Prerelease == other.Prerelease {
		return v.Describe > other.Describe
	}
	if v.Prerelease == "" {
		return true
	}
	if other.Prerelease == "" {
		return false
	}
	mine := strings.Split(v.Prerelease, ".")
	theirs := strings.Split(other.Prerelease, ".")
	for i := 0; i < len(mine) && i < len(theirs); i++ {
		if mine[i] == theirs[i] {
			continue
		}
		myNumber, myErr := strconv.Atoi(mine[i])
		theirNumber, theirErr := strconv.Atoi(theirs[i])
		if myErr == nil && theirErr == nil {
			return myNumber > theirNumber
		}
		// Numeric identifiers sort before alphanumeric ones.
		if myErr == nil {
			return false
		}
		if theirErr == nil {
			return true
		}
		return mine[i] > theirs[i]
	}
	// Every shared identifier matched: the longer prerelease is
	// the later one (beta.3 after beta).
	return len(mine) > len(theirs)
}
