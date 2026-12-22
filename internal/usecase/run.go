package usecase

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

type RunUseCase struct {
	tools tools.ToolManager
}

func NewRunUseCase(tools tools.ToolManager) *RunUseCase {
	return &RunUseCase{tools: tools}
}

type RunInput struct {
	ProjectPath string
	FileName    string
}

type RunOutput struct {
	ExitCode int
	Output   string
}

func (uc *RunUseCase) Execute(ctx context.Context, input RunInput) (*RunOutput, error) {
	// Find the Kotlin/Java file
	filePath, err := uc.findSourceFile(input.ProjectPath, input.FileName)
	if err != nil {
		return nil, err
	}

	logger.Step(fmt.Sprintf("Compiling %s...", filePath))

	isJava := strings.HasSuffix(filePath, ".java")
	kotlincPath := ""
	if !isJava {
		var err error
		kotlincPath, err = uc.tools.KotlinCompiler(ctx)
		if err != nil {
			return nil, fmt.Errorf("the Kotlin compiler was not found, run 'tamk setup': %w", err)
		}
	}

	// Per-run temp directory: a fixed .tamk-run inside the project
	// collided between concurrent runs and RemoveAll deleted whatever
	// the user already had there. config.MkdirTemp resolves a writable
	// temp root even inside Termux, where /tmp does not exist and a
	// scrubbed TMPDIR would send os.MkdirTemp to that missing path.
	tmpDir, err := config.MkdirTemp("tamk-run-*")
	if err != nil {
		return nil, fmt.Errorf("failed to create temp dir: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	// Get SDK jar path for classpath
	sdkPath, err := uc.tools.SDKJar()
	if err != nil {
		logger.Warn("Android platform not available, compiling without it; run 'tamk setup' to prepare it")
		logger.Debug(fmt.Sprintf("SDK jar not found: %v", err))
		sdkPath = ""
	}

	// Compile the source. Java goes through javac: kotlinc accepts
	// .java files only alongside Kotlin sources and fails a lone
	// Java file with javac's "no source files".
	var compileCmd *exec.Cmd
	if isJava {
		javacPath := findJavac()
		if javacPath == "" {
			return nil, fmt.Errorf("a JDK 21 is required to run Java files; install it and set JAVA_HOME or put it on the PATH")
		}
		compileArgs := []string{"-d", tmpDir}
		if sdkPath != "" {
			compileArgs = append(compileArgs, "-cp", sdkPath)
		}
		compileArgs = append(compileArgs, filePath)
		compileCmd = withJDKEnv(exec.CommandContext(ctx, javacPath, compileArgs...), uc.tools.ToolsDir())
	} else {
		compileArgs := []string{filePath, "-d", tmpDir}
		if sdkPath != "" {
			compileArgs = append(compileArgs, "-cp", sdkPath)
		}
		runArgv := kotlincArgv(kotlincPath, uc.tools.ToolsDir())
		compileCmd = withJDKEnv(exec.CommandContext(ctx, runArgv[0], append(runArgv[1:], compileArgs...)...), uc.tools.ToolsDir())
	}
	output, err := compileCmd.CombinedOutput()
	if err != nil {
		if len(output) > 64*1024 {
			output = output[len(output)-64*1024:]
		}
		return nil, fmt.Errorf("compilation failed: %s\n%s", err.Error(), string(output))
	}

	logger.Success("Compiled")

	// Find the main class
	mainClass, err := uc.findMainClass(tmpDir, filePath)
	if err != nil {
		return nil, err
	}

	logger.Step("Running your program...")
	logger.Debug(fmt.Sprintf("Running %s", mainClass))

	// Execute the compiled class: plain java for Java sources, the
	// kotlin launcher (with the stdlib on the classpath) for Kotlin.
	var runCmd *exec.Cmd
	if isJava {
		javaPath, err := tools.ResolveJava(uc.tools.ToolsDir())
		if err != nil {
			return nil, err
		}
		runCmd = withJDKEnv(exec.CommandContext(ctx, javaPath, "-cp", tmpDir, mainClass), uc.tools.ToolsDir())
	} else {
		runtimeJar := uc.findKotlinRuntime(filepath.Dir(kotlincPath))
		classpath := tmpDir
		if runtimeJar != "" {
			classpath = tmpDir + string(os.PathListSeparator) + runtimeJar
		}
		// The kotlin launcher ships next to kotlinc; PATH may not
		// have it when the compiler came from `tamk setup`.
		kotlinBin := filepath.Join(filepath.Dir(kotlincPath), "kotlin")
		if _, err := os.Stat(kotlinBin); err != nil {
			kotlinBin = "kotlin"
		}
		runCmd = withJDKEnv(exec.CommandContext(ctx, kotlinBin, "-cp", classpath, mainClass), uc.tools.ToolsDir())
	}
	runCmd.Stdout = os.Stdout
	runCmd.Stderr = os.Stderr
	runCmd.Stdin = os.Stdin

	if err := runCmd.Run(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return &RunOutput{ExitCode: exitErr.ExitCode()}, nil
		}
		return nil, fmt.Errorf("execution failed: %w", err)
	}

	return &RunOutput{ExitCode: 0}, nil
}

func (uc *RunUseCase) findSourceFile(projectPath, fileName string) (string, error) {
	if fileName == "" {
		// Look for Main.kt or Main.java in src/
		candidates := []string{
			filepath.Join(projectPath, "src", "Main.kt"),
			filepath.Join(projectPath, "src", "main.kt"),
			filepath.Join(projectPath, "src", "Main.java"),
			filepath.Join(projectPath, "src", "main.java"),
		}
		for _, c := range candidates {
			if _, err := os.Stat(c); err == nil {
				return c, nil
			}
		}
		return "", fmt.Errorf("no source file found in %s/src/", projectPath)
	}

	// Use provided filename; it must stay inside the project.
	filePath := filepath.Join(projectPath, fileName)
	if rel, err := filepath.Rel(projectPath, filePath); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(os.PathSeparator)) {
		return "", fmt.Errorf("file must be inside the project: %s", fileName)
	}
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		// Try in src/
		filePath = filepath.Join(projectPath, "src", fileName)
		if _, err := os.Stat(filePath); os.IsNotExist(err) {
			return "", fmt.Errorf("file not found: %s", fileName)
		}
	}

	if !strings.HasSuffix(filePath, ".kt") && !strings.HasSuffix(filePath, ".java") {
		return "", fmt.Errorf("unsupported file type: %s (only .kt and .java supported)", filePath)
	}

	return filePath, nil
}

