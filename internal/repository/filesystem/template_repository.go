package filesystem

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/TheKingDevs/tamk/internal/bundled"
	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

const (
	manifestDest         = "AndroidManifest.xml"
	iconAdaptiveTemplate = "xml/icon_xml_adaptive.xml.tmpl"
)

// TemplateRepository loads project templates from exactly two places,
// in this order:
//
//  1. a user override at $TAMK_HOME/templates/<type>/<name>, when that
//     file exists;
//  2. the template embedded in the binary (internal/bundled).
//
// Nothing is read from the working directory or from an install tree:
// a cloned repository must never be able to inject code into a
// generated project by shipping a templates/ directory, and the
// binary must work when it is the only file that was installed. An
// override that exists but cannot be read is an error, not a silent
// fallback, because the user put it there on purpose.
type TemplateRepository struct {
	cfg *config.Config
}

func NewTemplateRepository(cfg *config.Config) *TemplateRepository {
	return &TemplateRepository{cfg: cfg}
}

func (r *TemplateRepository) LoadTemplateForType(ctx context.Context, projectType, name string) (string, error) {
	if !strings.HasSuffix(name, ".tmpl") && !strings.HasSuffix(name, ".png") {
		name += ".tmpl"
	}
	data, override, err := bundled.Load(r.cfg.TAMKHome, projectType, name)
	if err != nil {
		return "", err
	}
	if override != "" {
		logger.Debug(fmt.Sprintf("Using template override %s", override))
	}
	return string(data), nil
}

// ApplyPlaceholdersFor substitutes placeholders in a single pass (a value
// containing "{{OTHER}}" is never re-expanded) and escapes free-form values
// for the destination file type, so a company or URL cannot break out of a
// Kotlin/JS string, an XML attribute, or an HTML title.
func (r *TemplateRepository) ApplyPlaceholdersFor(destPath, content string, placeholders map[string]string) string {
	pairs := make([]string, 0, len(placeholders)*2)
	for key, val := range placeholders {
		pairs = append(pairs, "{{"+key+"}}", escapePlaceholder(destPath, key, val))
	}
	return strings.NewReplacer(pairs...).Replace(content)
}

func escapePlaceholder(destPath, key, val string) string {
	// Validated identifiers need no escaping and must stay literal
	// (e.g. PACKAGE in a `package` declaration).
	switch key {
	case "PACKAGE", "NAME", "VERSION", "DEV_MODE", "WEB_FILE_ACCESS", "MIN_SDK", "TARGET_SDK", "DEV_PORT", "TAMK_VERSION":
		return val
	}
	switch strings.ToLower(filepath.Ext(destPath)) {
	case ".kt", ".kts", ".java":
		r := strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "$", "\\$", "\n", "\\n", "\r", "\\r")
		return r.Replace(val)
	case ".js":
		r := strings.NewReplacer("\\", "\\\\", "'", "\\'", "\n", "\\n", "\r", "\\r", "</", "<\\/")
		return r.Replace(val)
	case ".xml":
		r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
		return r.Replace(val)
	case ".html", ".htm":
		r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;")
		return r.Replace(val)
	default:
		return val
	}
}

func (r *TemplateRepository) WriteTemplate(ctx context.Context, projectPath, destPath, content string) error {
	fullPath := config.SecurePath(projectPath, destPath)
	if fullPath == filepath.Clean(projectPath) {
		return fmt.Errorf("invalid template destination %q", destPath)
	}
	dir := filepath.Dir(fullPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("failed to create directory %s: %w", dir, err)
	}
	return os.WriteFile(fullPath, []byte(content), 0o644)
}

func (r *TemplateRepository) GetMappings(ctx context.Context, projectType string, isInternal bool) ([]entity.TemplateMapping, error) {
	return r.GetMappingsForLanguage(ctx, projectType, isInternal, entity.LanguageKotlin)
}

