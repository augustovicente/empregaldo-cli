package commands

import (
	"flag"
	"fmt"
	"strings"

	"github.com/augustovicente/empregaldo-cli/internal/db"
)

// verbTableMapping is the CLI-verb → table contract printed by `emp schema`.
var verbTableMapping = []struct {
	Command string   `json:"command"`
	Tables  []string `json:"tables"`
}{
	{"emp profile get|set|list", []string{"profile_preferences"}},
	{"emp app check|add|submit|block|skip|status|list", []string{"job_applications", "job_application_events", "job_application_blocks", "job_companies", "job_sources"}},
	{"emp run start|finish|list", []string{"automation_runs"}},
	{"emp email log|list", []string{"job_application_emails"}},
	{"emp concurso add|update|list|due", []string{"concursos", "concursos_actions"}},
	{"emp deadline add|due|done", []string{"tracked_deadlines"}},
	{"emp lesson add|get", []string{"job_ats_lessons"}},
	{"emp source list|set", []string{"job_sources"}},
	{"emp stats funnel|responses-by-source", []string{"job_applications", "job_application_events", "job_application_blocks", "job_sources"}},
	{"emp export readme", []string{"job_applications", "job_companies"}},
	{"emp import readme|logs", []string{"job_applications", "job_companies"}},
	{"every write", []string{"audit_log"}},
}

func cmdSchema(args []string) int {
	fs := flag.NewFlagSet("schema", flag.ContinueOnError)
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return ExitErr
	}

	ddl := db.SchemaSQL()

	if *jsonOut {
		return emitJSON(map[string]any{
			"mapping": verbTableMapping,
			"ddl":     ddl,
			"enums": map[string][]string{
				"job_applications.status":       validStatuses,
				"automation_runs.kind":          validRunKinds,
				"job_application_blocks.reason": validBlockReason,
				"profile_preferences.scope":     validScopes,
			},
			"exit_codes": map[string]int{
				"ok": ExitOK, "error": ExitErr, "not_found": ExitNotFound, "conflict": ExitConflict,
			},
		})
	}

	var b strings.Builder
	b.WriteString("# emp schema — CLI verb → table mapping\n\n")
	b.WriteString("| Command | Tables |\n|---|---|\n")
	for _, m := range verbTableMapping {
		cmd := strings.ReplaceAll(m.Command, "|", "\\|")
		tables := "`" + strings.Join(m.Tables, "`, `") + "`"
		fmt.Fprintf(&b, "| %s | %s |\n", cmd, tables)
	}

	b.WriteString("\n## Status enums\n\n")
	b.WriteString("- `job_applications.status`: prepared, submitted, blocked, skipped, rejected, interview, offer, withdrawn\n")
	b.WriteString("- `automation_runs.kind`: job_applications, job_email_scan, concurso_scan\n")
	b.WriteString("- `job_application_blocks.reason`: captcha, email_code, dead_link, language, login_gate, stack_mismatch, other\n")
	b.WriteString("- `profile_preferences.scope`: private, global\n")

	b.WriteString("\n## Exit codes\n\n")
	b.WriteString("| Code | Meaning |\n|---|---|\n")
	b.WriteString("| 0 | ok |\n| 1 | usage or runtime error |\n| 2 | not found |\n")
	b.WriteString("| 3 | policy conflict (duplicate application, company cooling, exclusion hit) |\n")

	b.WriteString("\n## DDL (schema v1)\n\n```sql\n")
	b.WriteString(strings.TrimRight(ddl, "\n"))
	b.WriteString("\n```\n")

	fmt.Print(b.String())
	return ExitOK
}
