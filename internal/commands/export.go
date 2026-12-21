package commands

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/augustovicente/empregaldo-cli/internal/export"
)

func cmdExport(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp export readme --out <path>")
		return ExitErr
	}
	switch args[0] {
	case "readme":
		return exportReadme(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp export: unknown subcommand %q (want readme)\n", args[0])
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
		return ExitErr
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

	if err := os.MkdirAll(filepath.Dir(*out), 0o755); err != nil {
		return fail(err)
	}
	if err := os.WriteFile(*out, []byte(rendered), 0o644); err != nil {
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