// GetMappingsForLanguage is GetMappings with the primary source
// language: java gets the Java starter, mixed gets the Kotlin
// starter plus a Java class it can call, kotlin the historical one.
func (r *TemplateRepository) GetMappingsForLanguage(ctx context.Context, projectType string, isInternal bool, language entity.Language) ([]entity.TemplateMapping, error) {
	switch projectType {
	case "webapp":
		return r.getWebAppMappings(isInternal), nil
	case "ui_apk":
		return r.getUIAPKMappingsForLanguage(isInternal, language), nil
	case "console":
		return r.getConsoleMappingsForLanguage(language), nil
	default:
		return nil, fmt.Errorf("unknown project type: %s", projectType)
	}
}

// GetNamedTemplateMappings resolves a named template to its file
// mappings. counter and webLab are the Compose counter and the
// WebApp starter under a name, so they reuse those mappings whole;
// simple is the notification variant of the XML starter (its own
// manifest, layout, strings and activity, same bell icon set), so
// creating a plain --type ui_apk XML project keeps generating the
// plain starter and existing projects are untouched.
func (r *TemplateRepository) GetNamedTemplateMappings(ctx context.Context, template string, isInternal bool) ([]entity.TemplateMapping, error) {
	tmpl, ok := entity.LookupNamedTemplate(template)
	if !ok {
		return nil, fmt.Errorf("unknown template %q: use %s", template, entity.NamedTemplateNames())
	}
	switch tmpl.Name {
	case "simple":
		return r.getNotifyMappings(), nil
	case "tasker":
		return r.getTaskerMappings(), nil
	case "counter":
		return r.getUIAPKMappings(true), nil
	case "webLab":
		return r.getWebAppMappings(isInternal), nil
	default:
		return nil, fmt.Errorf("unknown template %q: use %s", template, entity.NamedTemplateNames())
	}
}

// getNotifyMappings is the simple template: the notification lab.
// Its own manifest (POST_NOTIFICATIONS + action receiver), layout,
// strings, light/dark theme (styles/colors/attrs + surface
// drawables) and two Kotlin files (activity + receiver); the
// launcher icon set and backup/network rules are the XML starter's.
// The extra drawable is the white bell used as the notification
// small icon (Android tints small icons, so it must be a
// silhouette, not the launcher artwork). Every file resolves
// through the same embed/override precedence as the plain
// starters, under templates/ui_apk/.
func (r *TemplateRepository) getNotifyMappings() []entity.TemplateMapping {
	return append([]entity.TemplateMapping{
		{Dest: manifestDest, Template: "xml/AndroidManifestNotify.xml.tmpl"},
		{Dest: "res/layout/activity_main.xml", Template: "xml/activity_main_notify.xml.tmpl"},
		{Dest: "res/values/strings.xml", Template: "xml/strings_notify.xml.tmpl"},
		{Dest: "res/values/styles.xml", Template: "xml/styles_notify.xml.tmpl"},
		{Dest: "res/values/colors.xml", Template: "xml/colors_notify.xml.tmpl"},
		{Dest: "res/values-night/colors.xml", Template: "xml/colors_notify_night.xml.tmpl"},
		{Dest: "res/values/attrs.xml", Template: "xml/attrs_notify.xml.tmpl"},
		{Dest: "res/drawable/ic_launcher_background.xml", Template: "xml/icon_xml_background.xml.tmpl"},
		{Dest: "res/drawable/ic_notification.xml", Template: "xml/ic_notification.xml.tmpl"},
		{Dest: "res/drawable/card_surface.xml", Template: "xml/card_surface_notify.xml.tmpl"},
		{Dest: "res/drawable/surface_icon.xml", Template: "xml/surface_icon_notify.xml.tmpl"},
		{Dest: "res/drawable/button_primary.xml", Template: "xml/button_primary_notify.xml.tmpl"},
		{Dest: "res/drawable/button_secondary.xml", Template: "xml/button_secondary_notify.xml.tmpl"},
		{Dest: "res/drawable/input_surface.xml", Template: "xml/input_surface_notify.xml.tmpl"},
		{Dest: "res/mipmap-anydpi-v26/ic_launcher.xml", Template: iconAdaptiveTemplate},
		{Dest: "res/mipmap-anydpi-v26/ic_launcher_round.xml", Template: iconAdaptiveTemplate},
		{Dest: "res/xml/network_security_config.xml", Template: "xml/network_security_config.xml.tmpl"},
		{Dest: "res/xml/backup_rules.xml", Template: "xml/backup_rules.xml.tmpl"},
		{Dest: "res/xml/data_extraction_rules.xml", Template: "xml/data_extraction_rules.xml.tmpl"},
		{Dest: "src/main/kotlin/", Template: "kotlin/MainActivityNotify.kt.tmpl"},
		{Dest: "src/main/kotlin/NotificationActionReceiver.kt", Template: "kotlin/NotificationActionReceiver.kt.tmpl"},
		{Dest: ".gitignore", Template: "gitignore_root.tmpl"},
	}, iconMappings("xml")...)
}

