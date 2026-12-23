package commands

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strings"
)

func cmdLesson(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp lesson add|get ...")
		return ExitErr
	}
	switch args[0] {
	case "add":
		return lessonAdd(args[1:])
	case "get":
		return lessonGet(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp lesson: unknown subcommand %q (want add|get)\n", args[0])
		return ExitErr
	}
}

type lessonRow struct {
	ID     int    `json:"id"`
	ATS    string `json:"ats"`
	Area   string `json:"area"`
	Lesson string `json:"lesson"`
	Hits   int    `json:"hits"`
}

// lessonAdd records an ATS quirk. Re-adding the same lesson for the same ATS
// increments hits instead of duplicating the row.
func lessonAdd(args []string) int {
	fs := flag.NewFlagSet("lesson add", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	ats := fs.String("ats", "", "ATS name (required)")
	area := fs.String("area", "", "form area/field the lesson applies to")
	lesson := fs.String("lesson", "", "the lesson text (required, or pass it as the first argument)")
	hits := fs.Int("hits", 1, "initial hit count")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	text := *lesson
	if fs.NArg() >= 1 {
		text = strings.Join(fs.Args(), " ")
	}
	if strings.TrimSpace(*ats) == "" {
		fmt.Fprintln(os.Stderr, "emp lesson add: --ats is required")
		return ExitErr
	}
	if strings.TrimSpace(text) == "" {
		fmt.Fprintln(os.Stderr, "emp lesson add: lesson text is required (positional or --lesson)")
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

	var id int
	err = tx.QueryRow(`
		SELECT id FROM job_ats_lessons
		WHERE ats = ? AND lesson = ? AND COALESCE(area, '') = COALESCE(?, '')`,
		*ats, text, nullIfEmpty(*area),
	).Scan(&id)
	action := "created"
	switch {
	case err == sql.ErrNoRows:
		res, ierr := tx.Exec(`
			INSERT INTO job_ats_lessons (ats, area, lesson, hits) VALUES (?, ?, ?, ?)`,
			*ats, nullIfEmpty(*area), text, *hits,
		)
		if ierr != nil {
			tx.Rollback()
			return fail(ierr)
		}
		id64, _ := res.LastInsertId()
		id = int(id64)
	case err != nil:
		tx.Rollback()
		return fail(err)
	default:
		// Same lesson seen again: it hit once more.
		if _, err := tx.Exec(`UPDATE job_ats_lessons SET hits = hits + 1 WHERE id = ?`, id); err != nil {
			tx.Rollback()
			return fail(err)
		}
		action = "incremented"
	}

	if err := auditTx(tx, *actor, "lesson add",
		fmt.Sprintf("id=%d action=%s ats=%s", id, action, *ats)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{"id": id, "ats": *ats, "action": action, "lesson": text})
	}
	fmt.Printf("ok lesson #%d · %s · %s\n", id, action, *ats)
	return ExitOK
}

// lessonGet serves lessons back for an ATS (ordered by hits). Read-only: the
// hits counter is maintained by `emp lesson add`.
func lessonGet(args []string) int {
	fs := flag.NewFlagSet("lesson get", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	ats := fs.String("ats", "", "ATS name (required)")
	area := fs.String("area", "", "filter by area")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if strings.TrimSpace(*ats) == "" {
		fmt.Fprintln(os.Stderr, "usage: emp lesson get --ats <ats> [--area <area>] [--json]")
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	query := `
		SELECT id, ats, COALESCE(area, ''), lesson, hits
		FROM job_ats_lessons WHERE LOWER(ats) = LOWER(?)`
	params := []any{*ats}
	if *area != "" {
		query += ` AND COALESCE(area, '') = ?`
		params = append(params, *area)
	}
	query += ` ORDER BY hits DESC, id`

	rows, err := conn.Query(query, params...)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()

	var out []lessonRow
	for rows.Next() {
		var r lessonRow
		if err := rows.Scan(&r.ID, &r.ATS, &r.Area, &r.Lesson, &r.Hits); err != nil {
			return fail(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	// "not found" is a real outcome and looks the same in both modes: exit 2,
	// with an empty JSON array on stdout when --json. JSON callers get a
	// parseable result instead of having to special-case an error, and the
	// exit code still distinguishes "no lessons" from an empty-but-successful
	// read elsewhere.
	if len(out) == 0 {
		if *jsonOut {
			emitJSON([]lessonRow{})
		} else {
			fmt.Fprintf(os.Stderr, "emp lesson: no lessons for ats %q\n", *ats)
		}
		return ExitNotFound
	}
	if *jsonOut {
		return emitJSON(out)
	}
	for _, r := range out {
		line := fmt.Sprintf("#%d [%d hits] %s · %s", r.ID, r.Hits, r.ATS, r.Lesson)
		if r.Area != "" {
			line += " · area: " + r.Area
		}
		fmt.Println(line)
	}
	return ExitOK
}
