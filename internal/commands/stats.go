package commands

import (
	"flag"
	"fmt"
	"os"
	"time"
)

type sourceCount struct {
	Source       string `json:"source"`
	Applications int    `json:"applications"`
}

type funnelReport struct {
	Since          string         `json:"since"`
	Total          int            `json:"total"`
	ByStatus       map[string]int `json:"by_status"`
	BySource       []sourceCount  `json:"by_source"`
	BlockedReasons map[string]int `json:"blocked_reasons"`
}

func cmdStats(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp stats funnel --since YYYY-MM-DD [--json]")
		return ExitErr
	}
	switch args[0] {
	case "funnel":
		return statsFunnel(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp stats: unknown subcommand %q (want funnel)\n", args[0])
		return ExitErr
	}
}

// statsFunnel answers, in SQL: how many applications are in each status, how
// many came from each source, and how often each block reason fired — all
// within the --since window.
func statsFunnel(args []string) int {
	fs := flag.NewFlagSet("stats funnel", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	since := fs.String("since", "", "start date YYYY-MM-DD (required)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return ExitErr
	}
	if *since == "" {
		fmt.Fprintln(os.Stderr, "usage: emp stats funnel --since YYYY-MM-DD [--json]")
		return ExitErr
	}
	if _, err := time.Parse("2006-01-02", *since); err != nil {
		fmt.Fprintf(os.Stderr, "emp stats funnel: invalid --since %q (want YYYY-MM-DD)\n", *since)
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	// An application counts in the window when it has any recorded activity
	// (events carry `at`) or a submission date inside the window.
	const activityFilter = `
		WHERE (EXISTS (
			SELECT 1 FROM job_application_events e
			WHERE e.job_application_id = a.id AND e.at >= ?)
		) OR (a.submitted_at IS NOT NULL AND a.submitted_at >= ?)`

	report := funnelReport{
		Since:          *since,
		ByStatus:       map[string]int{},
		BlockedReasons: map[string]int{},
		BySource:       []sourceCount{},
	}

	rows, err := conn.Query(`
		SELECT a.status, COUNT(DISTINCT a.id)
		FROM job_applications a`+activityFilter+`
		GROUP BY a.status`, *since, *since)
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
		report.ByStatus[status] = n
		report.Total += n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	rows, err = conn.Query(`
		SELECT COALESCE(NULLIF(a.source, ''), '(unset)'), COUNT(DISTINCT a.id)
		FROM job_applications a`+activityFilter+`
		GROUP BY 1 ORDER BY 2 DESC, 1`, *since, *since)
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var sc sourceCount
		if err := rows.Scan(&sc.Source, &sc.Applications); err != nil {
			rows.Close()
			return fail(err)
		}
		report.BySource = append(report.BySource, sc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	// Blocked-reason histogram: every block row is counted exactly once,
	// windowed by its automation run's date; blocks written before any run
	// existed fall back to the timestamp of the blocked event they produced.
	rows, err = conn.Query(`
		SELECT reason, COUNT(*) FROM (
			SELECT b.reason AS reason
			FROM job_application_blocks b
			JOIN automation_runs r ON r.id = b.automation_run_id
			WHERE r.date >= ?
			UNION ALL
			SELECT b.reason AS reason
			FROM job_application_blocks b
			LEFT JOIN automation_runs r ON r.id = b.automation_run_id
			WHERE r.id IS NULL
			  AND EXISTS (
				SELECT 1 FROM job_application_events e
				JOIN job_applications a ON a.id = e.job_application_id
				WHERE a.url_hash = b.url_hash AND e.kind = 'blocked' AND e.at >= ?)
		)
		GROUP BY reason ORDER BY 2 DESC, 1`, *since, *since)
	if err != nil {
		return fail(err)
	}
	for rows.Next() {
		var reason string
		var n int
		if err := rows.Scan(&reason, &n); err != nil {
			rows.Close()
			return fail(err)
		}
		report.BlockedReasons[reason] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(report)
	}

	fmt.Printf("since %s · total applications with activity: %d\n", report.Since, report.Total)
	fmt.Println("\nby status:")
	for _, s := range validStatuses {
		if n := report.ByStatus[s]; n > 0 {
			fmt.Printf("  %-10s %d\n", s, n)
		}
	}
	fmt.Println("\nby source:")
	for _, sc := range report.BySource {
		fmt.Printf("  %-20s %d\n", sc.Source, sc.Applications)
	}
	fmt.Println("\nblocked reasons:")
	if len(report.BlockedReasons) == 0 {
		fmt.Println("  (none)")
	}
	for reason, n := range report.BlockedReasons {
		fmt.Printf("  %-20s %d\n", reason, n)
	}
	return ExitOK
}
