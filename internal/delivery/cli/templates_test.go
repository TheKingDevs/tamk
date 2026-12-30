package cli

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/TheKingDevs/tamk/internal/config"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/internal/usecase"
)

// The listing shows every template with its default app name, the
// type it implies and a description, and fits a phone-width
// terminal without overflowing.
func TestRenderTemplateList(t *testing.T) {
	for _, width := range []int{44, 80} {
		list := renderTemplateList(width)
		flat := strings.Join(strings.Fields(list), " ")
		for _, want := range []string{
			"simple", "notify", "ui_apk (xml)", "notification lab",
			"counter", "Counter", "ui_apk (compose)", "Compose tap counter",
			"javaLab", "JavaLab", "ui_apk (xml) · java", "Java task list",
			"webLab", "WebLab", "webapp", "internal assets or an external URL",
			"weblab = webLab",
		} {
			if !strings.Contains(flat, want) {
				t.Errorf("width %d: list missing %q:\n%s", width, want, list)
			}
		}
		for _, line := range strings.Split(list, "\n") {
			if utf8.RuneCountInString(line) > width {
				t.Errorf("width %d: line overflows: %q", width, line)
			}
		}
	}
}

// `tamk templates` and `tamk create --list-templates` print the same
// list; combining the list flag with creation flags is an error.
func TestTemplatesCommands(t *testing.T) {
	run := func(args ...string) (string, error) {
		cmd := NewRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		err := cmd.ExecuteContext(context.Background())
		return out.String(), err
	}
	list, err := run("templates")
	if err != nil {
		t.Fatalf("tamk templates: %v", err)
	}
	viaCreate, err := run("create", "--list-templates")
	if err != nil {
		t.Fatalf("tamk create --list-templates: %v", err)
	}
	if list != viaCreate {
		t.Errorf("listings differ:\n%s\n---\n%s", list, viaCreate)
	}
	if _, err := run("templates", "extra"); err == nil {
		t.Error("tamk templates extra succeeded, want usage error")
	}
	if _, err := run("create", "--list-templates", "--template", "simple"); err == nil {
		t.Error("create --list-templates --template succeeded, want conflict error")
	}
}

// An invalid template and template/flag conflicts fail before
// creating anything, naming the valid templates.
func TestCreateTemplateFlagErrors(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TAMK_HOME", filepath.Join(home, ".tamk"))
	projects := filepath.Join(home, "projects")
	t.Setenv("TAMK_PROJECT_DIR", projects)

	run := func(args ...string) error {
		cmd := NewRootCmd()
		var out bytes.Buffer
		cmd.SetOut(&out)
		cmd.SetErr(&out)
		cmd.SetArgs(args)
		return cmd.ExecuteContext(context.Background())
	}
	if err := run("create", "--template", "bogus"); err == nil ||
		!strings.Contains(err.Error(), "simple, counter, javaLab, webLab") {
		t.Errorf("invalid template error = %v, want the valid list", err)
	}
	if err := run("create", "--template", "counter", "--type", "webapp"); err == nil ||
		!strings.Contains(err.Error(), "conflicts") {
		t.Errorf("type conflict error = %v", err)
	}
	if err := run("create", "--template", "simple", "--framework", "compose"); err == nil ||
		!strings.Contains(err.Error(), "conflicts") {
		t.Errorf("framework conflict error = %v", err)
	}
	if err := run("create", "--template", "simple", "--url", "https://example.com"); err == nil ||
		!strings.Contains(err.Error(), "webLab") {
		t.Errorf("web flag on simple error = %v", err)
	}
	if err := run("create", "--template", "webLab", "--web-mode", "external"); err == nil ||
		!strings.Contains(err.Error(), "--url") {
		t.Errorf("webLab external without url error = %v", err)
	}
	if entries, _ := os.ReadDir(projects); len(entries) > 0 {
		t.Errorf("failed creations left projects behind: %v", entries)
	}
}

