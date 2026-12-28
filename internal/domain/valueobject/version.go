package valueobject

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// Semantic version with an optional prerelease and optional
// build metadata. The prerelease may itself contain hyphens,
// and a git-describe tail ("-55-g7f7cdd3", optionally
// "-dirty") is build metadata: it says how far past the tag
// the build is, not a different version, so it never changes
// ordering. Builds stamped that way must still parse, or
// `tamk update` breaks on exactly the binaries it ships.
var semverPattern = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)

// describeTail matches the git-describe suffix a build stamp
// may carry ("-55-g7f7cdd3", optionally "-dirty"). It is
// stripped before parsing: left in, the prerelease group
// would swallow it and a build past the tag would order
// before the tag itself.
var describeTail = regexp.MustCompile(`-\d+-g[0-9a-f]+(-dirty)?$`)

type Version struct {
	Major      int
	Minor      int
	Patch      int
	Prerelease string
	Original   string
}

func ParseVersion(v string) (Version, error) {
	matches := semverPattern.FindStringSubmatch(describeTail.ReplaceAllString(v, ""))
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
		return false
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
