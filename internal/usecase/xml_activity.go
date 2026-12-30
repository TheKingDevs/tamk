package usecase

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// XML template crash fix for existing projects.
//
// The XML MainActivity template generated before this fix read
// window.insetsController in onCreate before setContentView.
// Window.getInsetsController() dereferences the decor view, which
// does not exist until setContentView (or decorView itself) installs
// it, so the getter throws a NullPointerException inside PhoneWindow
// on API 30+ and the app crash-loops on launch ("keeps stopping").
// The Kotlin safe-call (window.insetsController?....) does not help:
// the getter itself throws. API 28 and below never took that branch
// (the legacy systemUiVisibility path touches decorView), which is
// why the template looked fine on old emulators and crashed on
// Android 15/16 devices. Compose (enableEdgeToEdge touches
// decorView) was never affected.
//
// New projects get the fixed template. Existing projects carry the
// buggy MainActivity.kt as project source, so the build stages a
// fixed copy in the scratch directory — project files are never
// edited, the same rule the WebApp runtime staging follows.

// fixInsetsControllerOrder inserts a decorView touch before the
// first window.insetsController read that happens before any
// setContentView/decorView access, installing the decor view so the
// getter cannot dereference null. It reports whether it changed the
// source; already-safe code is returned untouched.
func fixInsetsControllerOrder(src string) (string, bool) {
	insets := strings.Index(src, "window.insetsController")
	if insets < 0 {
		return src, false
	}
	// A decorView mention earlier in the file is NOT proof of
	// safety: the buggy template touches decorView only in its
	// SDK < 30 else-branch, which never runs on the versions that
	// read insetsController. Only a prior setContentView, or this
	// fix's own marker from a previous staging, counts.
	for _, safe := range []string{"setContentView(", "getInsetsController() dereferences it"} {
		if idx := strings.Index(src, safe); idx >= 0 && idx < insets {
			return src, false
		}
	}
	lineStart := strings.LastIndex(src[:insets], "\n") + 1
	indent := src[lineStart:insets]
	indent = indent[:len(indent)-len(strings.TrimLeft(indent, " \t"))]
	fix := indent + "window.decorView // installs the decor view; getInsetsController() dereferences it and crashes before setContentView on API 30+\n"
	return src[:lineStart] + fix + src[lineStart:], true
}

// stageXMLKotlinSources copies the project's Kotlin sources into the
// build scratch directory with the insetsController ordering fixed,
// when an XML project's MainActivity still carries the crash. It
// returns "" when no staging is needed (Compose, already-fixed or
// custom code that installs the decor first).
func stageXMLKotlinSources(project *entity.Project, projPath, scratch string) (string, error) {
	if project.Type != entity.ProjectTypeUIAPK || project.UIFramework == entity.UIFrameworkCompose {
		return "", nil
	}
	srcDir := filepath.Join(projPath, "src", "main", "kotlin")
	if _, err := os.Stat(srcDir); err != nil {
		// Java-only project: no Kotlin MainActivity to stage.
		return "", nil
	}
	needsFix := false
	err := filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || filepath.Base(path) != "MainActivity.kt" {
			return err
		}
		data, readErr := os.ReadFile(path) // #nosec G304,G122 -- source file inside the project being built
		if readErr != nil {
			return readErr
		}
		if _, changed := fixInsetsControllerOrder(string(data)); changed {
			needsFix = true
		}
		return nil
	})
	if err != nil || !needsFix {
		return "", err
	}

	stagedDir := filepath.Join(scratch, "kotlin-src")
	err = filepath.WalkDir(srcDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(srcDir, path)
		if relErr != nil {
			return relErr
		}
		dest := filepath.Join(stagedDir, rel)
		if d.IsDir() {
			return os.MkdirAll(dest, 0o750)
		}
		data, readErr := os.ReadFile(path) // #nosec G304,G122 -- source file inside the project being built
		if readErr != nil {
			return readErr
		}
		if filepath.Base(path) == "MainActivity.kt" {
			if fixed, changed := fixInsetsControllerOrder(string(data)); changed {
				data = []byte(fixed)
			}
		}
		if mkErr := os.MkdirAll(filepath.Dir(dest), 0o750); mkErr != nil {
			return mkErr
		}
		return os.WriteFile(dest, data, 0o600)
	})
	if err != nil {
		return "", err
	}
	logger.Warn("MainActivity reads window.insetsController before setContentView, which crashes on API 30+; building a fixed staged copy (project files untouched). Move the insetsController call after setContentView to silence this.")
	return stagedDir, nil
}
