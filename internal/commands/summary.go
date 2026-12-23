package commands

import (
	"database/sql"
	"flag"
	"fmt"
	"sort"
	"strings"
	"time"
)

// pendingWindowDays is the owner-action reminder window used by `emp summary`
// (the same 7-day default as `emp deadline due`).
const pendingWindowDays = 7

// summaryConcurso is one open concurso with its nearest upcoming date:
// a tracked deadline, registration open/close, or the exam date.
type summaryConcurso struct {
	ID           int    `json:"id"`
	Orgao        string `json:"orgao"`
	Cargo        string `json:"cargo"`
	Status       string `json:"status"`
	NextDueAt    string `json:"next_due_at"`   // YYYY-MM-DD, empty when none
	NextDueKind  string `json:"next_due_kind"` // deadline | inscricao_open | inscricao_close | prova
	NextDueTitle string `json:"next_due_title"`
}

// summaryDeadline is one pending tracked deadline inside the reminder window.
type summaryDeadline struct {
	ID      int    `json:"id"`
	Domain  string `json:"domain"`
	Title   string `json:"title"`
	DueAt   string `json:"due_at"`
	Overdue bool   `json:"overdue"`
}

// summaryEmail is one recruiter email that still needs an owner action.
type summaryEmail struct {
	ID            int    `json:"id"`
	At            string `json:"at"`
	Company       string `json:"company"`
	Kind          string `json:"kind"`
	ApprovalState string `json:"approval_state"`
}

type summaryApplications struct {
	Total          int            `json:"total"`
	SubmittedToday int            `json:"submitted_today"`
	ByStatus       map[string]int `json:"by_status"`
}

type summaryPending struct {
	Deadlines []summaryDeadline `json:"deadlines"`
	Emails    []summaryEmail    `json:"emails"`
}

// summaryReport is the stable --json contract of `emp summary`/`emp status`.
type summaryReport struct {
	Date           string              `json:"date"`
	Applications   summaryApplications `json:"applications"`
	ConcursosOpen  []summaryConcurso   `json:"concursos_open"`
	PendingActions summaryPending      `json:"pending_actions"`
}

// cmdSummary is the one-call daily digest for agents: today's submissions,
// status totals, open concursos by next deadline and pending owner actions.
func cmdSummary(args []string) int {
	fs := flag.NewFlagSet("summary", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	report, err := buildSummary(conn)
	if err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(report)
	}
	printSummary(report)
	return ExitOK
}

// buildSummary runs every section query. Lists are always non-nil so --json
// emits [] (never null) for empty sections.
func buildSummary(conn *sql.DB) (summaryReport, error) {
	report := summaryReport{
		Date: today(),
		Applications: summaryApplications{
			ByStatus: map[string]int{},
		},
		ConcursosOpen:  []summaryConcurso{},
		PendingActions: summaryPending{Deadlines: []summaryDeadline{}, Emails: []summaryEmail{}},
	}
	for _, s := range validStatuses {
		report.Applications.ByStatus[s] = 0
	}

	rows, err := conn.Query(`SELECT status, COUNT(*) FROM job_applications GROUP BY status`)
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
		report.Applications.ByStatus[status] = n
		report.Applications.Total += n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return report, err
	}

	if err := conn.QueryRow(
		`SELECT COUNT(*) FROM job_applications WHERE substr(submitted_at, 1, 10) = ?`,
		report.Date,
	).Scan(&report.Applications.SubmittedToday); err != nil {
		return report, err
	}

	concursos, err := openConcursosWithNextDue(conn, report.Date)
	if err != nil {
		return report, err
	}
	report.ConcursosOpen = concursos

	deadlines, err := queryUndoneDeadlines(conn, "")
	if err != nil {
		return report, err
	}
	cutoff := time.Now().AddDate(0, 0, pendingWindowDays)
	type datedDeadline struct {
		row summaryDeadline
		at  time.Time
	}
	var pending []datedDeadline
	for _, r := range deadlines {
		t, ok := parseDeadlineTime(r.DueAt)
		if !ok || t.After(cutoff) {
			continue
		}
		pending = append(pending, datedDeadline{
			row: summaryDeadline{
				ID: r.ID, Domain: r.Domain, Title: r.Title, DueAt: r.DueAt,
				// A deadline due today is not overdue: compare dates, not
				// the stored midnight timestamp against the clock.
				Overdue: datePart(r.DueAt) < report.Date,
			},
			at: t,
		})
	}
	sort.SliceStable(pending, func(i, j int) bool { return pending[i].at.Before(pending[j].at) })
	for _, d := range pending {
		report.PendingActions.Deadlines = append(report.PendingActions.Deadlines, d.row)
	}

	rows, err = conn.Query(`
		SELECT id, at, COALESCE(company, ''), kind, COALESCE(approval_state, '')
		FROM job_application_emails
		WHERE action_needed = 1 AND archived = 0
		ORDER BY at, id`)
	if err != nil {
		return report, err
	}
	for rows.Next() {
		var e summaryEmail
		if err := rows.Scan(&e.ID, &e.At, &e.Company, &e.Kind, &e.ApprovalState); err != nil {
			rows.Close()
			return report, err
		}
		report.PendingActions.Emails = append(report.PendingActions.Emails, e)
	}
	rows.Close()
	return report, rows.Err()
}

