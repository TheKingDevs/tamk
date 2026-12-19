package usecase

import (
	"archive/zip"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/download"
	"github.com/TheKingDevs/tamk/pkg/logger"
	"github.com/TheKingDevs/tamk/pkg/progress"
)

type SetupEnvironmentUseCase struct {
	cfg *config.Config
}

func NewSetupEnvironmentUseCase(cfg *config.Config) *SetupEnvironmentUseCase {
	return &SetupEnvironmentUseCase{cfg: cfg}
}

// setupToolNames is every tool `tamk setup` provisions: the JDK
// (via pkg on Termux), the native packaging tools and all jars.
var setupToolNames = []string{"keytool", "java", "aapt2", "zipalign", "kotlinc", "apksigner", "d8", "r8", "bundletool"}

func (uc *SetupEnvironmentUseCase) toolManager() tools.ToolManager {
	return tools.New(tools.Config{
		DevDir:   uc.cfg.DevDir,
		SDKPath:  uc.cfg.SDKPath,
		ToolsDir: uc.cfg.ToolsDir,
	})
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

const sdkURL = "https://dl.google.com/android/repository/platform-30_r03.zip"
const sdkZipName = "platform-30_r03.zip"

func (uc *SetupEnvironmentUseCase) Execute(ctx context.Context) error {
	logger.Step("Preparing everything you need...")
	logger.Debug(fmt.Sprintf("Detected environment: %s", uc.cfg.Env))

	// Keystore preflight before any download: setup generates a debug
	// keystore at the end, and a missing JDK must surface now with
	// the install command, not after the SDK download.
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
	toolMgr := tools.New(tools.Config{
		DevDir:   uc.cfg.DevDir,
		SDKPath:  uc.cfg.SDKPath,
		ToolsDir: uc.cfg.ToolsDir,
	})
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

	if err := uc.downloadSDK(ctx); err != nil {
		return fmt.Errorf("failed to download the Android platform: %w", err)
	}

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

func (uc *SetupEnvironmentUseCase) VerifyEnvironment() bool {
	allGood := true

	if _, err := os.Stat(uc.cfg.SDKPath); os.IsNotExist(err) {
		logger.Warn("Android platform not found (run 'tamk setup')")
		allGood = false
	} else {
		logger.Info("Android platform ready")
	}

	if _, err := os.Stat(uc.cfg.Keystore); os.IsNotExist(err) {
		logger.Warn("Debug signing key not found (run 'tamk setup')")
		allGood = false
	} else {
		logger.Info("Debug signing key ready")
	}

	if missing := uc.MissingSetupTools(context.Background()); len(missing) > 0 {
		logger.Warn(tools.MissingGuidance(missing))
		allGood = false
	} else {
		logger.Info("Build tools ready")
		logger.Debug("Build tools found: " + strings.Join(setupToolNames, ", "))
	}

	return allGood
}

func (uc *SetupEnvironmentUseCase) ensureDirectories() error {
	dirs := []string{
		filepath.Dir(uc.cfg.SDKPath),
		filepath.Dir(uc.cfg.Keystore),
	}
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
	}
	return nil
}

func (uc *SetupEnvironmentUseCase) downloadSDK(ctx context.Context) error {
	if _, err := os.Stat(uc.cfg.SDKPath); err == nil {
		logger.Info("Android platform already downloaded")
		return nil
	}

	zipPath := filepath.Join(filepath.Dir(uc.cfg.SDKPath), sdkZipName)
	err := progress.RunBytes(os.Stderr, "Downloading the Android platform", func(report func(written, total int64)) error {
		return download.ToFileWithProgress(ctx, sdkURL, zipPath, 512<<20, report)
	})
	if err != nil {
		return fmt.Errorf("failed to download the Android platform: %w", err)
	}
	defer os.Remove(zipPath)

	// Extract only android.jar, in-process: no external unzip, no
	// zip-slip surface, and nothing else from the archive hits the disk.
	logger.Step("Preparing the Android platform...")
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return fmt.Errorf("failed to open the Android platform archive: %w", err)
	}
	defer reader.Close()

	for _, f := range reader.File {
		if filepath.Base(f.Name) != "android.jar" || strings.Contains(f.Name, "..") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return err
		}
		tmp, err := os.CreateTemp(filepath.Dir(uc.cfg.SDKPath), ".android-jar-*")
		if err != nil {
			rc.Close()
			return err
		}
		_, copyErr := io.Copy(tmp, io.LimitReader(rc, 512<<20))
		rc.Close()
		closeErr := tmp.Close()
		if copyErr != nil {
			os.Remove(tmp.Name())
			return copyErr
		}
		if closeErr != nil {
			os.Remove(tmp.Name())
			return closeErr
		}
		if err := os.Rename(tmp.Name(), uc.cfg.SDKPath); err != nil {
			os.Remove(tmp.Name())
			return err
		}
		logger.Success("Android platform ready")
		return nil
	}
	return fmt.Errorf("the Android platform archive did not contain what tamk needs")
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
