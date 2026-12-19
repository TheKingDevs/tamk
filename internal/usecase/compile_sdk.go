package usecase

import (
	"context"
	"crypto/sha1" // #nosec G505 -- the SDK repository index publishes SHA-1 checksums; verified for integrity, not security
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"os"
	"strings"

	"github.com/TheKingDevs/tamk/pkg/download"
)

// compileSDK is an android.jar level with its minor component.
// Since API 37 the platform is versioned major.minor and libraries
// declare both in AAR metadata (minCompileSdk + minCompileMinorSdk):
// the Compose BOM 2026.12.00 libraries require 37.1, and compiling
// them against the 37.0 jar silently misses the APIs they were built
// against. The minor is part of the level everywhere: requirement,
// platform download, cache directory and build-cache fingerprint.
type compileSDK struct {
	Major int
	Minor int
}

func (s compileSDK) String() string {
	if s.Minor == 0 && s.Major < 37 {
		return fmt.Sprintf("%d", s.Major)
	}
	return fmt.Sprintf("%d.%d", s.Major, s.Minor)
}

// after reports whether s is a higher level than other.
func (s compileSDK) after(other compileSDK) bool {
	if s.Major != other.Major {
		return s.Major > other.Major
	}
	return s.Minor > other.Minor
}

func maxCompileSDK(a, b compileSDK) compileSDK {
	if b.after(a) {
		return b
	}
	return a
}

// sdkRepositoryIndexURL is the official SDK repository index that
// lists the major.minor platforms (repository2-1.xml stops at
// 37.0). The archive file name for a 37+ platform is resolved from
// this index, never guessed: revision suffixes change (_r01, _r02)
// and a wrong guess is a 404 mid-build.
const sdkRepositoryIndexURL = "https://dl.google.com/android/repository/repository2-3.xml"

// platformArchive is one downloadable platform zip from the index.
type platformArchive struct {
	ZipName string
	SHA1    string
	Size    int64
}

// staticPlatformArchive maps pre-37 compile levels to their official
// platform archive. Levels without a standalone archive compile
// against the next published platform (compiling against a newer
// android.jar than minCompileSdk is always safe; the reverse is
// not). 37+ levels resolve through the repository index instead.
func staticPlatformArchive(sdk compileSDK) (zipName string, effective compileSDK, ok bool) {
	switch {
	case sdk.Major <= 30:
		return "", compileSDK{Major: 30}, false
	case sdk.Major == 31:
		return "platform-31_r01.zip", compileSDK{Major: 31}, true
	case sdk.Major == 32:
		return "platform-32_r01.zip", compileSDK{Major: 32}, true
	case sdk.Major <= 35:
		return "platform-35_r02.zip", compileSDK{Major: 35}, true
	case sdk.Major == 36 && sdk.Minor == 0:
		return "platform-36_r02.zip", compileSDK{Major: 36}, true
	default:
		return "", sdk, false
	}
}

// needsIndexResolution reports whether the platform archive for sdk
// must be resolved from the repository index (any minor level, and
// every 37+ level, whose archive names carry the minor).
func needsIndexResolution(sdk compileSDK) bool {
	return sdk.Minor > 0 || sdk.Major >= 37
}

// sdkIndexPackage mirrors the subset of repository2-3.xml the
// platform resolution reads.
type sdkIndex struct {
	Packages []struct {
		Path    string `xml:"path,attr"`
		Channel struct {
			Ref string `xml:"ref,attr"`
		} `xml:"channelRef"`
		Archives []struct {
			Complete struct {
				Size     int64  `xml:"size"`
				Checksum string `xml:"checksum"`
				URL      string `xml:"url"`
			} `xml:"complete"`
		} `xml:"archives>archive"`
	} `xml:"remotePackage"`
}

// parsePlatformIndex finds the stable (channel-0) platform archive
// for exactly sdk in the repository index. Beta/preview packages
// share the major.minor in their path suffixes (android-37.2-beta1)
// and are never selected for a stable requirement.
func parsePlatformIndex(data []byte, sdk compileSDK) (platformArchive, error) {
	var index sdkIndex
	if err := xml.Unmarshal(data, &index); err != nil {
		return platformArchive{}, fmt.Errorf("parse SDK repository index: %w", err)
	}
	wantPath := fmt.Sprintf("platforms;android-%d.%d", sdk.Major, sdk.Minor)
	for _, pkg := range index.Packages {
		if pkg.Path != wantPath || pkg.Channel.Ref != "channel-0" {
			continue
		}
		for _, archive := range pkg.Archives {
			complete := archive.Complete
			if complete.URL == "" || strings.Contains(complete.URL, "/") {
				continue
			}
			return platformArchive{
				ZipName: complete.URL,
				SHA1:    strings.ToLower(strings.TrimSpace(complete.Checksum)),
				Size:    complete.Size,
			}, nil
		}
	}
	return platformArchive{}, fmt.Errorf("Android platform %s not found in the SDK repository index (stable channel)", sdk)
}

// resolvePlatformArchive fetches the official index and resolves the
// archive for sdk from it.
func resolvePlatformArchive(ctx context.Context, sdk compileSDK) (platformArchive, error) {
	data, err := download.Fetch(ctx, sdkRepositoryIndexURL, 16<<20)
	if err != nil {
		return platformArchive{}, fmt.Errorf("fetch SDK repository index to resolve platform %s: %w", sdk, err)
	}
	return parsePlatformIndex(data, sdk)
}

// verifyPlatformArchiveSHA1 checks a downloaded platform zip against
// the checksum the index published for it.
func verifyPlatformArchiveSHA1(path, want string) error {
	if want == "" {
		return nil
	}
	data, err := os.ReadFile(path) // #nosec G304 -- platform zip just downloaded into the tamk cache
	if err != nil {
		return err
	}
	sum := sha1.Sum(data) // #nosec G401 -- index checksum algorithm, integrity only
	if hex.EncodeToString(sum[:]) != want {
		return fmt.Errorf("downloaded platform archive failed SHA-1 verification against the SDK repository index")
	}
	return nil
}
