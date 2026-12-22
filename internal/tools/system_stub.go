//go:build windows

package tools

import (
	"context"
	"fmt"
)

// newSystemManager returns a stub for Windows.
// Windows uses embedded tools instead.
func newSystemManager(cfg Config) ToolManager {
	return &stubSystemManager{cfg: cfg}
}

type stubSystemManager struct {
	cfg Config
}

func (m *stubSystemManager) Setup() error {
	return fmt.Errorf("system tools not available on Windows; use embedded tools")
}

func (m *stubSystemManager) IsSetup() bool {
	return false
}

func (m *stubSystemManager) ToolsDir() string {
	return ""
}

func (m *stubSystemManager) Bundletool(_ context.Context) (string, error) {
	return "", fmt.Errorf("system tools not available on Windows; use embedded tools")
}

func (m *stubSystemManager) AAPT2(_ context.Context) (string, error) {
	return "", fmt.Errorf("system tools not available on Windows; use embedded tools")
}

func (m *stubSystemManager) ApkSigner(_ context.Context) (string, error) {
	return "", fmt.Errorf("system tools not available on Windows; use embedded tools")
}

func (m *stubSystemManager) Zipalign(_ context.Context) (string, error) {
	return "", fmt.Errorf("system tools not available on Windows; use embedded tools")
}

func (m *stubSystemManager) D8(_ context.Context) (string, error) {
	return "", fmt.Errorf("system tools not available on Windows; use embedded tools")
}

func (m *stubSystemManager) R8(_ context.Context) (string, error) {
	return "", fmt.Errorf("system tools not available on Windows; use embedded tools")
}

func (m *stubSystemManager) KotlinCompiler(_ context.Context) (string, error) {
	return "", fmt.Errorf("system tools not available on Windows; use embedded tools")
}

// Keytool resolves the JDK keytool even though the embedded/system
// build tools are unavailable on this platform.
func (m *stubSystemManager) Keytool(_ context.Context) (string, error) {
	return ResolveKeytool(m.cfg.ToolsDir)
}

// Java resolves the JDK java binary; see Keytool.
func (m *stubSystemManager) Java(_ context.Context) (string, error) {
	return ResolveJava(m.cfg.ToolsDir)
}

func (m *stubSystemManager) SDKJar() (string, error) {
	return "", fmt.Errorf("system tools not available on Windows; use embedded tools")
}

func (m *stubSystemManager) DownloadMissingTools(_ context.Context, _ []string) error {
	return fmt.Errorf("system tools not available on Windows; use embedded tools")
}

// Inspect on the stub still resolves JDK tools, which exist on every
// platform; the system build tools are absent here by definition.
func (m *stubSystemManager) Inspect(name string) ToolInspection {
	if IsJDKTool(name) || name == toolJavac {
		if path, err := ResolveJDKTool(name, m.cfg.ToolsDir); err == nil {
			return ToolInspection{Name: name, Present: true, Path: path, Reference: path}
		}
	}
	return ToolInspection{Name: name}
}
