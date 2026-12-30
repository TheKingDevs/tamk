package usecase

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

type SetupEnvironmentUseCase struct {
	cfg *config.Config
}

func NewSetupEnvironmentUseCase(cfg *config.Config) *SetupEnvironmentUseCase {
	return &SetupEnvironmentUseCase{cfg: cfg}
}

// setupToolNames is every tool `tamk setup` provisions: the JDK
// (via pkg on Termux), the native packaging tools and all jars.
var setupToolNames = []string{toolKeytool, toolJava, toolJavac, toolAAPT2, toolZipalign, toolKotlinc, toolApkSigner, toolD8, toolR8, toolBundletool}

func (uc *SetupEnvironmentUseCase) toolManager() tools.ToolManager {
	return tools.New(tools.ConfigFor(uc.cfg))
}

// MissingSetupTools returns the setup tools that cannot be resolved
// right now, so the CLI can offer to install/download them before
// setup starts (and before the keytool preflight inside Execute).
func (uc *SetupEnvironmentUseCase) MissingSetupTools(ctx context.Context) []tools.MissingTool {
	return tools.CheckMissing(ctx, uc.toolManager(), setupToolNames)
}

// DownloadMissingSetupTools downloads the named tools tamk can fetch
// into the managed tools directory.
func (uc *SetupEnvironmentUseCase) DownloadMissingSetupTools(ctx context.Context, names []string) error {
	return uc.toolManager().DownloadMissingTools(ctx, names)
}

// ExecuteScanTools provisions only the optional deep-scan tools
// (jadx and apktool) for `tamk setup --scan-tools`. They are not
// part of the default setup: together they download about 90 MB
// that building apps never needs.
func (uc *SetupEnvironmentUseCase) ExecuteScanTools(ctx context.Context, force bool) error {
	logger.Step("Preparing the deep-scan tools...")
	logger.Debug(fmt.Sprintf("Detected environment: %s", uc.cfg.Env))
	if err := tools.InstallScanTools(ctx, uc.cfg.ToolsDir, force); err != nil {
		return err
	}
	logger.Success("Deep-scan tools ready: 'tamk scan --deep' will use them")
	return nil
}

func (uc *SetupEnvironmentUseCase) Execute(ctx context.Context) error {
	logger.Step("Preparing everything you need...")
	logger.Debug(fmt.Sprintf("Detected environment: %s", uc.cfg.Env))

	// Keystore preflight before any download: setup generates a debug
	// keystore at the end, and a missing JDK must surface now with
	// the install command, not after the tools download.
	if _, err := os.Stat(uc.cfg.Keystore); os.IsNotExist(err) {
		if _, err := tools.ResolveKeytool(uc.cfg.ToolsDir); err != nil {
			return err
		}
	}

	if err := uc.ensureDirectories(); err != nil {
		return fmt.Errorf("failed to create directories: %w", err)
	}

	// Extract embedded tools
	logger.Debug("Extracting embedded tools...")
	toolMgr := uc.toolManager()
	logger.Debug(fmt.Sprintf("Tools dir: %s", toolMgr.ToolsDir()))
	// Downloading the build tools is the point of setup on a clean
	// machine; a failure here must not end in a false "setup complete".
	toolsErr := toolMgr.Setup()
	if toolsErr != nil {
		logger.Warn("Some build tools are still missing or do not run yet")
		logger.Debug(fmt.Sprintf("Build tools setup detail: %v", toolsErr))
	} else {
		logger.Success("Build tools ready")
		logger.Debug(fmt.Sprintf("Build tools ready in %s", config.DisplayPath(toolMgr.ToolsDir())))
	}

	// The base Android platform jar ships inside the binary and
	// lives in exactly one managed copy with the build tools;
	// resolving it here extracts that copy when needed and
	// migrates away the duplicate older setups downloaded. There
	// is no platform archive to download anymore. A jar the user
	// pointed at is used as-is and never written to.
	sdkJar, err := toolMgr.SDKJar()
	if err != nil {
		return fmt.Errorf("failed to prepare the Android platform: %w", err)
	}
	logger.Success("Android platform ready")
	logger.Debug(fmt.Sprintf("Android platform jar: %s", sdkJar))

	if err := uc.generateDebugKeystore(ctx); err != nil {
		return fmt.Errorf("failed to create the debug signing key: %w", err)
	}

	logger.Debug(fmt.Sprintf("SDK path: %s", uc.cfg.SDKPath))
	logger.Debug(fmt.Sprintf("Keystore path: %s", uc.cfg.Keystore))
	logger.Debug(fmt.Sprintf("Tools dir: %s", toolMgr.ToolsDir()))

	if toolsErr != nil {
		return fmt.Errorf("setup incomplete: %w", toolsErr)
	}
	logger.Success("Everything is ready")
	return nil
}

// ensureDirectories creates only the debug keystore's directory.
// The platform jar's managed directory is the tool manager's to
// create, and a directory the user pointed TAMK_SDK_PATH into is
// never created or written by setup.
func (uc *SetupEnvironmentUseCase) ensureDirectories() error {
	return os.MkdirAll(filepath.Dir(uc.cfg.Keystore), 0o755)
}

func (uc *SetupEnvironmentUseCase) generateDebugKeystore(ctx context.Context) error {
	if _, err := os.Stat(uc.cfg.Keystore); err == nil {
		logger.Info("Debug signing key already exists")
		return nil
	}

	logger.Step("Creating the debug signing key...")

	ksDir := filepath.Dir(uc.cfg.Keystore)
	if err := os.MkdirAll(ksDir, 0o700); err != nil {
		return err
	}

	args := []string{
		"-genkey", "-v",
		"-keystore", uc.cfg.Keystore,
		"-alias", "androiddebugkey",
		"-keyalg", "RSA",
		"-keysize", "2048",
		"-validity", "10000",
		"-storepass:env", "TAMK_DEBUG_KS_PASS",
		"-keypass:env", "TAMK_DEBUG_KS_PASS",
		"-dname", "CN=Android Debug, OU=Android, O=Android, L=Unknown, ST=Unknown, C=US",
	}

	keytoolPath, err := tools.ResolveKeytool(uc.cfg.ToolsDir)
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, keytoolPath, args...) // #nosec G204 -- keytool resolved by the JDK resolver, fixed argv, password via env
	cmd.Env = append(os.Environ(), "TAMK_DEBUG_KS_PASS=android")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("creating the debug signing key failed: %w", err)
	}

	if err := os.Chmod(uc.cfg.Keystore, 0o600); err != nil {
		return fmt.Errorf("failed to protect the debug signing key file: %w", err)
	}

	logger.Success("Debug signing key created")
	return nil
}
