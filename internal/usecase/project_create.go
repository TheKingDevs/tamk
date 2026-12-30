// Package usecase contains the application use cases.
package usecase

import (
	"context"
	"fmt"
	"image"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/TheKingDevs/tamk/internal/config"
	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/internal/domain/repository"
	"github.com/TheKingDevs/tamk/internal/domain/valueobject"
	"github.com/TheKingDevs/tamk/internal/tools"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

type CreateProjectUseCase struct {
	cfg      *config.Config
	projRepo repository.ProjectRepository
	tmplRepo repository.TemplateRepository
}

func NewCreateProjectUseCase(
	cfg *config.Config,
	projRepo repository.ProjectRepository,
	tmplRepo repository.TemplateRepository,
) *CreateProjectUseCase {
	return &CreateProjectUseCase{
		cfg:      cfg,
		projRepo: projRepo,
		tmplRepo: tmplRepo,
	}
}

type CreateProjectInput struct {
	Name string
	// Template is a named template ("simple", "counter", "webLab";
	// case-insensitive). It implies Type (and UIFramework for
	// ui_apk) and supplies DefaultName when Name is empty; an
	// informed Name always wins. Type/UIFramework may be left empty
	// with a template, but a value that conflicts with the template
	// is an error, never silently overridden.
	Template string
	Type     entity.ProjectType
	// Language is the primary source language: kotlin (default),
	// java or mixed. A named template implies its language; a
	// conflicting value is an error. Compose and WebApp runtimes
	// are Kotlin, so java there means mixed (Kotlin runtime plus
	// Java sources) and is recorded as such.
	Language entity.Language
	Version  string
	Company  string
	Password string
	WebURL   string
	WebMode  entity.WebContentMode
	// AuthReturnURL is the sign-in return deep/app link for an
	// external WebApp (see auth_return.go). Empty means none.
	AuthReturnURL string
	UIFramework   entity.UIFramework
	// IconImage, when set, replaces the template launcher artwork
	// with a generated adaptive icon set (local file or site
	// favicon). Console projects have no launcher and reject it.
	IconImage image.Image
	// IconSource is the recorded launcher icon origin for an
	// external WebApp: "site", "local" or "default" (see
	// entity.Project). A "site" choice is recorded even when the
	// fetch fell back to the default artwork, so the first build
	// retries once against the configured web_url.
	IconSource string
}

// PreflightKeystore resolves keytool before any question, password
// prompt or directory creation. Android/WebApp projects generate a
// keystore, and discovering a missing JDK only after the whole wizard
// (the Termux failure this fixes) wastes the user's answers and left
// a partial project behind.
func (uc *CreateProjectUseCase) PreflightKeystore() (string, error) {
	return tools.ResolveKeytool(uc.cfg.ToolsDir)
}

type CreateProjectOutput struct {
	ProjectPath string
	Project     *entity.Project
}

func (uc *CreateProjectUseCase) Execute(ctx context.Context, input CreateProjectInput) (*CreateProjectOutput, error) {
	// Resolve the named template first, at this single entry point,
	// so flags and wizard generate the same project from the same
	// choice: canonical spelling, implied type/framework and the
	// default name all come from the catalog here.
	if input.Template != "" {
		tmpl, ok := entity.LookupNamedTemplate(input.Template)
		if !ok {
			return nil, fmt.Errorf("unknown template %q: use %s (see 'tamk templates')", input.Template, entity.NamedTemplateNames())
		}
		if input.Type != "" && input.Type != tmpl.Type {
			return nil, fmt.Errorf("template %s creates a %s project; type %s conflicts (drop the type or pick another template)", tmpl.Name, tmpl.Type, input.Type)
		}
		if input.UIFramework != "" && input.UIFramework != tmpl.Framework {
			return nil, fmt.Errorf("template %s uses the %s framework; framework %s conflicts", tmpl.Name, tmpl.Framework, input.UIFramework)
		}
		if input.Language != "" && input.Language != tmpl.EffectiveLanguage() {
			return nil, fmt.Errorf("template %s is a %s project; language %s conflicts (drop the language or pick another template)", tmpl.Name, tmpl.EffectiveLanguage(), input.Language)
		}
		input.Language = tmpl.EffectiveLanguage()
		input.Template = tmpl.Name
		input.Type = tmpl.Type
		input.UIFramework = tmpl.Framework
		if strings.TrimSpace(input.Name) == "" {
			input.Name = tmpl.DefaultName
		}
	}
	switch input.UIFramework {
	case "", entity.UIFrameworkXML, entity.UIFrameworkCompose:
	default:
		return nil, fmt.Errorf("unsupported UI framework %q: use xml or compose", input.UIFramework)
	}
	switch input.Language {
	case "", entity.LanguageKotlin, entity.LanguageJava, entity.LanguageMixed:
	default:
		return nil, fmt.Errorf("unsupported language %q: use kotlin, java or mixed", input.Language)
	}
	if input.Language == "" {
		input.Language = entity.LanguageKotlin
	}
	if input.Language == entity.LanguageJava && (input.Type == entity.ProjectTypeWebApp || input.UIFramework == entity.UIFrameworkCompose) {
		// The WebApp runtime and Compose are Kotlin; Java sources
		// compile alongside, which is exactly mixed.
		input.Language = entity.LanguageMixed
	}
	if input.UIFramework == entity.UIFrameworkCompose && input.Type != entity.ProjectTypeUIAPK {
		return nil, fmt.Errorf("the compose framework is only available for ui_apk projects")
	}
	if input.IconImage != nil {
		if input.Type == entity.ProjectTypeConsole {
			return nil, fmt.Errorf("console projects have no launcher icon")
		}
		if err := checkIconSize(input.IconImage); err != nil {
			return nil, err
		}
	}
	// Fields from another engine are dropped, not persisted: a
	// ui_apk/console project never carries web_url/web_mode, and a
	// webapp/console project never carries ui_framework.
	switch input.IconSource {
	case "", entity.IconSourceSite, entity.IconSourceLocal, entity.IconSourceDefault:
	default:
		return nil, fmt.Errorf("unsupported icon source %q: use site, local or default", input.IconSource)
	}
	if input.IconSource != "" && (input.Type != entity.ProjectTypeWebApp || input.WebMode != entity.WebContentExternal) {
		return nil, fmt.Errorf("a recorded icon source is only available for external webapp projects")
	}
	switch input.Type {
	case entity.ProjectTypeWebApp:
		input.UIFramework = ""
		if input.WebMode == "" {
			input.WebMode = entity.WebContentInternal
		}
	case entity.ProjectTypeUIAPK, entity.ProjectTypeConsole:
		input.WebURL = ""
		input.WebMode = ""
		input.AuthReturnURL = ""
		input.IconSource = ""
		if input.Type == entity.ProjectTypeConsole {
			input.UIFramework = ""
		}
	}
	// Validate every free-form input at this single entry point. The name
	// becomes a directory, name/company/version/URL are embedded in
	// generated Kotlin/XML/JS, and the company lands in the keystore DN.
	if _, err := valueobject.NewProjectName(input.Name); err != nil {
		return nil, err
	}
	if input.Version == "" {
		input.Version = "1.0.0"
	}
	if _, err := valueobject.ParseVersion(input.Version); err != nil {
		return nil, err
	}
	input.Company = strings.TrimSpace(input.Company)
	if input.Company == "" {
		input.Company = "TAMK"
	}
	if len(input.Company) > 100 || strings.ContainsFunc(input.Company, unicode.IsControl) {
		return nil, fmt.Errorf("invalid company: at most 100 characters, no control characters")
	}
	if input.AuthReturnURL != "" {
		if input.Type != entity.ProjectTypeWebApp || input.WebMode != entity.WebContentExternal {
			return nil, fmt.Errorf("auth_return_url is only available for external webapp projects (--type webapp --web-mode external)")
		}
		normalized, err := ValidateAuthReturnURL(input.AuthReturnURL)
		if err != nil {
			return nil, err
		}
		input.AuthReturnURL = normalized
	}
	if input.Type == entity.ProjectTypeWebApp && input.WebMode == entity.WebContentExternal && input.WebURL == "" {
		return nil, fmt.Errorf("external webapp projects require a web URL (--url https://example.com, or web_url in tamk.config)")
	}
	if input.Password != "" && input.Type != entity.ProjectTypeConsole && len(input.Password) < 6 {
		return nil, fmt.Errorf("keystore password too short (minimum 6 characters)")
	}
	if input.WebURL != "" && !strings.HasPrefix(input.WebURL, "file://") {
		u, err := url.Parse(input.WebURL)
		if err != nil || (u.Scheme != schemeHTTP && u.Scheme != schemeHTTPS) || u.Host == "" {
			return nil, fmt.Errorf("invalid web URL %q: must be an http(s) URL", input.WebURL)
		}
	}

	// Keystore preflight first: no directory, template or password
	// work happens when the JDK that must sign the project is absent.
	if input.Password != "" && input.Type != entity.ProjectTypeConsole {
		if _, err := uc.PreflightKeystore(); err != nil {
			return nil, err
		}
	}

	projectPath := uc.cfg.GetProjectDir(input.Name)

	if uc.projRepo.Exists(ctx, projectPath) {
		return nil, fmt.Errorf("project '%s' already exists at %s", input.Name, projectPath)
	}
	if info, err := os.Lstat(projectPath); err == nil {
		// Refuse to write into a pre-existing non-empty directory or
		// through a symlink: creation must never overwrite other files.
		if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return nil, fmt.Errorf("destination %s already exists and is not a directory", projectPath)
		}
		entries, err := os.ReadDir(projectPath)
		if err != nil {
			return nil, fmt.Errorf("failed to inspect destination %s: %w", projectPath, err)
		}
		if len(entries) > 0 {
			return nil, fmt.Errorf("destination %s already exists and is not empty", projectPath)
		}
	}

	_, statErr := os.Lstat(projectPath)
	createdHere := os.IsNotExist(statErr)
	// fail removes a project directory this call created so a failed
	// creation never leaves a partial project behind. A pre-existing
	// (empty) destination is left untouched.
	fail := func(err error) (*CreateProjectOutput, error) {
		if createdHere {
			_ = os.RemoveAll(projectPath)
		}
		return nil, err
	}

	packageName := uc.cfg.DetectPackageName(input.Company, input.Name)
	if _, err := valueobject.NewPackageName(packageName); err != nil {
		return nil, err
	}

	project := &entity.Project{
		Name:          input.Name,
		Type:          input.Type,
		Template:      input.Template,
		Language:      input.Language,
		Version:       input.Version,
		VersionCode:   1,
		Company:       input.Company,
		PackageName:   packageName,
		WebURL:        input.WebURL,
		WebMode:       input.WebMode,
		AuthReturnURL: input.AuthReturnURL,
		IconSource:    input.IconSource,
		UIFramework:   input.UIFramework,
		MinSDK:        config.DefaultMinSDK,
		TargetSDK:     config.DefaultTargetSDK,
	}
	// Every Android template starts at the same SDK levels
	// (minSdk 24 / targetSdk 36): the pinned Compose/AndroidX
	// libraries declare minSdk 24, and the XML/WebApp manifests
	// already declare android:exported, as targetSdk 31+ requires.
	if input.Type != entity.ProjectTypeConsole {
		project.Profiles = entity.DefaultBuildProfiles()
	}
	if input.Type == entity.ProjectTypeUIAPK && input.UIFramework == entity.UIFrameworkCompose {
		project.Dependencies = ComposeRootCoordinates()
	}
	if input.Type == entity.ProjectTypeWebApp {
		project.Dependencies = []string{webBrowserCoordinate}
	}
	project.NormalizeTypeFields()

	switch input.Type {
	case entity.ProjectTypeWebApp:
		if err := uc.createWebAppStructure(ctx, project, projectPath, input); err != nil {
			return fail(fmt.Errorf("failed to create webapp: %w", err))
		}
	case entity.ProjectTypeUIAPK:
		if err := uc.createUIAPKStructure(ctx, project, projectPath, input); err != nil {
			return fail(fmt.Errorf("failed to create UI APK: %w", err))
		}
	case entity.ProjectTypeConsole:
		if err := uc.createConsoleStructure(ctx, project, projectPath, input); err != nil {
			return fail(fmt.Errorf("failed to create console app: %w", err))
		}
	default:
		return nil, fmt.Errorf("unsupported project type: %s", input.Type)
	}

	// Console projects run with 'tamk run' and never sign an APK, so they
	// must not get a keystore even when -p is passed.
	if input.Password != "" && input.Type != entity.ProjectTypeConsole {
		if err := uc.generateKeystore(ctx, project, projectPath, input.Password); err != nil {
			return fail(fmt.Errorf("failed to generate keystore: %w", err))
		}
		project.KeystorePath = filepath.Join(projectPath, "secret", "project.keystore")
	}

	if err := uc.projRepo.Save(ctx, project, projectPath); err != nil {
		return fail(fmt.Errorf("failed to save project config: %w", err))
	}

	if input.IconSource == entity.IconSourceSite && input.IconImage != nil {
		// The fetched site icon on disk belongs to this web_url;
		// record that in local state (not tamk.config, where it
		// would duplicate web_url) so only a later web_url edit
		// triggers a refetch. When the creation fetch fell back to
		// the default artwork (no image), no state is recorded and
		// the first build retries the fetch once. A state write
		// failure only costs that one refetch, never the project.
		if err := writeSiteIconState(projectPath, input.WebURL); err != nil {
			logger.Warn("Could not record the site icon origin; it will be fetched again on the first build")
			logger.Debug(fmt.Sprintf("Recording the site icon origin failed: %v", err))
		}
	}

	// No "project created" log line here: the caller confirms with
	// the success screen (name, folder, next step), and a second
	// confirmation carrying the absolute path was the clutter that
	// wrapped across the phone screen right after the password.
	return &CreateProjectOutput{
		ProjectPath: projectPath,
		Project:     project,
	}, nil
}