func newWizardUC(t *testing.T) (*usecase.CreateProjectUseCase, string) {
	t.Helper()
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	return usecase.NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg)), cfg.ProjectDir
}

func answerCreateWizard(t *testing.T, input string) {
	t.Helper()
	oldReader := stdinReader
	stdinReader = bufio.NewReader(strings.NewReader(input))
	t.Cleanup(func() { stdinReader = oldReader })
}

// Flags and wizard generate the same project from the same template
// choice: identical file trees (the keystore binary itself differs
// per generation, so only its presence is compared).
func TestTemplateFlagWizardEquivalence(t *testing.T) {
	if _, err := tools.ResolveKeytool(""); err != nil {
		t.Skip("keytool not in PATH: keystore generation cannot run in this environment")
	}
	oldPassword := password
	password = "test123"
	t.Cleanup(func() { password = oldPassword })

	// By flag: template only, default name.
	flagUC, flagProjects := newWizardUC(t)
	if err := createProjectFromFlags(context.Background(), flagUC, createOptions{
		template: "simple", version: "1.0.0", company: "Developer",
		webMode: "internal", framework: "xml", icon: "default",
		changed: map[string]bool{"template": true},
	}); err != nil {
		t.Fatalf("create by flag: %v", err)
	}

	// By wizard: template 1, then defaults for name/company/version.
	wizardUC, wizardProjects := newWizardUC(t)
	answerCreateWizard(t, "1\n\n\n\n")
	if err := createProjectInteractive(context.Background(), wizardUC); err != nil {
		t.Fatalf("create by wizard: %v", err)
	}

	flagTree := hashTree(t, filepath.Join(flagProjects, "notify"))
	wizardTree := hashTree(t, filepath.Join(wizardProjects, "notify"))
	if len(flagTree) != len(wizardTree) {
		t.Fatalf("file counts differ: flag %d, wizard %d", len(flagTree), len(wizardTree))
	}
	for rel, hash := range flagTree {
		if wizardTree[rel] != hash {
			t.Errorf("file %s differs between flag and wizard creation", rel)
		}
	}
}

// The wizard re-asks on an invalid template, accepts the template
// name typed out, and an informed name wins over the default.
func TestWizardTemplateChoices(t *testing.T) {
	if _, err := tools.ResolveKeytool(""); err != nil {
		t.Skip("keytool not in PATH: keystore generation cannot run in this environment")
	}
	oldPassword := password
	password = "test123"
	t.Cleanup(func() { password = oldPassword })

	uc, projects := newWizardUC(t)
	answerCreateWizard(t, "bogus\ncounter\n\n\n\n")
	if err := createProjectInteractive(context.Background(), uc); err != nil {
		t.Fatalf("wizard counter: %v", err)
	}
	if _, err := os.Stat(filepath.Join(projects, "Counter", "tamk.config")); err != nil {
		t.Errorf("wizard counter default project missing: %v", err)
	}

	uc2, projects2 := newWizardUC(t)
	answerCreateWizard(t, "webLab\nMeuLab\n\n\n1\n")
	if err := createProjectInteractive(context.Background(), uc2); err != nil {
		t.Fatalf("wizard webLab named: %v", err)
	}
	cfg, err := os.ReadFile(filepath.Join(projects2, "MeuLab", "tamk.config"))
	if err != nil {
		t.Fatalf("wizard webLab informed-name project missing: %v", err)
	}
	if !strings.Contains(string(cfg), `"template": "webLab"`) || !strings.Contains(string(cfg), `"name": "MeuLab"`) {
		t.Errorf("wizard webLab config:\n%s", cfg)
	}
}

func hashTree(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	hashes := map[string][32]byte{}
	err := filepath.Walk(root, func(path string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == filepath.Join("secret", "project.keystore") {
			// Present in both, bytes differ per generation.
			hashes[rel] = [32]byte{}
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		hashes[rel] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatalf("hash tree %s: %v", root, err)
	}
	return hashes
}
