package cli

import (
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/TheKingDevs/tamk/internal/domain/entity"
	"github.com/TheKingDevs/tamk/pkg/logger"
)

// createOptions carries every `tamk create` flag plus which of them
// the user actually typed. The changed set matters with --template:
// a template implies type/framework, so an explicitly typed flag
// that conflicts is an error, while a flag left at its default is
// simply the template's value.
type createOptions struct {
	name       string
	template   string
	projType   string
	version    string
	company    string
	webURL     string
	webMode    string
	framework  string
	language   string
	icon       string
	iconFile   string
	authReturn string
	changed    map[string]bool
}

func (o createOptions) flagChanged(flag string) bool {
	return o.changed[flag]
}

// newTemplatesCmd lists the named templates. The same list is
// available as `tamk create --list-templates` for scripts that are
// already building a create command line.
func newTemplatesCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "templates",
		Short: "List the named project templates",
		Long: `List the named templates 'tamk create --template <name>' and the
wizard offer, with the default app name, the project type each one
implies and what it generates. Template names ignore case, so
weblab, WEBLAB and webLab select the same template; the spelling
shown here is the one recorded in tamk.config.`,
		Args: noArgs(""),
		RunE: func(cmd *cobra.Command, args []string) error {
			_, err := fmt.Fprint(cmd.OutOrStdout(), renderTemplateList(termWidth()))
			return err
		},
	}
}

// renderTemplateList is the shared listing behind `tamk templates`
// and `tamk create --list-templates`: template name, default app
// name, implied type and a short description, wrapped to the
// terminal width so it stays readable on a phone.
func renderTemplateList(width int) string {
	if width <= 0 {
		width = 80
	}
	textWidth := width - 4
	if textWidth > 72 {
		textWidth = 72
	}
	var b strings.Builder
	for _, line := range wrapDisplay("Named templates for 'tamk create --template <name>':", textWidth) {
		b.WriteString(line + "\n")
	}
	b.WriteString("\n")
	for _, tmpl := range entity.NamedTemplates {
		head := fmt.Sprintf("  %-9s %-9s %s", tmpl.Name, tmpl.DefaultName, tmpl.TypeLabel())
		b.WriteString(tint(logger.AnsiBold, head) + "\n")
		for _, line := range wrapDisplay(tmpl.Description, textWidth-4) {
			b.WriteString("    " + tint(logger.AnsiGray, line) + "\n")
		}
		b.WriteString("\n")
	}
	notes := []string{
		"Template names ignore case (weblab = webLab). The default " +
			"app name is used only when --name is not given; an " +
			"informed name always wins.",
		"A template implies its type, framework and language, so " +
			"--type, --framework and --language may be omitted with " +
			"--template; giving a " +
			"conflicting value is an error. webLab takes --web-mode " +
			"internal|external (external also needs --url).",
		"Console and the plain starters stay available by type: " +
			"tamk create --name MyApp --type ui_apk|webapp|console, " +
			"with --language kotlin|java|mixed (default kotlin; " +
			"Compose and WebApp runtimes are Kotlin, so java there " +
			"is recorded as mixed).",
	}
	for _, note := range notes {
		for _, line := range wrapDisplay(note, textWidth) {
			b.WriteString(line + "\n")
		}
		b.WriteString("\n")
	}
	return b.String()
}