func (uc *CreateProjectUseCase) createWebAppStructure(ctx context.Context, project *entity.Project, projectPath string, input CreateProjectInput) error {
	isInternal := input.WebMode == entity.WebContentInternal

	dirs := []string{
		"secret",
		"res/values",
		"res/drawable",
		"res/mipmap-anydpi-v26",
		"res/xml",
		"src/main/kotlin/" + strings.ReplaceAll(project.PackageName, ".", "/"),
	}
	if isInternal {
		dirs = append(dirs, "src/main/assets/css", "src/main/assets/js")
	}
	if input.Language.UsesJava() {
		dirs = append(dirs, "src/main/java/"+strings.ReplaceAll(project.PackageName, ".", "/"))
	}

	for _, d := range dirs {
		path := config.SecurePath(projectPath, d)
		if err := os.MkdirAll(path, 0o755); err != nil {
			return fmt.Errorf("failed to create directory %s: %w", d, err)
		}
	}

	placeholders := uc.makePlaceholders(project, input)

	mappings, err := uc.mappingsFor(ctx, input, "webapp", isInternal)
	if err != nil {
		return err
	}

	return uc.processMappings(ctx, project, projectPath, mappings, placeholders, input.IconImage)
}

func (uc *CreateProjectUseCase) createUIAPKStructure(ctx context.Context, project *entity.Project, projectPath string, input CreateProjectInput) error {
	uf := input.UIFramework
	if uf == "" {
		uf = entity.UIFrameworkXML
	}

	dirs := []string{
		"secret",
		"res/layout",
		"res/values",
		"res/drawable",
		"res/mipmap-anydpi-v26",
		"res/xml",
	}
	if input.Language.UsesKotlin() {
		dirs = append(dirs, "src/main/kotlin/"+strings.ReplaceAll(project.PackageName, ".", "/"))
	}
	if input.Language.UsesJava() {
		dirs = append(dirs, "src/main/java/"+strings.ReplaceAll(project.PackageName, ".", "/"))
	}
	for _, d := range dirs {
		path := config.SecurePath(projectPath, d)
		if err := os.MkdirAll(path, 0o755); err != nil {
			return err
		}
	}

	placeholders := uc.makePlaceholders(project, input)

	mappings, err := uc.mappingsFor(ctx, input, "ui_apk", uf == entity.UIFrameworkCompose)
	if err != nil {
		return err
	}

	return uc.processMappings(ctx, project, projectPath, mappings, placeholders, input.IconImage)
}

