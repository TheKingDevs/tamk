// Package valueobject holds validated domain value objects.
package valueobject

import (
	"fmt"
	"regexp"
	"strings"
)

var namePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{1,49}$`)

var reservedNames = map[string]bool{
	"android": true, "com": true, "org": true, "java": true,
	"kotlin": true, "assets": true, "res": true, "src": true,
	"build": true, "test": true, "main": true, "secret": true, "tamk": true,
}

type ProjectName struct {
	Original string
	Clean    string
}

func NewProjectName(name string) (ProjectName, error) {
	if len(name) < 2 {
		return ProjectName{}, fmt.Errorf("project name too short: %w", ErrInvalidProjectName)
	}
	if len(name) > 50 {
		return ProjectName{}, fmt.Errorf("name must be at most 50 characters")
	}

	// Strict allowlist: the name becomes a directory name and is embedded
	// in generated source, so path separators, dots, spaces and quotes
	// are rejected instead of silently stripped.
	if !namePattern.MatchString(name) {
		return ProjectName{}, fmt.Errorf("invalid project name %q: use 2-50 letters, digits, '-' or '_', starting with a letter or digit: %w", name, ErrInvalidProjectName)
	}
	clean := name

	if reservedNames[strings.ToLower(clean)] {
		return ProjectName{}, fmt.Errorf("name '%s' is reserved: %w", clean, ErrReservedName)
	}

	return ProjectName{
		Original: name,
		Clean:    clean,
	}, nil
}

func (n ProjectName) String() string {
	return n.Clean
}
