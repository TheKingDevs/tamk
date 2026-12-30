package usecase

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	repoFS "github.com/TheKingDevs/tamk/internal/repository/filesystem"
)

func newTemplateCreateUC(t *testing.T) (*CreateProjectUseCase, *config.Config) {
	t.Helper()
	cfg := config.New()
	cfg.TAMKHome = t.TempDir()
	cfg.ProjectDir = t.TempDir()
	return NewCreateProjectUseCase(cfg, repoFS.NewProjectRepository(), repoFS.NewTemplateRepository(cfg)), cfg
}

func readProjectFile(t *testing.T, projectPath, rel string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(projectPath, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatalf("read %s: %v", rel, err)
	}
	return string(data)
}

// simple with no name: the notify app — POST_NOTIFICATIONS in the
// manifest, editable title/text, channel + runtime permission +
// PendingIntent in the activity, bell small icon, credits, and the
// template recorded in tamk.config.
func TestCreateTemplateSimpleDefaultName(t *testing.T) {
	uc, _ := newTemplateCreateUC(t)
	out, err := uc.Execute(context.Background(), CreateProjectInput{
		Template: "simple", Version: "1.0.0", Company: "Developer",
	})
	if err != nil {
		t.Fatalf("Execute(simple): %v", err)
	}
	if out.Project.Name != "notify" || out.Project.Type != entity.ProjectTypeUIAPK ||
		out.Project.UIFramework != entity.UIFrameworkXML || out.Project.Template != "simple" {
		t.Errorf("project = %+v, want notify/ui_apk/xml/simple", out.Project)
	}
	manifest := readProjectFile(t, out.ProjectPath, "AndroidManifest.xml")
	if !strings.Contains(manifest, "android.permission.POST_NOTIFICATIONS") {
		t.Errorf("manifest lacks POST_NOTIFICATIONS:\n%s", manifest)
	}
	if !strings.Contains(manifest, ".NotificationActionReceiver") ||
		!strings.Contains(manifest, `android:exported="false"`) {
		t.Errorf("manifest lacks the non-exported action receiver:\n%s", manifest)
	}
	layout := readProjectFile(t, out.ProjectPath, "res/layout/activity_main.xml")
	for _, want := range []string{
		"@+id/edit_title", "@+id/edit_message", "@+id/btn_send",
		"@+id/group_theme", "@+id/btn_big_text", "@+id/btn_big_picture",
		"@+id/btn_inbox", "@+id/btn_progress", "@+id/btn_actions",
		"@+id/btn_reply", "@+id/btn_group", "@+id/btn_silent",
		"@+id/btn_urgent", "@+id/btn_scheduled",
		"Desenvolvido pela TheKingDevs",
	} {
		if !strings.Contains(layout, want) {
			t.Errorf("layout missing %q", want)
		}
	}
	activity := readProjectFile(t, out.ProjectPath, "src/main/kotlin/com/developer/notify/MainActivity.kt")
	for _, want := range []string{
		"POST_NOTIFICATIONS", "requestPermissions", "NotificationChannel",
		"IMPORTANCE_HIGH", "IMPORTANCE_LOW",
		"PendingIntent.getActivity", "R.drawable.ic_notification",
		"areNotificationsEnabled", "onRequestPermissionsResult",
		"BigTextStyle", "BigPictureStyle", "InboxStyle",
		"setProgress", "RemoteInput", "setGroupSummary",
		"setAndAllowWhileIdle", "FLAG_MUTABLE",
		"KEY_THEME_MODE", "MODE_SYSTEM", "AppTheme_Dark",
	} {
		if !strings.Contains(activity, want) {
			t.Errorf("activity missing %q", want)
		}
	}
	if _, err := os.Stat(filepath.Join(out.ProjectPath, "res/drawable/ic_notification.xml")); err != nil {
		t.Errorf("notification bell icon missing: %v", err)
	}
	receiver := readProjectFile(t, out.ProjectPath, "src/main/kotlin/com/developer/notify/NotificationActionReceiver.kt")
	for _, want := range []string{"ACTION_MARK_READ", "ACTION_REPLY", "ACTION_SCHEDULED", "getResultsFromIntent"} {
		if !strings.Contains(receiver, want) {
			t.Errorf("receiver missing %q", want)
		}
	}
	// The lab theme is teal on neutral surfaces; the prototype
	// purple must not come back in any generated resource.
	for _, rel := range []string{
		"res/layout/activity_main.xml", "res/values/styles.xml",
		"res/values/colors.xml", "res/values-night/colors.xml",
	} {
		content := readProjectFile(t, out.ProjectPath, rel)
		for _, purple := range []string{"#6200EE", "#3700B3", "#6750A4", "#D0BCFF"} {
			if strings.Contains(content, purple) {
				t.Errorf("%s still carries prototype purple %s", rel, purple)
			}
		}
	}
	if styles := readProjectFile(t, out.ProjectPath, "res/values/styles.xml"); !strings.Contains(styles, "AppTheme.Dark") {
		t.Errorf("styles lack the dark theme")
	}
	if cfg := readProjectFile(t, out.ProjectPath, "tamk.config"); !strings.Contains(cfg, `"template": "simple"`) {
		t.Errorf("tamk.config does not record the template:\n%s", cfg)
	}
}