// mappingsFor picks the file set for a creation: a named template's
// mappings when one was chosen (simple differs from the plain XML
// starter; counter/webLab reuse theirs), otherwise the plain
// starter for the type. isInternal carries the webapp internal flag
// or, for ui_apk, the compose flag, matching GetMappings.
func (uc *CreateProjectUseCase) mappingsFor(ctx context.Context, input CreateProjectInput, projectType string, isInternal bool) ([]entity.TemplateMapping, error) {
	if input.Template != "" {
		return uc.tmplRepo.GetNamedTemplateMappings(ctx, input.Template, isInternal)
	}
	return uc.tmplRepo.GetMappingsForLanguage(ctx, projectType, isInternal, input.Language)
}

// processMappings applies template mappings to create project files.
func (uc *CreateProjectUseCase) processMappings(
	ctx context.Context,
	project *entity.Project,
	projectPath string,
	mappings []entity.TemplateMapping,
	placeholders map[string]string,
	iconImage image.Image,
) error {
	for _, m := range mappings {
		if iconImage != nil && strings.Contains(m.Dest, "ic_launcher") {
			continue // replaced by the generated icon set below
		}
		tmplContent, err := uc.tmplRepo.LoadTemplateForType(ctx, string(project.Type), m.Template)
		if err != nil {
			// Every mapping is required, internal assets included:
			// templates ship inside the binary, so a missing one is a
			// broken build or a broken override, and creating a
			// silently incomplete project would hide it.
			return fmt.Errorf("required template %s not found: %w", m.Template, err)
		}

		dest := m.Dest
		if strings.HasPrefix(dest, "src/main/kotlin/") {
			// Kotlin sources land in the package directory. The
			// bare prefix means the activity; a mapping may name
			// an extra file (the notification lab's receiver).
			file := strings.TrimPrefix(dest, "src/main/kotlin/")
			if file == "" {
				file = "MainActivity.kt"
			}
			dest = "src/main/kotlin/" + strings.ReplaceAll(project.PackageName, ".", "/") + "/" + file
		}
		for _, prefix := range []string{"src/main/java/", "src/test/java/", "src/test/kotlin/"} {
			if strings.HasPrefix(dest, prefix) {
				file := strings.TrimPrefix(dest, prefix)
				if file == "" {
					file = "MainActivity.java"
				}
				dest = prefix + strings.ReplaceAll(project.PackageName, ".", "/") + "/" + file
				break
			}
		}
		content := tmplContent
		if !m.Binary {
			content = uc.tmplRepo.ApplyPlaceholdersFor(dest, tmplContent, placeholders)
		}

		if err := uc.tmplRepo.WriteTemplate(ctx, projectPath, dest, content); err != nil {
			return fmt.Errorf("failed to write %s: %w", dest, err)
		}
	}

	if iconImage != nil {
		files, err := GenerateIconFiles(iconImage)
		if err != nil {
			return fmt.Errorf("generate launcher icon: %w", err)
		}
		for dest, data := range files {
			if err := uc.tmplRepo.WriteTemplate(ctx, projectPath, dest, string(data)); err != nil {
				return fmt.Errorf("failed to write %s: %w", dest, err)
			}
		}
	}

	return nil
}

