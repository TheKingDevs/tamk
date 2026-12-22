//go:build !windows

package tools

import (
	"context"
	"fmt"
	"runtime"
)

// newEmbeddedManager returns a stub for non-Windows platforms.
func newEmbeddedManager(cfg Config) ToolManager {
	return &stubEmbeddedManager{cfg: cfg}
}

type stubEmbeddedManager struct {
	cfg Config
}

func (m *stubEmbeddedManager) Setup() error {
	return fmt.Errorf("embedded tools not available on %s", runtime.GOOS)
}

func (m *stubEmbeddedManager) IsSetup() bool {
	return false
}

func (m *stubEmbeddedManager) ToolsDir() string {
	return ""
}

func (m *stubEmbeddedManager) Bundletool(_ context.Context) (string, error) {
	return "", fmt.Errorf("embedded tools not available on %s", runtime.GOOS)
}

func (m *stubEmbeddedManager) AAPT2(_ context.Context) (string, error) {
	return "", fmt.Errorf("embedded tools not available on %s", runtime.GOOS)
}

func (m *stubEmbeddedManager) ApkSigner(_ context.Context) (string, error) {
	return "", fmt.Errorf("embedded tools not available on %s", runtime.GOOS)
}

func (m *stubEmbeddedManager) Zipalign(_ context.Context) (string, error) {
	return "", fmt.Errorf("embedded tools not available on %s", runtime.GOOS)
}

func (m *stubEmbeddedManager) D8(_ context.Context) (string, error) {
	return "", fmt.Errorf("embedded tools not available on %s", runtime.GOOS)
}

func (m *stubEmbeddedManager) R8(_ context.Context) (string, error) {
	return "", fmt.Errorf("embedded tools not available on %s", runtime.GOOS)
}

func (m *stubEmbeddedManager) KotlinCompiler(_ context.Context) (string, error) {
	return "", fmt.Errorf("embedded tools not available on %s", runtime.GOOS)
}

// Keytool resolves the JDK keytool even though the embedded/system
// build tools are unavailable on this platform.
func (m *stubEmbeddedManager) Keytool(_ context.Context) (string, error) {
	return ResolveKeytool(m.cfg.ToolsDir)
}

// Java resolves the JDK java binary; see Keytool.
func (m *stubEmbeddedManager) Java(_ context.Context) (string, error) {
	return ResolveJava(m.cfg.ToolsDir)
}

func (m *stubEmbeddedManager) SDKJar() (string, error) {
	return "", fmt.Errorf("embedded tools not available on %s", runtime.GOOS)
}

func (m *stubEmbeddedManager) DownloadMissingTools(_ context.Context, _ []string) error {
	return fmt.Errorf("embedded tools not available on %s", runtime.GOOS)
}

// Inspect on the stub still resolves JDK tools, which exist on every
// platform; the embedded build tools are absent here by definition.
func (m *stubEmbeddedManager) Inspect(name string) ToolInspection {
	if IsJDKTool(name) || name == toolJavac {
		if path, err := ResolveJDKTool(name, m.cfg.ToolsDir); err == nil {
			return ToolInspection{Name: name, Present: true, Path: path, Reference: path}
		}
	}
	return ToolInspection{Name: name}
}