// getTaskerMappings is the tasker template: the Tasker task inbox
// in Java (activity, adapter, model, store, JVM test) with its
// own true-black dark theme, orange accent and clipboard/clock
// launcher icon.
func (r *TemplateRepository) getTaskerMappings() []entity.TemplateMapping {
	return append([]entity.TemplateMapping{
		{Dest: manifestDest, Template: "xml/AndroidManifestJava.xml.tmpl"},
		{Dest: "res/layout/activity_main.xml", Template: "xml/activity_main_tasker.xml.tmpl"},
		{Dest: "res/layout/item_task.xml", Template: "xml/item_task.xml.tmpl"},
		{Dest: "res/layout/dialog_add_task.xml", Template: "xml/dialog_add_task.xml.tmpl"},
		{Dest: "res/values/strings.xml", Template: "xml/strings_tasker.xml.tmpl"},
		{Dest: "res/values/styles.xml", Template: "xml/styles_tasker.xml.tmpl"},
		{Dest: "res/values/colors.xml", Template: "xml/colors_tasker.xml.tmpl"},
		{Dest: "res/values-night/colors.xml", Template: "xml/colors_tasker_night.xml.tmpl"},
		{Dest: "res/values/attrs.xml", Template: "xml/attrs_notify.xml.tmpl"},
		{Dest: "res/drawable/ic_launcher_background.xml", Template: "xml/icon_tasker_background.xml.tmpl"},
		{Dest: "res/drawable/ic_tasker_mark.xml", Template: "xml/ic_tasker_mark.xml.tmpl"},
		{Dest: "res/drawable/pill_surface.xml", Template: "xml/pill_surface.xml.tmpl"},
		{Dest: "res/drawable/undo_surface.xml", Template: "xml/undo_surface.xml.tmpl"},
		{Dest: "res/drawable/segment_selected.xml", Template: "xml/segment_selected.xml.tmpl"},
		{Dest: "res/drawable/ic_task_folder.xml", Template: "xml/ic_task_folder.xml.tmpl"},
		{Dest: "res/drawable/ic_task_briefcase.xml", Template: "xml/ic_task_briefcase.xml.tmpl"},
		{Dest: "res/drawable/ic_task_heart.xml", Template: "xml/ic_task_heart.xml.tmpl"},
		{Dest: "res/drawable/ic_task_book.xml", Template: "xml/ic_task_book.xml.tmpl"},
		{Dest: "res/drawable/ic_task_gift.xml", Template: "xml/ic_task_gift.xml.tmpl"},
		{Dest: "res/drawable/ic_task_cart.xml", Template: "xml/ic_task_cart.xml.tmpl"},
		{Dest: "res/drawable/ic_task_plane.xml", Template: "xml/ic_task_plane.xml.tmpl"},
		{Dest: "res/drawable/ic_task_code.xml", Template: "xml/ic_task_code.xml.tmpl"},
		{Dest: "res/drawable/ic_task_music.xml", Template: "xml/ic_task_music.xml.tmpl"},
		{Dest: "res/drawable/ic_task_leaf.xml", Template: "xml/ic_task_leaf.xml.tmpl"},
		{Dest: "res/drawable/ic_task_star.xml", Template: "xml/ic_task_star.xml.tmpl"},
		{Dest: "res/drawable/ic_task_phone.xml", Template: "xml/ic_task_phone.xml.tmpl"},
		{Dest: "res/drawable/ic_task_wallet.xml", Template: "xml/ic_task_wallet.xml.tmpl"},
		{Dest: "res/drawable/ic_task_home.xml", Template: "xml/ic_task_home.xml.tmpl"},
		{Dest: "res/drawable/ic_task_check.xml", Template: "xml/ic_task_check.xml.tmpl"},
		{Dest: "res/mipmap-anydpi-v26/ic_launcher.xml", Template: "xml/icon_tasker_adaptive.xml.tmpl"},
		{Dest: "res/mipmap-anydpi-v26/ic_launcher_round.xml", Template: "xml/icon_tasker_adaptive.xml.tmpl"},
		{Dest: "res/xml/network_security_config.xml", Template: "xml/network_security_config.xml.tmpl"},
		{Dest: "res/xml/backup_rules.xml", Template: "xml/backup_rules.xml.tmpl"},
		{Dest: "res/xml/data_extraction_rules.xml", Template: "xml/data_extraction_rules.xml.tmpl"},
		{Dest: "src/main/java/", Template: "java/MainActivity.java.tmpl"},
		{Dest: "src/main/java/Task.java", Template: "java/Task.java.tmpl"},
		{Dest: "src/main/java/TaskStore.java", Template: "java/TaskStore.java.tmpl"},
		{Dest: "src/main/java/TaskAdapter.java", Template: "java/TaskAdapter.java.tmpl"},
		{Dest: "src/test/java/TaskStoreTest.java", Template: "java/TaskStoreTest.java.tmpl"},
		{Dest: ".gitignore", Template: "gitignore_root.tmpl"},
	}, iconMappings("tasker")...)
}

