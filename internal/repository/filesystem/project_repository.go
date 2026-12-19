// Package filesystem implements the file-backed repositories.
package filesystem

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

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
	Template string `json:"template,omitempty"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Company  string `json:"company"`
	// LegacyAuthor is read-only compatibility: configs written before
	// the field was renamed carry "author" instead of "company". It
	// is never written back (omitempty and Save leaves it empty), so
	// the next save migrates the config to "company".
	LegacyAuthor  string                 `json:"author,omitempty"`
	PackageName   string                 `json:"package"`
	WebURL        string                 `json:"web_url,omitempty"`
	WebMode       string                 `json:"web_mode,omitempty"`
	AuthReturnURL string                 `json:"auth_return_url,omitempty"`
	IconSource    string                 `json:"icon_source,omitempty"`
	UIFramework   string                 `json:"ui_framework,omitempty"`
	MinSDK        int                    `json:"min_sdk,omitempty"`
	TargetSDK     int                    `json:"target_sdk,omitempty"`
	Security      *entity.SecurityConfig `json:"security,omitempty"`
	// LegacyIconSourceURL is read-only compatibility, like
	// LegacyAuthor: configs written before the icon origin moved
	// to local state carry "icon_source_url" duplicating web_url.
	// It is never written back (omitempty and Save leaves it
	// empty), so the next save migrates the config without it.
	LegacyIconSourceURL string `json:"icon_source_url,omitempty"`
}

func (r *ProjectRepository) Save(ctx context.Context, project *entity.Project, path string) error {
	// Never persist another engine's fields, whatever the caller set.
	project.NormalizeTypeFields()
	cfg := projectConfig{
		Type:          project.Type,
		Template:      project.Template,
		Name:          project.Name,
		Version:       project.Version,
		Company:       project.Company,
		PackageName:   project.PackageName,
		WebURL:        project.WebURL,
		WebMode:       string(project.WebMode),
		AuthReturnURL: project.AuthReturnURL,
		IconSource:    project.IconSource,
		UIFramework:   string(project.UIFramework),
		MinSDK:        project.MinSDK,
		TargetSDK:     project.TargetSDK,
	}

	// Only include security config if enabled
	if project.Security.Enabled {
		cfg.Security = &project.Security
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
		Name:          cfg.Name,
		Type:          cfg.Type,
		Template:      cfg.Template,
		Version:       cfg.Version,
		Company:       company,
		PackageName:   cfg.PackageName,
		WebURL:        cfg.WebURL,
		WebMode:       entity.WebContentMode(cfg.WebMode),
		AuthReturnURL: cfg.AuthReturnURL,
		IconSource:    cfg.IconSource,
		UIFramework:   entity.UIFramework(cfg.UIFramework),
		MinSDK:        cfg.MinSDK,
		TargetSDK:     cfg.TargetSDK,
	}
	project.LegacyIconSourceURL = cfg.LegacyIconSourceURL

	// Drop fields from another engine (older configs leaked web_url
	// into ui_apk/console projects) instead of failing the build.
	project.NormalizeTypeFields()

	// Load security config if present
	if cfg.Security != nil {
		project.Security = *cfg.Security
	}

	return project, nil
}

func (r *ProjectRepository) Exists(ctx context.Context, path string) bool {
	tamkConfigPath := filepath.Join(path, "tamk.config")
	_, err := os.Stat(tamkConfigPath)
	return err == nil
}

func (r *ProjectRepository) Delete(ctx context.Context, path string) error {
	return os.RemoveAll(path)
}