// counter and webLab keep their current starters, under their
// default names; webLab defaults to internal assets and accepts the
// external mode with a URL. Template spelling is case-insensitive
// and recorded canonically.
func TestCreateTemplateCounterAndWebLab(t *testing.T) {
	uc, _ := newTemplateCreateUC(t)
	out, err := uc.Execute(context.Background(), CreateProjectInput{
		Template: "COUNTER", Version: "1.0.0", Company: "Developer",
	})
	if err != nil {
		t.Fatalf("Execute(counter): %v", err)
	}
	if out.Project.Name != "Counter" || out.Project.UIFramework != entity.UIFrameworkCompose || out.Project.Template != "counter" {
		t.Errorf("counter project = %+v", out.Project)
	}
	activity := readProjectFile(t, out.ProjectPath, "src/main/kotlin/com/developer/counter/MainActivity.kt")
	if !strings.Contains(activity, "Cliques:") || !strings.Contains(activity, "Desenvolvido pela TheKingDevs") {
		t.Errorf("counter activity is not the Compose counter")
	}

	uc2, _ := newTemplateCreateUC(t)
	out, err = uc2.Execute(context.Background(), CreateProjectInput{
		Template: "weblab", Version: "1.0.0", Company: "Developer",
	})
	if err != nil {
		t.Fatalf("Execute(webLab internal): %v", err)
	}
	if out.Project.Name != "WebLab" || out.Project.Type != entity.ProjectTypeWebApp ||
		out.Project.WebMode != entity.WebContentInternal || out.Project.Template != "webLab" {
		t.Errorf("webLab project = %+v", out.Project)
	}
	if _, err := os.Stat(filepath.Join(out.ProjectPath, "src/main/assets/index.html")); err != nil {
		t.Errorf("webLab internal assets missing: %v", err)
	}

	uc3, _ := newTemplateCreateUC(t)
	out, err = uc3.Execute(context.Background(), CreateProjectInput{
		Template: "WEBLAB", Version: "1.0.0", Company: "Developer",
		WebMode: entity.WebContentExternal, WebURL: "https://example.com",
	})
	if err != nil {
		t.Fatalf("Execute(webLab external): %v", err)
	}
	if out.Project.WebMode != entity.WebContentExternal || out.Project.WebURL != "https://example.com" {
		t.Errorf("webLab external project = %+v", out.Project)
	}
	if _, err := os.Stat(filepath.Join(out.ProjectPath, "src/main/assets/index.html")); !os.IsNotExist(err) {
		t.Errorf("webLab external should not bundle internal assets")
	}
}