func (uc *RunUseCase) findMainClass(classDir, sourceFile string) (string, error) {
	// Extract class name from source file
	baseName := filepath.Base(sourceFile)
	classDir2 := strings.TrimSuffix(strings.TrimSuffix(baseName, ".kt"), ".java")

	// Look for .class file
	var mainClass string
	err := filepath.Walk(classDir, func(path string, info os.FileInfo, err error) error {
		if err != nil {
			return nil
		}
		if !info.IsDir() && strings.HasSuffix(path, ".class") {
			// Check if it's the main class (has main method)
			classFile := strings.TrimPrefix(path, classDir+string(os.PathSeparator))
			classFile = strings.TrimSuffix(classFile, ".class")
			classFile = strings.ReplaceAll(classFile, string(os.PathSeparator), ".")

			if strings.Contains(classFile, classDir2) || strings.HasSuffix(classFile, "Kt") {
				mainClass = classFile
				return filepath.SkipDir
			}
		}
		return nil
	})
	if err != nil {
		return "", err
	}

	if mainClass == "" {
		return "", fmt.Errorf("main class not found in %s", classDir)
	}

	return mainClass, nil
}

func (uc *RunUseCase) findKotlinRuntime(kotlinBinDir string) string {
	// kotlin binary is usually in bin/, lib is in ../lib/
	libDir := filepath.Join(filepath.Dir(kotlinBinDir), "lib")
	if info, err := os.Stat(libDir); err == nil && info.IsDir() {
		// Look for kotlin-stdlib.jar
		entries, _ := os.ReadDir(libDir)
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), "kotlin-stdlib") && strings.HasSuffix(e.Name(), ".jar") {
				return filepath.Join(libDir, e.Name())
			}
		}
	}
	return ""
}
