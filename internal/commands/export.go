package commands

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/augustovicente/empregaldo-cli/internal/export"
)

func cmdExport(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp export readme|insights|report --out <path>")
		return ExitErr
	}
	switch args[0] {
	case "readme":
		return exportReadme(args[1:])
	case "insights":
		return exportInsights(args[1:])
	case "report":
		return exportReport(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp export: unknown subcommand %q (want readme|insights|report)\n", args[0])
		return ExitErr
	}
}

// exportReadme regenerates the applications markdown view from the database:
// pack table + per-status summary.
func exportReadme(args []string) int {
	fs := flag.NewFlagSet("export readme", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	out := fs.String("out", "", "output file path (required)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if *out == "" {
		fmt.Fprintln(os.Stderr, "usage: emp export readme --out <path>")
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	// Per-status summary, in canonical status order (zeros included so the
	// table always shows the full funnel).
	counts := map[string]int{}
	rows, err := conn.Query(`SELECT status, COUNT(*) FROM job_applications GROUP BY status`)
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			rows.Close()
			return fail(err)
		}
		counts[status] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	statusCounts := make([]export.StatusCount, 0, len(validStatuses))
	total := 0
	for _, s := range validStatuses {
		n := counts[s]
		total += n
		statusCounts = append(statusCounts, export.StatusCount{Status: s, Count: n})
	}

	rows, err = conn.Query(`
		SELECT a.id, COALESCE(c.name, ''), COALESCE(a.role, ''), a.status,
		       COALESCE(a.submitted_at, ''), COALESCE(a.source, ''), COALESCE(a.pack_dir, '')
		FROM job_applications a
		LEFT JOIN job_companies c ON c.id = a.job_company_id
		ORDER BY a.id`)
	if err != nil {
		return fail(err)
	}
	apps := []export.Application{}
	for rows.Next() {
		var a export.Application
		if err := rows.Scan(&a.ID, &a.Company, &a.Role, &a.Status, &a.SubmittedAt, &a.Source, &a.Pack); err != nil {
			rows.Close()
			return fail(err)
		}
		apps = append(apps, a)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	rendered, err := export.RenderReadme(export.ReadmeData{
		GeneratedAt:  time.Now().Format(time.RFC3339),
		Total:        total,
		StatusCounts: statusCounts,
		Applications: apps,
	})
	if err != nil {
		return fail(err)
	}

	if err := writeFile(*out, rendered); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"path": *out, "applications": len(apps), "total": total,
		})
	}
	fmt.Printf("wrote %s · %d applications\n", *out, len(apps))
	return ExitOK
}

// exportInsights renders the insights template from live stats: the funnel,
// the response rate by source and the blocked-reason histogram, all windowed
// by --since. --json emits the underlying numbers instead of the markdown.
func exportInsights(args []string) int {
	fs := flag.NewFlagSet("export insights", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	since := fs.String("since", "", "start date YYYY-MM-DD (required)")
	out := fs.String("out", "", "output file path (required unless --json)")
	jsonOut := fs.Bool("json", false, "emit the stats as JSON instead of rendering markdown")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if code := parseSince(fs, since); code != ExitOK {
		return code
	}
	if !*jsonOut && *out == "" {
		fmt.Fprintln(os.Stderr, "usage: emp export insights --since YYYY-MM-DD --out <path>")
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	funnel, err := computeFunnel(conn, *since)
	if err != nil {
		return fail(err)
	}
	rates, err := computeResponseRates(conn, *since)
	if err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"since":               *since,
			"funnel":              funnel,
			"responses_by_source": rates,
		})
	}

	statusCounts, sourceRates, blocked := analyticsViews(funnel, rates)
	rendered, err := export.RenderInsights(export.InsightsData{
		GeneratedAt:  time.Now().Format(time.RFC3339),
		Since:        *since,
		Total:        funnel.Total,
		StatusCounts: statusCounts,
		SourceRates:  sourceRates,
		Blocked:      blocked,
	})
	if err != nil {
		return fail(err)
	}

	if err := writeFile(*out, rendered); err != nil {
		return fail(err)
	}

	fmt.Printf("wrote %s · since %s · total %d\n", *out, *since, funnel.Total)
	return ExitOK
}

