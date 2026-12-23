package commands

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"time"
)

// defaultStatsWindowDays is the window used by the stats subcommands when
// --since is omitted: the last 30 days.
const defaultStatsWindowDays = 30

// defaultStatsSince returns the start date of the default stats window.
func defaultStatsSince() string {
	return time.Now().AddDate(0, 0, -defaultStatsWindowDays).Format("2006-01-02")
}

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

// sourceRate is one row of the response-rate-by-source report.
type sourceRate struct {
	Source       string  `json:"source"`
	Applications int     `json:"applications"`
	Responses    int     `json:"responses"`
	Rate         float64 `json:"response_rate"` // responses / applications, 0..1
}

func cmdStats(args []string) int {
	if len(args) == 0 {
		printStatsUsage(os.Stderr)
		return ExitErr
	}
	if isHelp(args) {
		printStatsUsage(os.Stdout)
		return ExitOK
	}
	switch args[0] {
	case "funnel":
		return statsFunnel(args[1:])
	case "responses-by-source":
		return statsResponses(args[1:])
	case "blocked":
		return statsBlocked(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp stats: unknown subcommand %q (want funnel|responses-by-source|blocked)\n", args[0])
		return ExitErr
	}
}

// printStatsUsage lists every stats subcommand and its options so an agent
// can discover the surface from one --help call.
func printStatsUsage(w *os.File) {
	fmt.Fprint(w, `usage: emp stats <subcommand> [flags]

Subcommands:
  funnel                applications by status, by source, blocked reasons
  responses-by-source   response rate per source
  blocked               blocked-reason histogram

Options (all subcommands):
  --since YYYY-MM-DD    start of the window (default: 30 days ago)
  --json                machine-readable output
  --home <dir>          base directory for data/ (default: current directory)
`)
}

// resolveStatsSince validates the stats --since flag and fills in the
// default window (the last 30 days) when it is omitted. The effective date is
// written back into since so text and --json output both show the resolved
// window.
func resolveStatsSince(fs *flag.FlagSet, since *string) int {
	if *since == "" {
		*since = defaultStatsSince()
	}
	if !validDate(*since) {
		fmt.Fprintf(os.Stderr, "emp %s: invalid --since %q (want YYYY-MM-DD)\n", fs.Name(), *since)
		return ExitErr
	}
	return ExitOK
}

// parseSince validates the shared --since flag (required for export).
func parseSince(fs *flag.FlagSet, since *string) int {
	if *since == "" {
		fmt.Fprintf(os.Stderr, "usage: emp %s --since YYYY-MM-DD [--json]\n", fs.Name())
		return ExitErr
	}
	if !validDate(*since) {
		fmt.Fprintf(os.Stderr, "emp %s: invalid --since %q (want YYYY-MM-DD)\n", fs.Name(), *since)
		return ExitErr
	}
	return ExitOK
}

// activityFilter: an application counts in the window when it has any
// recorded activity (events carry `at`) or a submission date inside it.
const activityFilter = `
		WHERE (EXISTS (
			SELECT 1 FROM job_application_events e
			WHERE e.job_application_id = a.id AND e.at >= ?)
		) OR (a.submitted_at IS NOT NULL AND a.submitted_at >= ?)`

// blockedHistogramQuery counts every block row exactly once, windowed by its
// automation run's date; blocks written before any run existed fall back to
// the timestamp of the blocked event they produced.
const blockedHistogramQuery = `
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
		GROUP BY reason ORDER BY 2 DESC, 1`

// computeFunnel fills the by-status, by-source and blocked-reason sections
// for the window starting at since (YYYY-MM-DD). Shared by `emp stats` and
// `emp export insights`.
func computeFunnel(conn *sql.DB, since string) (funnelReport, error) {
	report := funnelReport{
		Since:          since,
		ByStatus:       map[string]int{},
		BlockedReasons: map[string]int{},
		BySource:       []sourceCount{},
	}

	rows, err := conn.Query(`
		SELECT a.status, COUNT(DISTINCT a.id)
		FROM job_applications a`+activityFilter+`
		GROUP BY a.status`, since, since)
	if err != nil {
		return report, err
	}
	for rows.Next() {
		var status string
		var n int
		if err := rows.Scan(&status, &n); err != nil {
			rows.Close()
			return report, err
		}
		report.ByStatus[status] = n
		report.Total += n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return report, err
	}

	rows, err = conn.Query(`
		SELECT COALESCE(NULLIF(a.source, ''), '(unset)'), COUNT(DISTINCT a.id)
		FROM job_applications a`+activityFilter+`
		GROUP BY 1 ORDER BY 2 DESC, 1`, since, since)
	if err != nil {
		return report, err
	}
	for rows.Next() {
		var sc sourceCount
		if err := rows.Scan(&sc.Source, &sc.Applications); err != nil {
			rows.Close()
			return report, err
		}
		report.BySource = append(report.BySource, sc)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return report, err
	}

	rows, err = conn.Query(blockedHistogramQuery, since, since)
	if err != nil {
		return report, err
	}
	for rows.Next() {
		var reason string
		var n int
		if err := rows.Scan(&reason, &n); err != nil {
			rows.Close()
			return report, err
		}
		report.BlockedReasons[reason] = n
	}
	rows.Close()
	return report, rows.Err()
}

// computeResponseRates answers "response rate by source" inside the window:
// applications active since `since`, and how many of them got at least one
// recruiter response (response-kind email) in the same window.
func computeResponseRates(conn *sql.DB, since string) ([]sourceRate, error) {
	appsBySource := map[string]int{}
	rates := []sourceRate{}

	funnel, err := computeFunnel(conn, since)
	if err != nil {
		return nil, err
	}
	for _, sc := range funnel.BySource {
		appsBySource[sc.Source] = sc.Applications
	}

	rows, err := conn.Query(`
		SELECT COALESCE(NULLIF(a.source, ''), '(unset)'), COUNT(DISTINCT a.id)
		FROM job_applications a
		JOIN job_application_emails m ON m.job_application_id = a.id
		WHERE m.at >= ?
		  AND m.kind IN ('interview_invite', 'recruiter_question', 'test', 'rejection')
		GROUP BY 1`, since)
	if err != nil {
		return nil, err
	}
	responsesBySource := map[string]int{}
	for rows.Next() {
		var source string
		var n int
		if err := rows.Scan(&source, &n); err != nil {
			rows.Close()
			return nil, err
		}
		responsesBySource[source] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	seen := map[string]bool{}
	for _, sc := range funnel.BySource {
		seen[sc.Source] = true
		r := sourceRate{Source: sc.Source, Applications: sc.Applications,
			Responses: responsesBySource[sc.Source]}
		if r.Applications > 0 {
			r.Rate = float64(r.Responses) / float64(r.Applications)
		}
		rates = append(rates, r)
	}
	// Defensive: responses whose source has no in-window application row.
	for source, n := range responsesBySource {
		if !seen[source] {
			rates = append(rates, sourceRate{Source: source, Applications: 0, Responses: n})
		}
	}
	return rates, nil
}

// statsFunnel answers, in SQL: how many applications are in each status, how
// many came from each source, and how often each block reason fired — all
// within the --since window.
func statsFunnel(args []string) int {
	fs := flag.NewFlagSet("stats funnel", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	since := fs.String("since", "", "start date YYYY-MM-DD (default: 30 days ago)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if code := resolveStatsSince(fs, since); code != ExitOK {
		return code
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	report, err := computeFunnel(conn, *since)
	if err != nil {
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

// statsResponses prints response rate by source for the window.
func statsResponses(args []string) int {
	fs := flag.NewFlagSet("stats responses-by-source", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	since := fs.String("since", "", "start date YYYY-MM-DD (default: 30 days ago)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if code := resolveStatsSince(fs, since); code != ExitOK {
		return code
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	rates, err := computeResponseRates(conn, *since)
	if err != nil {
		return fail(err)
	}

	if *jsonOut {
		if rates == nil {
			rates = []sourceRate{}
		}
		return emitJSON(map[string]any{"since": *since, "sources": rates})
	}
	fmt.Printf("response rate by source · since %s\n", *since)
	if len(rates) == 0 {
		fmt.Println("  (no data)")
		return ExitOK
	}
	for _, r := range rates {
		fmt.Printf("  %-20s %d applications · %d responses · %.1f%%\n",
			r.Source, r.Applications, r.Responses, r.Rate*100)
	}
	return ExitOK
}

// statsBlocked prints only the blocked-reason histogram for the window.
func statsBlocked(args []string) int {
	fs := flag.NewFlagSet("stats blocked", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	since := fs.String("since", "", "start date YYYY-MM-DD (default: 30 days ago)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if code := resolveStatsSince(fs, since); code != ExitOK {
		return code
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	report, err := computeFunnel(conn, *since)
	if err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{"since": *since, "blocked_reasons": report.BlockedReasons})
	}
	fmt.Printf("blocked reasons · since %s\n", *since)
	if len(report.BlockedReasons) == 0 {
		fmt.Println("  (none)")
		return ExitOK
	}
	for reason, n := range report.BlockedReasons {
		fmt.Printf("  %-20s %d\n", reason, n)
	}
	return ExitOK
}
