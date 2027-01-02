// Package filesystem implements the file-backed repositories.
package filesystem

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/domain/valueobject"
)

type ProjectRepository struct{}

func NewProjectRepository() *ProjectRepository {
	return &ProjectRepository{}
}

type projectConfig struct {
	Type entity.ProjectType `json:"type"`
	// Template records the named template the project came from
	// ("simple", "counter", "webLab"); omitted for --type creations
	// and older projects.
	Template    string `json:"template,omitempty"`
	Language    string `json:"language,omitempty"`
	Name        string `json:"name"`
	Version     string `json:"version"`
	VersionCode int    `json:"version_code,omitempty"`
	Company     string `json:"company"`
	// LegacyAuthor is read-only compatibility: configs written before
	// the field was renamed carry "author" instead of "company". It
	// is never written back (omitempty and Save leaves it empty), so
	// the next save migrates the config to "company".
	LegacyAuthor   string                         `json:"author,omitempty"`
	PackageName    string                         `json:"package"`
	WebURL         string                         `json:"web_url,omitempty"`
	WebMode        string                         `json:"web_mode,omitempty"`
	AuthReturnURL  string                         `json:"auth_return_url,omitempty"`
	IconSource     string                         `json:"icon_source,omitempty"`
	UIFramework    string                         `json:"ui_framework,omitempty"`
	MinSDK         int                            `json:"min_sdk,omitempty"`
	TargetSDK      int                            `json:"target_sdk,omitempty"`
	Dependencies   []string                       `json:"dependencies,omitempty"`
	Profiles       map[string]entity.BuildProfile `json:"profiles,omitempty"`
	Capabilities   []entity.WebCapability         `json:"capabilities,omitempty"`
	OTA            *entity.OTAConfig              `json:"ota,omitempty"`
	TemplateOrigin *entity.TemplateOrigin         `json:"template_origin,omitempty"`
	// LegacyIconSourceURL is read-only compatibility, like
	// LegacyAuthor: configs written before the icon origin moved
	// to local state carry "icon_source_url" duplicating web_url.
	// It is never written back (omitempty and Save leaves it
	// empty), so the next save migrates the config without it.
	LegacyIconSourceURL string `json:"icon_source_url,omitempty"`
	// LegacySecurity and LegacyDebugPassword are read-only
	// compatibility, like LegacyAuthor: old samples documented a
	// "security" block and a "debug_password" key that no consumer
	// ever read. They load ignored (any JSON shape) and are never
	// written back, so the next save drops them. Every other
	// unknown top-level field is refused by name on load instead
	// of being silently ignored.
	LegacySecurity      json.RawMessage `json:"security,omitempty"`
	LegacyDebugPassword json.RawMessage `json:"debug_password,omitempty"`
}

// rejectUnknownConfigFields refuses a top-level tamk.config field
// that projectConfig does not declare (legacy fields included in
// the struct count as declared): a typo'd key must fail loudly
// naming the field instead of being silently ignored while the
// user believes it took effect. The first unknown field in
// alphabetical order is named, so the error is deterministic.
func rejectUnknownConfigFields(data []byte) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		// Not a JSON object: the struct decode below reports the
		// real parse error.
		return nil
	}
	known := map[string]bool{}
	structType := reflect.TypeOf(projectConfig{})
	for i := 0; i < structType.NumField(); i++ {
		name, _, _ := strings.Cut(structType.Field(i).Tag.Get("json"), ",")
		if name != "" && name != "-" {
			known[name] = true
		}
	}
	var unknown []string
	for name := range fields {
		if !known[name] {
			unknown = append(unknown, name)
		}
	}
	if len(unknown) == 0 {
		return nil
	}
	sort.Strings(unknown)
	return fmt.Errorf("unknown field %q in tamk.config: remove it, or check it for a typo", unknown[0])
}

