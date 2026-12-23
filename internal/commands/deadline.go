package commands

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

func cmdDeadline(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp deadline add|due|done ...")
		return ExitErr
	}
	switch args[0] {
	case "add":
		return deadlineAdd(args[1:])
	case "due":
		return deadlineDue(args[1:])
	case "done":
		return deadlineDone(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp deadline: unknown subcommand %q (want add|due|done)\n", args[0])
		return ExitErr
	}
}

type deadlineRow struct {
	ID     int    `json:"id"`
	Domain string `json:"domain"`
	RefID  int    `json:"ref_id"`
	Title  string `json:"title"`
	DueAt  string `json:"due_at"`
	Done   bool   `json:"done"`
}

func deadlineAdd(args []string) int {
	fs := flag.NewFlagSet("deadline add", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	domain := fs.String("domain", "", "concurso|job_application|personal (required)")
	title := fs.String("title", "", "deadline title (required)")
	due := fs.String("due", "", "due timestamp RFC3339 or YYYY-MM-DD (required)")
	ref := fs.Int("ref", 0, "referenced row id (concurso or application)")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}

	if !contains(validDeadlineDomains, *domain) {
		fmt.Fprintf(os.Stderr, "emp deadline add: invalid --domain %q (want %s)\n",
			*domain, strings.Join(validDeadlineDomains, "|"))
		return ExitErr
	}
	if strings.TrimSpace(*title) == "" {
		fmt.Fprintln(os.Stderr, "emp deadline add: --title is required")
		return ExitErr
	}
	dueAt, err := normalizeTimestamp(*due)
	if err != nil {
		fmt.Fprintf(os.Stderr, "emp deadline add: invalid --due: %v\n", err)
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	tx, err := conn.Begin()
	if err != nil {
		return fail(err)
	}
	var refArg any
	if *ref > 0 {
		refArg = *ref
	}
	res, err := tx.Exec(`
		INSERT INTO tracked_deadlines (domain, ref_id, title, due_at)
		VALUES (?, ?, ?, ?)`,
		*domain, refArg, *title, dueAt,
	)
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	id, _ := res.LastInsertId()
	if err := auditTx(tx, *actor, "deadline add",
		fmt.Sprintf("id=%d domain=%s due_at=%s title=%s", id, *domain, dueAt, *title)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"id": id, "domain": *domain, "title": *title, "due_at": dueAt, "ref_id": *ref,
		})
	}
	fmt.Printf("ok deadline #%d · %s · due %s\n", id, *domain, dueAt)
	return ExitOK
}

// normalizeTimestamp accepts RFC3339 or a YYYY-MM-DD date (stored as local
// midnight with offset). All timestamps are ISO-8601 with offset.
func normalizeTimestamp(s string) (string, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return "", fmt.Errorf("empty timestamp")
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Format(time.RFC3339), nil
	}
	// ISO-8601 without colon in the offset (e.g. 2026-12-23T10:00:00-0300).
	if t, err := time.Parse("2006-01-02T15:04:05-0700", s); err == nil {
		return t.Format(time.RFC3339), nil
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t.Format(time.RFC3339), nil
	}
	return "", fmt.Errorf("want RFC3339 (2006-01-02T15:04:05Z07:00) or YYYY-MM-DD, got %q", s)
}

// deadlineDue lists undone deadlines inside the reminder window: everything
// due at or before now+Nd (default 7d) — overdue items included, so a
// reminder run never misses a lapsed date. Comparison happens in Go because
// stored offsets may differ between rows.
func deadlineDue(args []string) int {
	fs := flag.NewFlagSet("deadline due", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	in := fs.String("in", "7d", "window: Nd or YYYY-MM-DD (default 7d)")
	domain := fs.String("domain", "", "filter by domain")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	cutoff, err := parseWindow(*in, 7*24*time.Hour)
	if err != nil {
		fmt.Fprintf(os.Stderr, "emp deadline due: invalid --in: %v\n", err)
		return ExitErr
	}
	if *domain != "" && !contains(validDeadlineDomains, *domain) {
		fmt.Fprintf(os.Stderr, "emp deadline due: invalid --domain %q\n", *domain)
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	rows, err := queryUndoneDeadlines(conn, *domain)
	if err != nil {
		return fail(err)
	}
	var out []deadlineRow
	for _, r := range rows {
		t, ok := parseDeadlineTime(r.DueAt)
		if !ok {
			continue // unparseable rows can't be windowed; skip rather than crash
		}
		if t.After(cutoff) {
			continue
		}
		out = append(out, r)
	}

	if *jsonOut {
		if out == nil {
			out = []deadlineRow{}
		}
		return emitJSON(out)
	}
	if len(out) == 0 {
		fmt.Println("no deadlines due in window")
		return ExitOK
	}
	for _, r := range out {
		fmt.Printf("#%d due %s · %s · %s\n", r.ID, r.DueAt, r.Domain, r.Title)
	}
	return ExitOK
}

// queryUndoneDeadlines returns every undone deadline (optionally restricted
// to one domain), earliest due first. Rows are materialized so callers can
// keep querying the single-writer connection while filtering.
func queryUndoneDeadlines(conn *sql.DB, domain string) ([]deadlineRow, error) {
	query := `
		SELECT id, domain, COALESCE(ref_id, 0), title, due_at
		FROM tracked_deadlines
		WHERE done = 0`
	var params []any
	if domain != "" {
		query += ` AND domain = ?`
		params = append(params, domain)
	}
	query += ` ORDER BY due_at, id`
	rows, err := conn.Query(query, params...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []deadlineRow
	for rows.Next() {
		var r deadlineRow
		if err := rows.Scan(&r.ID, &r.Domain, &r.RefID, &r.Title, &r.DueAt); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// parseDeadlineTime accepts the RFC3339 timestamps and bare dates stored in
// tracked_deadlines.due_at.
func parseDeadlineTime(s string) (time.Time, bool) {
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t, true
	}
	if t, err := time.Parse("2006-01-02", s); err == nil {
		return t, true
	}
	return time.Time{}, false
}

func deadlineDone(args []string) int {
	fs := flag.NewFlagSet("deadline done", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: emp deadline done <id>")
		return ExitErr
	}
	var id int
	if _, err := fmt.Sscanf(fs.Arg(0), "%d", &id); err != nil {
		fmt.Fprintf(os.Stderr, "emp deadline done: invalid id %q\n", fs.Arg(0))
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	tx, err := conn.Begin()
	if err != nil {
		return fail(err)
	}
	var done int
	err = tx.QueryRow(`SELECT done FROM tracked_deadlines WHERE id = ?`, id).Scan(&done)
	if err == sql.ErrNoRows {
		tx.Rollback()
		fmt.Fprintf(os.Stderr, "emp deadline done: deadline not found: #%d\n", id)
		return ExitNotFound
	}
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	if done != 0 {
		tx.Rollback()
		if *jsonOut {
			return emitJSON(map[string]any{"id": id, "done": true, "changed": false})
		}
		fmt.Printf("#%d already done\n", id)
		return ExitOK
	}
	if _, err := tx.Exec(`UPDATE tracked_deadlines SET done = 1 WHERE id = ?`, id); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := auditTx(tx, *actor, "deadline done", fmt.Sprintf("id=%d", id)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{"id": id, "done": true, "changed": true})
	}
	fmt.Printf("ok deadline #%d · done\n", id)
	return ExitOK
}
