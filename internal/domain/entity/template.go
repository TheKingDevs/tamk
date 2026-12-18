package entity

type Template struct {
	Name         string
	SourcePath   string
	DestPath     string
	Placeholders map[string]string
}

type TemplateMapping struct {
	Dest     string
	Template string
	Internal bool
	// Binary marks a template whose bytes ship as-is (launcher icon
	// PNGs): placeholder substitution never runs over binary content.
	Binary bool
}