func (r *ProjectRepository) Save(ctx context.Context, project *entity.Project, path string) error {
	// Never persist another engine's fields, whatever the caller set.
	project.NormalizeTypeFields()
	cfg := projectConfig{
		Type:           project.Type,
		Template:       project.Template,
		Language:       string(project.Language),
		Name:           project.Name,
		Version:        project.Version,
		VersionCode:    project.VersionCode,
		Company:        project.Company,
		PackageName:    project.PackageName,
		WebURL:         project.WebURL,
		WebMode:        string(project.WebMode),
		AuthReturnURL:  project.AuthReturnURL,
		IconSource:     project.IconSource,
		UIFramework:    string(project.UIFramework),
		MinSDK:         project.MinSDK,
		TargetSDK:      project.TargetSDK,
		Dependencies:   project.Dependencies,
		Profiles:       project.Profiles,
		Capabilities:   project.Capabilities,
		OTA:            project.OTA,
		TemplateOrigin: project.TemplateOrigin,
	}

	tamkConfigPath := filepath.Join(path, "tamk.config")

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("failed to marshal config: %w", err)
	}

	return os.WriteFile(tamkConfigPath, data, 0o644)
}

func (r *ProjectRepository) Load(ctx context.Context, path string) (*entity.Project, error) {
	tamkConfigPath := filepath.Join(path, "tamk.config")
	data, err := os.ReadFile(tamkConfigPath)
	if err != nil {
		return nil, fmt.Errorf("failed to read %s: %w", tamkConfigPath, err)
	}

	if err := rejectUnknownConfigFields(data); err != nil {
		return nil, err
	}

	var cfg projectConfig
	if err := json.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf("failed to parse config: %w", err)
	}

	// A cloned project's tamk.config is untrusted input: name and package
	// become file paths and generated Kotlin, so validate before use.
	if _, err := valueobject.NewProjectName(cfg.Name); err != nil {
		return nil, fmt.Errorf("invalid project config: %w", err)
	}
	if _, err := valueobject.NewPackageName(cfg.PackageName); err != nil {
		return nil, fmt.Errorf("invalid project config: %w", err)
	}
	if cfg.Version != "" {
		if _, err := valueobject.ParseVersion(cfg.Version); err != nil {
			return nil, fmt.Errorf("invalid project config: %w", err)
		}
	}

	company := cfg.Company
	if company == "" {
		company = cfg.LegacyAuthor
	}
	project := &entity.Project{
		Name:           cfg.Name,
		Type:           cfg.Type,
		Template:       cfg.Template,
		Language:       entity.Language(cfg.Language),
		Version:        cfg.Version,
		VersionCode:    cfg.VersionCode,
		Company:        company,
		PackageName:    cfg.PackageName,
		WebURL:         cfg.WebURL,
		WebMode:        entity.WebContentMode(cfg.WebMode),
		AuthReturnURL:  cfg.AuthReturnURL,
		IconSource:     cfg.IconSource,
		UIFramework:    entity.UIFramework(cfg.UIFramework),
		MinSDK:         cfg.MinSDK,
		TargetSDK:      cfg.TargetSDK,
		Dependencies:   cfg.Dependencies,
		Profiles:       cfg.Profiles,
		Capabilities:   cfg.Capabilities,
		OTA:            cfg.OTA,
		TemplateOrigin: cfg.TemplateOrigin,
	}
	project.LegacyIconSourceURL = cfg.LegacyIconSourceURL

	if err := entity.ValidateDependencies(project.Dependencies); err != nil {
		return nil, fmt.Errorf("invalid project config: %w", err)
	}
	if err := entity.ValidateCapabilities(project.Capabilities); err != nil {
		return nil, fmt.Errorf("invalid project config: %w", err)
	}
	if err := project.ValidateCapabilityScope(); err != nil {
		return nil, fmt.Errorf("invalid project config: %w", err)
	}
	if err := project.OTA.Validate(); err != nil {
		return nil, fmt.Errorf("invalid project config: %w", err)
	}
	for _, name := range project.SortedProfileNames() {
		if _, err := project.ResolveBuildProfile(name, false); err != nil {
			return nil, fmt.Errorf("invalid project config: %w", err)
		}
	}
	// Drop fields from another engine (older configs leaked web_url
	// into ui_apk/console projects) instead of failing the build.
	project.NormalizeTypeFields()

	return project, nil
}

func (r *ProjectRepository) Exists(ctx context.Context, path string) bool {
	tamkConfigPath := filepath.Join(path, "tamk.config")
	_, err := os.Stat(tamkConfigPath)
	return err == nil
}
