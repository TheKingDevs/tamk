package repository

import (
	"context"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
)

// TemplateRepository is the port for project templates. Templates are
// embedded in the binary; the only filesystem source is an explicit
// user override under TAMK_HOME (see the filesystem implementation
// for the precedence). There is deliberately no template-directory
// lookup: no caller may depend on templates existing on disk.
type TemplateRepository interface {
	LoadTemplateForType(ctx context.Context, projectType, name string) (string, error)
	ApplyPlaceholdersFor(destPath, content string, placeholders map[string]string) string
	WriteTemplate(ctx context.Context, projectPath, destPath, content string) error
	GetMappings(ctx context.Context, projectType string, isInternal bool) ([]entity.TemplateMapping, error)
	// GetMappingsForLanguage is GetMappings with the primary source
	// language (kotlin, java or mixed) selecting the starter.
	GetMappingsForLanguage(ctx context.Context, projectType string, isInternal bool, language entity.Language) ([]entity.TemplateMapping, error)
	// GetNamedTemplateMappings returns the file mappings for a named
	// template (entity.NamedTemplates). isInternal only matters for
	// webLab (internal assets vs external URL). Templates that reuse
	// a plain starter (counter, webLab) return that starter's
	// mappings; simple returns the notification variant of the XML
	// starter.
	GetNamedTemplateMappings(ctx context.Context, template string, isInternal bool) ([]entity.TemplateMapping, error)
}
