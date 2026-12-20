package cli

import (
	"bufio"
	"bytes"
	"context"
	"strings"
	"testing"
	"time"
)

// The CLI sweep: every command validates its arguments. An unknown
// command, an extra argument or an unknown help topic is a usage
// error (non-zero exit in main), never help text with exit 0, and
// never the command running anyway (setup/update with a stray
// argument used to download/check for real).
func TestCLISweepInvalidInvocationsFail(t *testing.T) {
	cases := [][]string{
		{"boguscmd"},
		{"--bogus"},
		{"help", "bogus"},
		{"help", "build", "bogus"},
		{"version", "extra"},
		{"version", "--guardian"},
		{"version", "--debug"},
		{"setup", "extra"},
		{"update", "extra"},
		{"shell", "extra"},
		{"create", "extra"},
		{"create", "-n", "OnlyName"},
		{"create", "-t", "ui_apk"},
		{"create", "--framework", "compose"},
		{"build", "extra"},
		{"build", "--target", "bogus"},
		{"dev", "extra"},
		{"run", "a.kt", "b.kt"},
		{"install", "notaport"},
		{"install", "0"},
		{"install", "99999"},
		{"logs", "extra"},
		{"logs", "--level", "bogus"},
		{"logs", "--source", "bogus"},
		{"logs", "--lines", "-1"},
		{"logs", "--method", "bogus"},
		{"install", "--method", "bogus"},
		{"install", "--method", "lan", "--device", "emulator-5554"},
		{"install", "8080", "--adb"},
		{"device", "bogus"},
		{"device", "list"},
		{"device", "status"},
		{"device", "connect", "--method", "usb"},
		{"device", "remove", "1"},
		{"device", "--connect", "a", "b"},
		{"device", "--connect", "--attempts", "0"},
		{"device", "--connect", "--attempts", "9"},
		{"device", "--connect", "--method", "bogus"},
		{"install", "device", "1"},
		{"install", "device"},
		{"logs", "device", "1"},
		{"help", "device-connect"},
		{"help", "device-usr"},
		{"device", "pair", "a", "b"},
		{"device", "disconnect", "--all", "192.168.0.10:37123"},
		{"device", "use", "--clear", "emulator-5554"},
		{"libs", "bogus"},
		{"libs", "list", "extra"},
		{"libs", "classpath", "extra"},
		{"libs", "installed", "extra"},
		{"libs", "install"},
		{"libs", "install", "a", "b"},
		{"libs", "remove"},
		{"completion", "bogus"},
		{"completion", "bash", "extra"},
	}
	for _, args := range cases {
		cmd := NewRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if err := executeCommand(context.Background(), cmd); err == nil {
			t.Errorf("tamk %s: succeeded, want usage error (output: %q)", strings.Join(args, " "), out.String())
		}
	}
}

func TestCLISweepValidInvocations(t *testing.T) {
	for _, args := range [][]string{
		{"--help"},
		{"-h"},
		{"help"},
		{"help", "build"},
		{"help", "libs", "install"},
		{"--version"},
		{"version"},
		{"libs", "--help"},
		{"completion", "--help"},
		{"completion", "bash"},
		{"create", "--help"},
		{"build", "--help"},
		{"logs", "--help"},
		{"help", "logs"},
		{"device", "--help"},
		{"help", "device"},
		{"device", "methods"},
		{"device", "pair", "--help"},
		{"help", "device-pair"},
		{"help", "device-use"},
		{"help", "device", "use"},
		{"help", "libs-install"},
		{"help", "completion-bash"},
		{"install", "--help"},
	} {
		cmd := NewRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if err := executeCommand(context.Background(), cmd); err != nil {
			t.Errorf("tamk %s: %v", strings.Join(args, " "), err)
		}
		if out.Len() == 0 {
			t.Errorf("tamk %s: no output", strings.Join(args, " "))
		}
	}
}

// Build-only flags belong to build: its help lists them, other
// commands' help must not promise flags they ignore.
func TestBuildFlagsScopedToBuild(t *testing.T) {
	help := func(args ...string) string {
		cmd := NewRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		if err := executeCommand(context.Background(), cmd); err != nil {
			t.Fatalf("tamk %s: %v", strings.Join(args, " "), err)
		}
		return out.String()
	}
	buildHelp := help("build", "--help")
	for _, flag := range []string{"--guardian", "--optimize", "--parallel", "--debug", "--target", "--project"} {
		if !strings.Contains(buildHelp, flag) {
			t.Errorf("build help missing %s:\n%s", flag, buildHelp)
		}
	}
	for _, args := range [][]string{{"version", "--help"}, {"libs", "list", "--help"}, {"setup", "--help"}} {
		text := help(args...)
		for _, flag := range []string{"--guardian", "--optimize", "--parallel", "--debug"} {
			if strings.Contains(text, flag) {
				t.Errorf("tamk %s help lists build-only %s:\n%s", strings.Join(args, " "), flag, text)
			}
		}
	}
}

// A closed stdin must end the wizard with an error, promptly. It
// used to treat EOF as an empty answer forever: the password loop
// spun at full CPU and SIGTERM was ignored.
func TestWizardClosedStdinFailsPromptly(t *testing.T) {
	original := stdinReader
	stdinReader = bufio.NewReader(strings.NewReader(""))
	defer func() { stdinReader = original }()

	done := make(chan error, 1)
	go func() {
		done <- createProjectInteractive(context.Background(), nil)
	}()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("wizard on closed stdin succeeded, want error")
		}
	case <-time.After(10 * time.Second):
		t.Fatal("wizard on closed stdin did not return within 10s")
	}
}

func TestAskClosedStdin(t *testing.T) {
	original := stdinReader
	stdinReader = bufio.NewReader(strings.NewReader(""))
	defer func() { stdinReader = original }()

	if _, err := ask("Question", "default"); err == nil {
		t.Error("ask on closed stdin returned no error")
	}
	if _, err := askSecret("Password"); err == nil {
		t.Error("askSecret on closed stdin returned no error")
	}
	// A final line without a newline is still an answer.
	stdinReader = bufio.NewReader(strings.NewReader("answer"))
	got, err := ask("Question", "default")
	if err != nil || got != "answer" {
		t.Errorf("ask final line = %q, %v; want answer", got, err)
	}
}
