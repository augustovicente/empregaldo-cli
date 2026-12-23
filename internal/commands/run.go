package commands

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strings"
)

func cmdRun(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp run start|finish|list ...")
		return ExitErr
	}
	switch args[0] {
	case "start":
		return runStart(args[1:])
	case "finish":
		return runFinish(args[1:])
	case "list":
		return runList(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp run: unknown subcommand %q (want start|finish|list)\n", args[0])
		return ExitErr
	}
}

type runRow struct {
	ID        int    `json:"id"`
	Date      string `json:"date"`
	Kind      string `json:"kind"`
	Target    int    `json:"target"`
	Submitted int    `json:"submitted"`
	Blocked   int    `json:"blocked"`
	Skipped   int    `json:"skipped"`
	Model     string `json:"model"`
	Summary   string `json:"summary"`
}

func runStart(args []string) int {
	fs := flag.NewFlagSet("run start", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	kind := fs.String("kind", "", "run kind: job_applications|job_email_scan|concurso_scan (required)")
	target := fs.Int("target", 0, "target count for this run (e.g. daily application target)")
	model := fs.String("model", "", "model used for this run")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if !contains(validRunKinds, *kind) {
		fmt.Fprintf(os.Stderr, "emp run start: invalid --kind %q (want %s)\n",
			*kind, strings.Join(validRunKinds, "|"))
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
	res, err := tx.Exec(
		`INSERT INTO automation_runs (date, kind, target, model) VALUES (?, ?, ?, ?)`,
		today(), *kind, *target, nullIfEmpty(*model),
	)
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	id, _ := res.LastInsertId()
	if err := auditTx(tx, *actor, "run start", fmt.Sprintf("id=%d kind=%s target=%d", id, *kind, *target)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{"id": id, "date": today(), "kind": *kind, "target": *target})
	}
	fmt.Printf("run %d opened · %s · %s\n", id, today(), *kind)
	return ExitOK
}

func runFinish(args []string) int {
	fs := flag.NewFlagSet("run finish", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	summary := fs.String("summary", "", "free-text run summary")
	idFlag := fs.Int("id", 0, "run id (default: latest run)")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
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

	id := *idFlag
	var kind string
	if id <= 0 {
		err = tx.QueryRow(`SELECT id, kind FROM automation_runs ORDER BY id DESC LIMIT 1`).Scan(&id, &kind)
	} else {
		err = tx.QueryRow(`SELECT id, kind FROM automation_runs WHERE id = ?`, id).Scan(&id, &kind)
	}
	if err == sql.ErrNoRows {
		tx.Rollback()
		fmt.Fprintln(os.Stderr, "emp run finish: no run found — start one with `emp run start`")
		return ExitNotFound
	}
	if err != nil {
		tx.Rollback()
		return fail(err)
	}

	// Counts are computed from the data, never remembered by the caller.
	var submitted, skipped, blocked int
	if err := tx.QueryRow(`
		SELECT COUNT(*) FROM job_applications
		WHERE automation_run_id = ? AND submitted_at IS NOT NULL`, id,
	).Scan(&submitted); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.QueryRow(
		`SELECT COUNT(*) FROM job_applications WHERE automation_run_id = ? AND status = 'skipped'`, id,
	).Scan(&skipped); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.QueryRow(
		`SELECT COUNT(*) FROM job_application_blocks WHERE automation_run_id = ?`, id,
	).Scan(&blocked); err != nil {
		tx.Rollback()
		return fail(err)
	}

	if _, err := tx.Exec(
		`UPDATE automation_runs SET submitted = ?, blocked = ?, skipped = ?, summary = ? WHERE id = ?`,
		submitted, blocked, skipped, nullIfEmpty(*summary), id,
	); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := auditTx(tx, *actor, "run finish",
		fmt.Sprintf("id=%d submitted=%d blocked=%d skipped=%d", id, submitted, blocked, skipped)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"id": id, "kind": kind, "submitted": submitted, "blocked": blocked,
			"skipped": skipped, "summary": *summary,
		})
	}
	fmt.Printf("run %d finished · submitted=%d blocked=%d skipped=%d\n", id, submitted, blocked, skipped)
	return ExitOK
}

func runList(args []string) int {
	fs := flag.NewFlagSet("run list", flag.ContinueOnError)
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

	rows, err := conn.Query(`
		SELECT id, date, kind, COALESCE(target, 0), submitted, blocked, skipped,
		       COALESCE(model, ''), COALESCE(summary, '')
		FROM automation_runs ORDER BY id DESC`)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()

	var out []runRow
	for rows.Next() {
		var r runRow
		if err := rows.Scan(&r.ID, &r.Date, &r.Kind, &r.Target, &r.Submitted, &r.Blocked,
			&r.Skipped, &r.Model, &r.Summary); err != nil {
			return fail(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		if out == nil {
			out = []runRow{}
		}
		return emitJSON(out)
	}
	if len(out) == 0 {
		fmt.Println("no runs")
		return ExitOK
	}
	for _, r := range out {
		fmt.Printf("#%d %s %s · submitted=%d blocked=%d skipped=%d",
			r.ID, r.Date, r.Kind, r.Submitted, r.Blocked, r.Skipped)
		if r.Summary != "" {
			fmt.Printf(" · %s", r.Summary)
		}
		fmt.Println()
	}
	return ExitOK
}