// analyticsViews converts the shared stats into the template-ready rows used
// by both insights.md and report.md.
func analyticsViews(funnel funnelReport, rates []sourceRate) (
	[]export.StatusCount, []export.SourceRate, []export.BlockCount) {

	statusCounts := make([]export.StatusCount, 0, len(validStatuses))
	for _, s := range validStatuses {
		statusCounts = append(statusCounts, export.StatusCount{Status: s, Count: funnel.ByStatus[s]})
	}
	sourceRates := make([]export.SourceRate, 0, len(rates))
	for _, r := range rates {
		sourceRates = append(sourceRates, export.SourceRate{
			Source: r.Source, Applications: r.Applications,
			Responses: r.Responses, Rate: fmt.Sprintf("%.1f%%", r.Rate*100),
		})
	}
	blocked := make([]export.BlockCount, 0, len(funnel.BlockedReasons))
	for reason, n := range funnel.BlockedReasons {
		blocked = append(blocked, export.BlockCount{Reason: reason, Count: n})
	}
	sort.Slice(blocked, func(i, j int) bool {
		if blocked[i].Count != blocked[j].Count {
			return blocked[i].Count > blocked[j].Count
		}
		return blocked[i].Reason < blocked[j].Reason
	})
	return statusCounts, sourceRates, blocked
}

// writeFile writes rendered output, creating parent directories.
func writeFile(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(content), 0o644)
}

// exportReport renders the full markdown activity report: the same windowed
// analytics as insights plus the operational state that has no date window
// (open deadlines, the next concursos to close). --json emits the underlying
// rows instead of the markdown.
func exportReport(args []string) int {
	fs := flag.NewFlagSet("export report", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	since := fs.String("since", "", "start date YYYY-MM-DD (required)")
	out := fs.String("out", "", "output file path (required unless --json)")
	jsonOut := fs.Bool("json", false, "emit the report data as JSON instead of rendering markdown")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if code := parseSince(fs, since); code != ExitOK {
		return code
	}
	if !*jsonOut && *out == "" {
		fmt.Fprintln(os.Stderr, "usage: emp export report --since YYYY-MM-DD --out <path>")
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	funnel, err := computeFunnel(conn, *since)
	if err != nil {
		return fail(err)
	}
	rates, err := computeResponseRates(conn, *since)
	if err != nil {
		return fail(err)
	}

	// Open deadlines are current state, not windowed activity: everything not
	// yet done, earliest first (overdue rows included).
	deadlines := []export.Deadline{}
	rows, err := conn.Query(`
		SELECT due_at, domain, title FROM tracked_deadlines
		WHERE done = 0 ORDER BY due_at, id`)
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var d export.Deadline
		if err := rows.Scan(&d.DueAt, &d.Domain, &d.Title); err != nil {
			rows.Close()
			return fail(err)
		}
		deadlines = append(deadlines, d)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	// Top concursos by closing date: the ten nearest closes that have a date
	// and have not already passed (same "closed never appears" rule as
	// concurso due). COALESCE keeps DATE columns as their stored text, the
	// same YYYY-MM-DD format concurso list prints.
	concursos := []export.Concurso{}
	rows, err = conn.Query(`
		SELECT COALESCE(inscricao_close, ''), COALESCE(orgao, ''), COALESCE(cargo, ''), status
		FROM concursos
		WHERE COALESCE(inscricao_close, '') >= ?
		ORDER BY COALESCE(inscricao_close, ''), id LIMIT 10`, today())
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var c export.Concurso
		if err := rows.Scan(&c.Close, &c.Orgao, &c.Cargo, &c.Status); err != nil {
			rows.Close()
			return fail(err)
		}
		concursos = append(concursos, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"since":               *since,
			"funnel":              funnel,
			"responses_by_source": rates,
			"open_deadlines":      deadlines,
			"concursos_by_close":  concursos,
		})
	}

	statusCounts, sourceRates, blocked := analyticsViews(funnel, rates)
	rendered, err := export.RenderReport(export.ReportData{
		GeneratedAt:  time.Now().Format(time.RFC3339),
		Since:        *since,
		Total:        funnel.Total,
		StatusCounts: statusCounts,
		SourceRates:  sourceRates,
		Blocked:      blocked,
		Deadlines:    deadlines,
		Concursos:    concursos,
	})
	if err != nil {
		return fail(err)
	}

	if err := writeFile(*out, rendered); err != nil {
		return fail(err)
	}

	fmt.Printf("wrote %s · since %s · total %d · %d deadlines · %d concursos\n",
		*out, *since, funnel.Total, len(deadlines), len(concursos))
	return ExitOK
}