func (r *TemplateRepository) getWebAppMappings(internal bool) []entity.TemplateMapping {
	mappings := []entity.TemplateMapping{
		{Dest: manifestDest, Template: "xml/AndroidManifest.xml.tmpl"},
		{Dest: "res/values/strings.xml", Template: "xml/strings.xml.tmpl"},
		{Dest: "res/values/styles.xml", Template: "xml/styles.xml.tmpl"},
		{Dest: "res/drawable/ic_launcher_background.xml", Template: "xml/icon_webapp_background.xml.tmpl"},
		{Dest: "res/mipmap-anydpi-v26/ic_launcher.xml", Template: "xml/icon_webapp_adaptive.xml.tmpl"},
		{Dest: "res/mipmap-anydpi-v26/ic_launcher_round.xml", Template: "xml/icon_webapp_adaptive.xml.tmpl"},
		{Dest: "res/xml/network_security_config.xml", Template: "xml/network_security_config.xml.tmpl"},
		{Dest: "res/xml/backup_rules.xml", Template: "xml/backup_rules.xml.tmpl"},
		{Dest: "res/xml/data_extraction_rules.xml", Template: "xml/data_extraction_rules.xml.tmpl"},
		{Dest: "src/main/kotlin/", Template: "kotlin/MainActivity.kt.tmpl"},
		{Dest: ".gitignore", Template: "gitignore_root.tmpl"},
	}
	mappings = append(mappings, iconMappings("webapp")...)
	if internal {
		mappings = append(mappings,
			entity.TemplateMapping{Dest: "src/main/assets/index.html", Template: "index.html.tmpl", Internal: true},
			entity.TemplateMapping{Dest: "src/main/assets/css/styles.css", Template: "css/styles.css.tmpl", Internal: true},
			entity.TemplateMapping{Dest: "src/main/assets/js/app.js", Template: "js/app.js.tmpl", Internal: true},
			entity.TemplateMapping{Dest: "src/main/assets/.gitignore", Template: "gitignore_assets.tmpl", Internal: true},
		)
	}
	return mappings
}