func (uc *CreateProjectUseCase) createConsoleStructure(ctx context.Context, project *entity.Project, projectPath string, input CreateProjectInput) error {
	dirs := []string{"src", "libs"}
	for _, d := range dirs {
		path := config.SecurePath(projectPath, d)
		if err := os.MkdirAll(path, 0o755); err != nil {
			return err
		}
	}

	placeholders := uc.makePlaceholders(project, input)
	mappings, err := uc.mappingsFor(ctx, input, "console", false)
	if err != nil {
		return err
	}
	return uc.processMappings(ctx, project, projectPath, mappings, placeholders, nil)
}

func (uc *CreateProjectUseCase) makePlaceholders(project *entity.Project, input CreateProjectInput) map[string]string {
	webURL := input.WebURL
	if webURL == "" {
		webURL = "file:///android_asset/index.html"
	}

	devMode := attrFalse
	// File access is only for internal WebApps loading their bundled
	// assets; an external WebApp must never reach the file system.
	webFileAccess := attrTrue
	if input.WebMode == entity.WebContentExternal {
		devMode = attrTrue
		webFileAccess = attrFalse
	}

	return map[string]string{
		"NAME":         project.Name,
		"PACKAGE":      project.PackageName,
		"VERSION":      project.Version,
		"VERSION_CODE": fmt.Sprintf("%d", project.VersionCode),
		"COMPANY":      project.Company,
		// AUTHOR stays as a placeholder alias so user template
		// overrides written before the rename keep rendering.
		"AUTHOR":          project.Company,
		"WEB_URL":         webURL,
		"DEV_MODE":        devMode,
		"WEB_FILE_ACCESS": webFileAccess,
		"MIN_SDK":         fmt.Sprintf("%d", project.MinSDK),
		"TARGET_SDK":      fmt.Sprintf("%d", project.TargetSDK),
		"TAMK_VERSION":    config.DisplayVersion(),
		"DEV_PORT":        "8765",
	}
}

