// Package export renders markdown views from the database. The templates are
// whitelabel: no personal data, only structure.
package export

import (
	"embed"
	"strings"
	"text/template"
)

//go:embed templates/*.md
var templates embed.FS

// StatusCount is one row of the per-status summary table.
type StatusCount struct {
	Status string
	Count  int
}

// Application is one row of the pack index table.
type Application struct {
	ID          int
	Company     string
	Role        string
	Status      string
	SubmittedAt string
	Source      string
	Pack        string
}

// ReadmeData is what applications_readme.md is rendered with.
type ReadmeData struct {
	GeneratedAt  string
	Total        int
	StatusCounts []StatusCount
	Applications []Application
}

// SourceRate is one row of the response-rate table in insights.md.
type SourceRate struct {
	Source       string
	Applications int
	Responses    int
	Rate         string // pre-formatted percentage, e.g. "50.0%"
}

// BlockCount is one row of the blocked-reason histogram in insights.md.
type BlockCount struct {
	Reason string
	Count  int
}

// InsightsData is what insights.md is rendered with.
type InsightsData struct {
	GeneratedAt  string
	Since        string
	Total        int
	StatusCounts []StatusCount
	SourceRates  []SourceRate
	Blocked      []BlockCount
}

// Deadline is one open deadline row in report.md.
type Deadline struct {
	DueAt  string
	Domain string
	Title  string
}

// Concurso is one row of the closing-next table in report.md.
type Concurso struct {
	Close  string
	Orgao  string
	Cargo  string
	Status string
}

// ReportData is what report.md is rendered with: the windowed analytics plus
// the operational state that has no date window.
type ReportData struct {
	GeneratedAt  string
	Since        string
	Total        int
	StatusCounts []StatusCount
	SourceRates  []SourceRate
	Blocked      []BlockCount
	Deadlines    []Deadline
	Concursos    []Concurso
}

var funcMap = template.FuncMap{
	// md escapes table cells so names with pipes don't break the layout.
	"md": func(s string) string { return strings.ReplaceAll(s, "|", "\\|") },
}

// RenderReadme renders the applications README template.
func RenderReadme(data ReadmeData) (string, error) {
	t, err := template.New("applications_readme.md").Funcs(funcMap).
		ParseFS(templates, "templates/applications_readme.md")
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	if err := t.Execute(&sb, data); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// RenderInsights renders the weekly insights template.
func RenderInsights(data InsightsData) (string, error) {
	t, err := template.New("insights.md").Funcs(funcMap).
		ParseFS(templates, "templates/insights.md")
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	if err := t.Execute(&sb, data); err != nil {
		return "", err
	}
	return sb.String(), nil
}

// RenderReport renders the full activity report template.
func RenderReport(data ReportData) (string, error) {
	t, err := template.New("report.md").Funcs(funcMap).
		ParseFS(templates, "templates/report.md")
	if err != nil {
		return "", err
	}
	var sb strings.Builder
	if err := t.Execute(&sb, data); err != nil {
		return "", err
	}
	return sb.String(), nil
}
