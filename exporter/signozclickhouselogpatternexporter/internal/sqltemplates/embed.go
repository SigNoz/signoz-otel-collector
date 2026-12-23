package sqltemplates

import (
	_ "embed"
	"fmt"
	"strings"
	"text/template"
)

var templateFuncs = template.FuncMap{
	"ident": func(s string) string {
		return fmt.Sprintf("`%s`", strings.ReplaceAll(s, "`", "\\`"))
	},
}

func newTemplate(name, text string) *template.Template {
	return template.Must(template.New(name).Funcs(templateFuncs).Parse(text))
}

//go:embed mappings_insert.sql
var MappingsInsert string

//go:embed templates_insert.sql
var TemplatesInsert string

//go:embed evolutions_insert.sql
var EvolutionsInsert string

var (
	MappingsInsertTmpl   = newTemplate("mappings_insert", MappingsInsert)
	TemplatesInsertTmpl  = newTemplate("templates_insert", TemplatesInsert)
	EvolutionsInsertTmpl = newTemplate("evolutions_insert", EvolutionsInsert)
)

type InsertData struct {
	Database  string
	TableName string
}
