package filesystem

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

type TemplateRepository struct {
	cfg   *config.Config
	cache sync.Map
}

func NewTemplateRepository(cfg *config.Config) *TemplateRepository {
	return &TemplateRepository{cfg: cfg}
}

func (r *TemplateRepository) LoadTemplate(ctx context.Context, name string) (string, error) {
	return r.LoadTemplateForType(ctx, "", name)
}

func (r *TemplateRepository) LoadTemplateForType(ctx context.Context, projectType, name string) (string, error) {
	if strings.Contains(name, "..") || filepath.IsAbs(name) {
		return "", fmt.Errorf("invalid template name %q", name)
	}
	key := projectType + ":" + name
	if cached, ok := r.cache.Load(key); ok {
		if content, ok := cached.(string); ok {
			return content, nil
		}
	}

	if projectType != "" {
		dir := r.cfg.GetTemplateDir(projectType)
		path := filepath.Join(dir, name)
		if !strings.HasSuffix(path, ".tmpl") {
			path += ".tmpl"
		}
		data, err := os.ReadFile(path)
		if err == nil {
			content := string(data)
			r.cache.Store(key, content)
			return content, nil
		}
	}

	for _, tmplDir := range r.getTemplateDirCandidates() {
		path := filepath.Join(tmplDir, name)
		if !strings.HasSuffix(path, ".tmpl") {
			path += ".tmpl"
		}
		data, err := os.ReadFile(path)
		if err == nil {
			content := string(data)
			r.cache.Store(key, content)
			return content, nil
		}
	}
	return "", fmt.Errorf("template %s not found", name)
}

func (r *TemplateRepository) LoadTemplateWithFallback(ctx context.Context, name, fallbackType string) (string, error) {
	content, err := r.LoadTemplate(ctx, name)
	if err == nil {
		return content, nil
	}
	fallbackDir := r.cfg.GetTemplateDir(fallbackType)
	path := filepath.Join(fallbackDir, name)
	if !strings.HasSuffix(path, ".tmpl") {
		path += ".tmpl"
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("template %s not found in %s or %s fallback", name, name, fallbackType)
	}
	return string(data), nil
}

func (r *TemplateRepository) ApplyPlaceholders(content string, placeholders map[string]string) string {
	return r.ApplyPlaceholdersFor("", content, placeholders)
}

// ApplyPlaceholdersFor substitutes placeholders in a single pass (a value
// containing "{{OTHER}}" is never re-expanded) and escapes free-form values
// for the destination file type, so an author or URL cannot break out of a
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
	case ".kt", ".kts":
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

func (r *TemplateRepository) GetTemplateDir(ctx context.Context, projectType string) (string, error) {
	dir := r.cfg.GetTemplateDir(projectType)
	info, err := os.Stat(dir)
	if err != nil {
		return "", fmt.Errorf("template directory %s not found: %w", dir, err)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a directory", dir)
	}
	return dir, nil
}

func (r *TemplateRepository) GetMappings(ctx context.Context, projectType string, isInternal bool) ([]entity.TemplateMapping, error) {
	switch projectType {
	case "webapp":
		return r.getWebAppMappings(isInternal), nil
	case "ui_apk":
		return r.getUIAPKMappings(isInternal), nil
	case "console":
		return r.getConsoleMappings(), nil
	default:
		return nil, fmt.Errorf("unknown project type: %s", projectType)
	}
}

func (r *TemplateRepository) getWebAppMappings(internal bool) []entity.TemplateMapping {
	mappings := []entity.TemplateMapping{
		{Dest: "AndroidManifest.xml", Template: "xml/AndroidManifest.xml.tmpl"},
		{Dest: "res/values/strings.xml", Template: "xml/strings.xml.tmpl"},
		{Dest: "res/values/styles.xml", Template: "xml/styles.xml.tmpl"},
		{Dest: "res/drawable/ic_launcher.xml", Template: "xml/icon.xml.tmpl"},
		{Dest: "res/drawable/ic_launcher_round.xml", Template: "xml/icon.xml.tmpl"},
		{Dest: "res/xml/network_security_config.xml", Template: "xml/network_security_config.xml.tmpl"},
		{Dest: "res/xml/backup_rules.xml", Template: "xml/backup_rules.xml.tmpl"},
		{Dest: "res/xml/data_extraction_rules.xml", Template: "xml/data_extraction_rules.xml.tmpl"},
		{Dest: "src/main/kotlin/", Template: "kotlin/MainActivity.kt.tmpl"},
		{Dest: ".gitignore", Template: "gitignore_root.tmpl"},
	}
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
	if compose {
		return []entity.TemplateMapping{
			{Dest: "AndroidManifest.xml", Template: "xml/AndroidManifestCompose.xml.tmpl"},
			{Dest: "res/values/strings.xml", Template: "xml/strings.xml.tmpl"},
			{Dest: "res/values/styles.xml", Template: "xml/styles_compose.xml.tmpl"},
			{Dest: "res/mipmap/ic_launcher.xml", Template: "xml/icon.xml.tmpl"},
			{Dest: "res/mipmap/ic_launcher_round.xml", Template: "xml/icon.xml.tmpl"},
			{Dest: "res/xml/network_security_config.xml", Template: "xml/network_security_config.xml.tmpl"},
			{Dest: "res/xml/backup_rules.xml", Template: "xml/backup_rules.xml.tmpl"},
			{Dest: "res/xml/data_extraction_rules.xml", Template: "xml/data_extraction_rules.xml.tmpl"},
			{Dest: "src/main/kotlin/", Template: "kotlin/MainActivityCompose.kt.tmpl"},
			{Dest: ".gitignore", Template: "gitignore_root.tmpl"},
		}
	}
	return []entity.TemplateMapping{
		{Dest: "AndroidManifest.xml", Template: "xml/AndroidManifest.xml.tmpl"},
		{Dest: "res/layout/activity_main.xml", Template: "xml/activity_main.xml.tmpl"},
		{Dest: "res/values/strings.xml", Template: "xml/strings.xml.tmpl"},
		{Dest: "res/values/styles.xml", Template: "xml/styles.xml.tmpl"},
		{Dest: "res/mipmap/ic_launcher.xml", Template: "xml/icon.xml.tmpl"},
		{Dest: "res/mipmap/ic_launcher_round.xml", Template: "xml/icon.xml.tmpl"},
		{Dest: "res/xml/network_security_config.xml", Template: "xml/network_security_config.xml.tmpl"},
		{Dest: "res/xml/backup_rules.xml", Template: "xml/backup_rules.xml.tmpl"},
		{Dest: "res/xml/data_extraction_rules.xml", Template: "xml/data_extraction_rules.xml.tmpl"},
		{Dest: "src/main/kotlin/", Template: "kotlin/MainActivity.kt.tmpl"},
		{Dest: ".gitignore", Template: "gitignore_root.tmpl"},
	}
}

func (r *TemplateRepository) getConsoleMappings() []entity.TemplateMapping {
	return []entity.TemplateMapping{
		{Dest: "src/Main.kt", Template: "Main.kt.tmpl"},
	}
}

func (r *TemplateRepository) getTemplateDirCandidates() []string {
	return []string{
		r.cfg.GetTemplateDir("webapp"),
		r.cfg.GetTemplateDir("ui_apk"),
		r.cfg.GetTemplateDir("console"),
		r.cfg.GetTemplateDir("security"),
	}
}