func (r *TemplateRepository) getUIAPKMappings(compose bool) []entity.TemplateMapping {
	return r.getUIAPKMappingsForLanguage(compose, entity.LanguageKotlin)
}

func (r *TemplateRepository) getUIAPKMappingsForLanguage(compose bool, language entity.Language) []entity.TemplateMapping {
	if !compose && language == entity.LanguageJava {
		return append([]entity.TemplateMapping{
			{Dest: manifestDest, Template: "xml/AndroidManifestJava.xml.tmpl"},
			{Dest: "res/layout/activity_main.xml", Template: "xml/activity_main_java_plain.xml.tmpl"},
			{Dest: "res/values/strings.xml", Template: "xml/strings_java.xml.tmpl"},
			{Dest: "res/values/styles.xml", Template: "xml/styles_notify.xml.tmpl"},
			{Dest: "res/values/colors.xml", Template: "xml/colors_notify.xml.tmpl"},
			{Dest: "res/values-night/colors.xml", Template: "xml/colors_notify_night.xml.tmpl"},
			{Dest: "res/values/attrs.xml", Template: "xml/attrs_notify.xml.tmpl"},
			{Dest: "res/drawable/ic_launcher_background.xml", Template: "xml/icon_xml_background.xml.tmpl"},
			{Dest: "res/mipmap-anydpi-v26/ic_launcher.xml", Template: iconAdaptiveTemplate},
			{Dest: "res/mipmap-anydpi-v26/ic_launcher_round.xml", Template: iconAdaptiveTemplate},
			{Dest: "res/xml/network_security_config.xml", Template: "xml/network_security_config.xml.tmpl"},
			{Dest: "res/xml/backup_rules.xml", Template: "xml/backup_rules.xml.tmpl"},
			{Dest: "res/xml/data_extraction_rules.xml", Template: "xml/data_extraction_rules.xml.tmpl"},
			{Dest: "src/main/java/", Template: "java/MainActivityPlain.java.tmpl"},
			{Dest: ".gitignore", Template: "gitignore_root.tmpl"},
		}, iconMappings("xml")...)
	}
	if compose {
		return mixedUIMappings(append([]entity.TemplateMapping{
			{Dest: manifestDest, Template: "xml/AndroidManifestCompose.xml.tmpl"},
			{Dest: "res/values/strings.xml", Template: "xml/strings.xml.tmpl"},
			{Dest: "res/values/styles.xml", Template: "xml/styles_compose.xml.tmpl"},
			{Dest: "res/drawable/ic_launcher_background.xml", Template: "xml/icon_compose_background.xml.tmpl"},
			{Dest: "res/mipmap-anydpi-v26/ic_launcher.xml", Template: "xml/icon_compose_adaptive.xml.tmpl"},
			{Dest: "res/mipmap-anydpi-v26/ic_launcher_round.xml", Template: "xml/icon_compose_adaptive.xml.tmpl"},
			{Dest: "res/xml/network_security_config.xml", Template: "xml/network_security_config.xml.tmpl"},
			{Dest: "res/xml/backup_rules.xml", Template: "xml/backup_rules.xml.tmpl"},
			{Dest: "res/xml/data_extraction_rules.xml", Template: "xml/data_extraction_rules.xml.tmpl"},
			{Dest: "src/main/kotlin/", Template: "kotlin/MainActivityCompose.kt.tmpl"},
			{Dest: ".gitignore", Template: "gitignore_root.tmpl"},
		}, iconMappings("compose")...), language)
	}
	return mixedUIMappings(append([]entity.TemplateMapping{
		{Dest: manifestDest, Template: "xml/AndroidManifest.xml.tmpl"},
		{Dest: "res/layout/activity_main.xml", Template: "xml/activity_main.xml.tmpl"},
		{Dest: "res/values/strings.xml", Template: "xml/strings.xml.tmpl"},
		{Dest: "res/values/styles.xml", Template: "xml/styles.xml.tmpl"},
		{Dest: "res/drawable/ic_launcher_background.xml", Template: "xml/icon_xml_background.xml.tmpl"},
		{Dest: "res/mipmap-anydpi-v26/ic_launcher.xml", Template: iconAdaptiveTemplate},
		{Dest: "res/mipmap-anydpi-v26/ic_launcher_round.xml", Template: iconAdaptiveTemplate},
		{Dest: "res/xml/network_security_config.xml", Template: "xml/network_security_config.xml.tmpl"},
		{Dest: "res/xml/backup_rules.xml", Template: "xml/backup_rules.xml.tmpl"},
		{Dest: "res/xml/data_extraction_rules.xml", Template: "xml/data_extraction_rules.xml.tmpl"},
		{Dest: "src/main/kotlin/", Template: "kotlin/MainActivity.kt.tmpl"},
		{Dest: ".gitignore", Template: "gitignore_root.tmpl"},
	}, iconMappings("xml")...), language)
}