// GenerateProjectKeystore creates secret/project.keystore for a
// project that arrived without one (Gradle import, community
// template), through the same keytool path as normal creation.
// The password travels only through the environment to keytool.
func (uc *CreateProjectUseCase) GenerateProjectKeystore(ctx context.Context, project *entity.Project, projectPath, password string) error {
	if err := uc.generateKeystore(ctx, project, projectPath, password); err != nil {
		return err
	}
	project.KeystorePath = filepath.Join(projectPath, "secret", "project.keystore")
	return nil
}

func (uc *CreateProjectUseCase) generateKeystore(ctx context.Context, project *entity.Project, projectPath, password string) error {
	secretDir := filepath.Join(projectPath, "secret")
	if err := os.MkdirAll(secretDir, 0o700); err != nil {
		return fmt.Errorf("failed to create secret directory: %w", err)
	}
	_ = os.Chmod(secretDir, 0o700)

	keystorePath := filepath.Join(secretDir, "project.keystore")

	args := []string{
		"-genkey",
		"-keystore", keystorePath,
		"-alias", project.Name,
		"-keyalg", "RSA",
		"-keysize", "2048",
		"-validity", "10000",
		"-storepass:env", "TAMK_KS_PASS",
		"-keypass:env", "TAMK_KS_PASS",
		"-dname", fmt.Sprintf("CN=%s, OU=TAMK, O=TAMK, L=Unknown, ST=Unknown, C=UN",
			escapeDNValue(project.Company)),
	}

	keytoolPath, err := uc.PreflightKeystore()
	if err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, keytoolPath, args...) // #nosec G204 -- keytool resolved by the JDK resolver, fixed argv, password via env
	cmd.Env = append(os.Environ(), "TAMK_KS_PASS="+password)
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard

	if err := cmd.Run(); err != nil {
		// The caller adds the "failed to generate keystore" context;
		// repeating it here produced the duplicated message users saw.
		return fmt.Errorf("keytool failed: %w", err)
	}

	if err := os.Chmod(keystorePath, 0o600); err != nil {
		return fmt.Errorf("failed to set keystore permissions: %w", err)
	}

	// Confirmation only: the success screen right after names the
	// keystore path (secret/project.keystore, relative to the
	// project folder), and even that short path pushed this line
	// past a 44-column phone terminal.
	logger.Success("Signing key created")
	return nil
}

// escapeDNValue escapes X.500 DN special characters so a company name
// cannot inject extra DN fields into the keystore certificate.
func escapeDNValue(v string) string {
	r := strings.NewReplacer(
		`\`, `\\`, ",", `\,`, "=", `\=`, "+", `\+`,
		"<", `\<`, ">", `\>`, "#", `\#`, ";", `\;`, `"`, `\"`,
	)
	return r.Replace(v)
}
