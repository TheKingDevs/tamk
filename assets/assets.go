// Package assets carries the static artwork that ships inside the
// tamk binary. The logo lives in logo.ascii next to this file and is
// embedded with go:embed, so a lone copied executable renders the
// same banner from any working directory; nothing is read from disk
// at runtime and there is no second copy to drift out of sync.
package assets

import (
	_ "embed"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"
)

//go:embed logo.ascii
var logoASCII string

//go:embed logo-installer.ascii
var installerLogoASCII string

// LogoVariant is one parsed size of the logo art. Lines are plain
// text with no escape codes; coloring is the renderer's job, driven
// by RobotWidth and CaptionRow as documented in logo.ascii.
type LogoVariant struct {
	Lines      []string
	RobotWidth int // columns [0,RobotWidth) are the robot
	CaptionRow int // first row where captions sit right of the robot
	Width      int // widest line, in terminal columns
}

// Logo returns the embedded full and compact logo variants.
func Logo() (full, compact LogoVariant, err error) {
	return ParseLogo(logoASCII)
}

// InstallerLogo returns the embedded full and compact installer
// logo variants (Android head with antennas + wordmark). The shell
// installers carry their own embedded copy of the same art because
// they run standalone; a test keeps the copies identical to this
// source.
func InstallerLogo() (full, compact LogoVariant, err error) {
	return ParseLogo(installerLogoASCII)
}

// ParseLogo parses the logo.ascii format: comment lines starting
// with '#', then "@full robot=N caption=N" and
// "@compact robot=N caption=N" sections of plain-text art.
func ParseLogo(text string) (full, compact LogoVariant, err error) {
	variants := map[string]*LogoVariant{"full": &full, "compact": &compact}
	var current *LogoVariant
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		switch {
		case strings.HasPrefix(line, "#"):
			continue
		case strings.HasPrefix(line, "@"):
			fields := strings.Fields(line)
			variant, ok := variants[strings.TrimPrefix(fields[0], "@")]
			if !ok {
				return full, compact, fmt.Errorf("logo: unknown variant %q", fields[0])
			}
			if len(variant.Lines) > 0 {
				return full, compact, fmt.Errorf("logo: duplicate variant %q", fields[0])
			}
			for _, field := range fields[1:] {
				key, value, found := strings.Cut(field, "=")
				if !found {
					return full, compact, fmt.Errorf("logo: malformed header field %q", field)
				}
				n, convErr := strconv.Atoi(value)
				if convErr != nil || n < 0 {
					return full, compact, fmt.Errorf("logo: bad %s value %q", key, value)
				}
				switch key {
				case "robot":
					variant.RobotWidth = n
				case "caption":
					variant.CaptionRow = n
				default:
					return full, compact, fmt.Errorf("logo: unknown header field %q", key)
				}
			}
			current = variant
		case current == nil:
			if strings.TrimSpace(line) != "" {
				return full, compact, fmt.Errorf("logo: art before first variant header: %q", line)
			}
		default:
			current.Lines = append(current.Lines, strings.TrimRight(line, " \t"))
		}
	}
	for name, variant := range variants {
		// Drop blank lines separating sections.
		for len(variant.Lines) > 0 && variant.Lines[len(variant.Lines)-1] == "" {
			variant.Lines = variant.Lines[:len(variant.Lines)-1]
		}
		for len(variant.Lines) > 0 && variant.Lines[0] == "" {
			variant.Lines = variant.Lines[1:]
		}
		if len(variant.Lines) == 0 || variant.RobotWidth == 0 {
			return full, compact, fmt.Errorf("logo: variant %q is empty or missing robot width", name)
		}
		for _, line := range variant.Lines {
			if w := utf8.RuneCountInString(line); w > variant.Width {
				variant.Width = w
			}
		}
		if variant.Width <= variant.RobotWidth {
			return full, compact, fmt.Errorf("logo: variant %q has no wordmark right of the robot", name)
		}
	}
	return full, compact, nil
}