// mixedUIMappings adds the Java sample class to a Kotlin starter.
func mixedUIMappings(mappings []entity.TemplateMapping, language entity.Language) []entity.TemplateMapping {
	if language == entity.LanguageMixed {
		mappings = append(mappings, entity.TemplateMapping{
			Dest: "src/main/java/AppInfo.java", Template: "java/AppInfo.java.tmpl",
		})
	}
	return mappings
}

// iconMappings returns the launcher icon files for one template kind:
// the adaptive-icon foreground PNG at every density (108dp canvas,
// artwork inside the safe zone) and the pre-API 26 fallback mipmaps
// (square and round). The artwork ships embedded in the binary; a
// user override under $TAMK_HOME/templates/<type>/icons/<kind>/ wins
// through the same precedence as every other template.
func iconMappings(kind string) []entity.TemplateMapping {
	densities := []string{"mdpi", "hdpi", "xhdpi", "xxhdpi", "xxxhdpi"}
	mappings := make([]entity.TemplateMapping, 0, len(densities)*3)
	for _, dpi := range densities {
		mappings = append(mappings,
			entity.TemplateMapping{
				Dest:     "res/drawable-" + dpi + "/ic_launcher_foreground.png",
				Template: "icons/" + kind + "/foreground-" + dpi + ".png",
				Binary:   true,
			},
			entity.TemplateMapping{
				Dest:     "res/mipmap-" + dpi + "/ic_launcher.png",
				Template: "icons/" + kind + "/launcher-" + dpi + ".png",
				Binary:   true,
			},
			entity.TemplateMapping{
				Dest:     "res/mipmap-" + dpi + "/ic_launcher_round.png",
				Template: "icons/" + kind + "/launcher-round-" + dpi + ".png",
				Binary:   true,
			},
		)
	}
	return mappings
}

func (r *TemplateRepository) getConsoleMappingsForLanguage(language entity.Language) []entity.TemplateMapping {
	switch language {
	case entity.LanguageJava:
		return []entity.TemplateMapping{{Dest: "src/Main.java", Template: "java/Main.java.tmpl"}}
	case entity.LanguageMixed:
		return []entity.TemplateMapping{
			{Dest: "src/Main.kt", Template: "MainMixed.kt.tmpl"},
			{Dest: "src/Helper.java", Template: "java/Helper.java.tmpl"},
		}
	default:
		return []entity.TemplateMapping{{Dest: "src/Main.kt", Template: "Main.kt.tmpl"}}
	}
}