// openConcursosWithNextDue lists concursos that are still open (edital
// previsto or aberto), each with its nearest upcoming date: tracked
// deadlines for that concurso (overdue ones included, they still need an
// action), registration open/close and the exam date (future ones only).
// Sorted by that date ascending, nearest first; rows without a date go last.
func openConcursosWithNextDue(conn *sql.DB, day string) ([]summaryConcurso, error) {
	rows, err := conn.Query(`
		SELECT id, orgao, COALESCE(cargo, ''), status,
		       COALESCE(inscricao_open, ''), COALESCE(inscricao_close, ''), COALESCE(prova_date, '')
		FROM concursos
		WHERE status IN ('edital_previsto', 'aberto')
		ORDER BY id`)
	if err != nil {
		return nil, err
	}
	out := []summaryConcurso{}
	for rows.Next() {
		var c summaryConcurso
		var inscricaoOpen, inscricaoClose, provaDate string
		if err := rows.Scan(&c.ID, &c.Orgao, &c.Cargo, &c.Status,
			&inscricaoOpen, &inscricaoClose, &provaDate); err != nil {
			rows.Close()
			return nil, err
		}
		c.NextDueAt, c.NextDueKind = nextConcursoDue(day, inscricaoOpen, inscricaoClose, provaDate)
		out = append(out, c)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Tracked deadlines per concurso, earliest first, so a deadline closer
	// than the registration dates wins the "next" slot.
	byConcurso := map[int][]deadlineRow{}
	rows, err = conn.Query(`
		SELECT id, domain, COALESCE(ref_id, 0), title, due_at
		FROM tracked_deadlines
		WHERE done = 0 AND domain = 'concurso' AND ref_id IS NOT NULL
		ORDER BY due_at, id`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var r deadlineRow
		if err := rows.Scan(&r.ID, &r.Domain, &r.RefID, &r.Title, &r.DueAt); err != nil {
			rows.Close()
			return nil, err
		}
		byConcurso[r.RefID] = append(byConcurso[r.RefID], r)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	for i := range out {
		for _, d := range byConcurso[out[i].ID] {
			dueDate := datePart(d.DueAt)
			if dueDate == "" {
				continue
			}
			if out[i].NextDueAt == "" || dueDate < out[i].NextDueAt {
				out[i].NextDueAt, out[i].NextDueKind, out[i].NextDueTitle = dueDate, "deadline", d.Title
			}
			break // rows are ordered; only the first one can win
		}
	}

	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i].NextDueAt, out[j].NextDueAt
		if (a == "") != (b == "") {
			return a != ""
		}
		if a != b {
			return a < b
		}
		return out[i].ID < out[j].ID
	})
	return out, nil
}

// nextConcursoDue picks the earliest candidate date >= day among the
// concurso date columns. Tracked deadlines are folded in separately because
// they may be overdue and still need an action.
func nextConcursoDue(day, inscricaoOpen, inscricaoClose, provaDate string) (string, string) {
	best, kind := "", ""
	consider := func(date, k string) {
		if date == "" || date < day {
			return
		}
		if best == "" || date < best {
			best, kind = date, k
		}
	}
	consider(inscricaoClose, "inscricao_close")
	consider(provaDate, "prova")
	consider(inscricaoOpen, "inscricao_open")
	return best, kind
}

// datePart returns the YYYY-MM-DD prefix of a date or timestamp.
func datePart(s string) string {
	s = strings.TrimSpace(s)
	if len(s) < 10 {
		return ""
	}
	return s[:10]
}

// printSummary renders the compact human digest: one header line, then one
// line per open concurso and per pending action.
func printSummary(r summaryReport) {
	var totals []string
	for _, s := range validStatuses {
		if n := r.Applications.ByStatus[s]; n > 0 {
			totals = append(totals, fmt.Sprintf("%s %d", s, n))
		}
	}
	header := fmt.Sprintf("%s · submitted today: %d · %d applications",
		r.Date, r.Applications.SubmittedToday, r.Applications.Total)
	if len(totals) > 0 {
		header += " (" + strings.Join(totals, " · ") + ")"
	}
	fmt.Println(header)

	if len(r.ConcursosOpen) == 0 {
		fmt.Println("concursos open: none")
	} else {
		fmt.Printf("concursos open (%d):\n", len(r.ConcursosOpen))
		for _, c := range r.ConcursosOpen {
			line := fmt.Sprintf("  #%d", c.ID)
			if c.NextDueAt == "" {
				line += " no date"
			} else {
				line += " due " + c.NextDueAt
			}
			line += " · " + c.Orgao
			if c.Cargo != "" {
				line += " · " + c.Cargo
			}
			if c.NextDueKind != "" {
				line += " · " + c.NextDueKind
				if c.NextDueTitle != "" {
					line += ": " + c.NextDueTitle
				}
			}
			fmt.Println(line)
		}
	}

	nPending := len(r.PendingActions.Deadlines) + len(r.PendingActions.Emails)
	if nPending == 0 {
		fmt.Println("actions pending: none")
		return
	}
	fmt.Printf("actions pending (%d):\n", nPending)
	for _, d := range r.PendingActions.Deadlines {
		suffix := ""
		if d.Overdue {
			suffix = " (overdue)"
		}
		fmt.Printf("  deadline #%d due %s · %s · %s%s\n",
			d.ID, datePart(d.DueAt), d.Domain, d.Title, suffix)
	}
	for _, e := range r.PendingActions.Emails {
		line := fmt.Sprintf("  email #%d · %s", e.ID, e.Kind)
		if e.Company != "" {
			line += " · " + e.Company
		}
		if e.ApprovalState != "" {
			line += " · " + e.ApprovalState
		}
		fmt.Println(line)
	}
}
