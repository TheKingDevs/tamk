// Package errors defines the shared error values.
package errors

import "errors"

var (
	ErrInvalidURL            = errors.New("invalid URL (must be http/https)")
	ErrProjectNotFound       = errors.New("project not found")
	ErrSDKNotFound           = errors.New("SDK not configured (run tamk --setup)")
	ErrKeystoreNotFound      = errors.New("keystore not found")
	ErrKeystoreInvalidPass   = errors.New("keystore password incorrect")
	ErrBuildFailed           = errors.New("build failed")
	ErrTemplateNotFound      = errors.New("template not found")
	ErrPathTraversal         = errors.New("path traversal detected")
	ErrNotAWebAppProject     = errors.New("not a WebApp project")
	ErrAPKBaseNotFound       = errors.New("APK base not found (build the project first)")
	ErrUpdateCheckFailed     = errors.New("update check failed")
	ErrDeviceNotConnected    = errors.New("no device connected")
	ErrWatchdogNotAvailable  = errors.New("file watcher not available")
	ErrWebSocketNotAvailable = errors.New("websocket not available")
)

type BuildError struct {
	Phase string
	Err   error
}

// phaseStage names a build phase the way the user sees the build:
// the clean stage that was running, never the internal tool that
// happened to fail inside it. The cause after the colon is the real
// one, unchanged, so the user can act on it.
func phaseStage(phase string) string {
	switch phase {
	case "aapt2_compile", "aapt2_link":
		return "preparing resources"
	case "kotlin_compile":
		return "compiling code"
	case "d8":
		return "preparing code"
	case "r8":
		return "optimizing and protecting code"
	case "package_dex", "zipalign":
		return "packaging the app"
	case "apk_sign":
		return "signing the app"
	case "aab_build":
		return "packaging the app bundle"
	default:
		return "building"
	}
}

func (e *BuildError) Error() string {
	return "build failed while " + phaseStage(e.Phase) + ": " + e.Err.Error()
}

func (e *BuildError) Unwrap() error {
	return e.Err
}