// An informed name always wins over the template default, and the
// plain --type starters are unchanged (no template recorded, the
// generic XML screen without notification permission).
func TestCreateTemplateInformedNameWinsAndPlainStarterUnchanged(t *testing.T) {
	uc, _ := newTemplateCreateUC(t)
	out, err := uc.Execute(context.Background(), CreateProjectInput{
		Name: "MeuApp", Template: "simple", Version: "1.0.0", Company: "Developer",
	})
	if err != nil {
		t.Fatalf("Execute(simple named): %v", err)
	}
	if out.Project.Name != "MeuApp" {
		t.Errorf("informed name lost to default: %q", out.Project.Name)
	}

	uc2, _ := newTemplateCreateUC(t)
	out, err = uc2.Execute(context.Background(), CreateProjectInput{
		Name: "PlainApp", Type: entity.ProjectTypeUIAPK, UIFramework: entity.UIFrameworkXML,
		Version: "1.0.0", Company: "Developer",
	})
	if err != nil {
		t.Fatalf("Execute(plain xml): %v", err)
	}
	if out.Project.Template != "" {
		t.Errorf("plain starter recorded a template: %q", out.Project.Template)
	}
	if manifest := readProjectFile(t, out.ProjectPath, "AndroidManifest.xml"); strings.Contains(manifest, "POST_NOTIFICATIONS") {
		t.Errorf("plain XML starter gained the notification permission")
	}
	if cfg := readProjectFile(t, out.ProjectPath, "tamk.config"); strings.Contains(cfg, `"template"`) {
		t.Errorf("plain starter config carries a template field:\n%s", cfg)
	}
}

// Invalid templates fail naming the valid ones, and a type/framework
// that conflicts with the template is an error, not an override.
func TestCreateTemplateInvalidAndConflicts(t *testing.T) {
	uc, _ := newTemplateCreateUC(t)
	_, err := uc.Execute(context.Background(), CreateProjectInput{
		Template: "bogus", Version: "1.0.0", Company: "Developer",
	})
	if err == nil || !strings.Contains(err.Error(), "simple, counter, javaLab, webLab") {
		t.Errorf("invalid template error = %v, want the valid list", err)
	}
	_, err = uc.Execute(context.Background(), CreateProjectInput{
		Template: "counter", Type: entity.ProjectTypeWebApp, Version: "1.0.0", Company: "Developer",
	})
	if err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Errorf("type conflict error = %v", err)
	}
	_, err = uc.Execute(context.Background(), CreateProjectInput{
		Template: "simple", UIFramework: entity.UIFrameworkCompose, Version: "1.0.0", Company: "Developer",
	})
	if err == nil || !strings.Contains(err.Error(), "conflicts") {
		t.Errorf("framework conflict error = %v", err)
	}
}

// A user override under TAMK_HOME/templates/ui_apk/ wins over the
// embedded simple template, same precedence as every starter.
func TestCreateTemplateSimpleOverrideWins(t *testing.T) {
	uc, cfg := newTemplateCreateUC(t)
	override := filepath.Join(cfg.TAMKHome, "templates", "ui_apk", "kotlin", "MainActivityNotify.kt.tmpl")
	if err := os.MkdirAll(filepath.Dir(override), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(override, []byte("package {{PACKAGE}}\n// override marker\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := uc.Execute(context.Background(), CreateProjectInput{
		Template: "simple", Version: "1.0.0", Company: "Developer",
	})
	if err != nil {
		t.Fatalf("Execute(simple override): %v", err)
	}
	activity := readProjectFile(t, out.ProjectPath, "src/main/kotlin/com/developer/notify/MainActivity.kt")
	if !strings.Contains(activity, "override marker") {
		t.Errorf("override did not win:\n%s", activity)
	}
}
