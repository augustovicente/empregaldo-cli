package commands

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strings"
)

func cmdSource(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp source list|add ...")
		return ExitErr
	}
	switch args[0] {
	case "list":
		return sourceList(args[1:])
	case "add":
		return sourceAdd(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp source: unknown subcommand %q (want list|add)\n", args[0])
		return ExitErr
	}
}

type sourceRow struct {
	Name         string `json:"name"`
	Kind         string `json:"kind"`
	Applications int    `json:"applications"`
	Responses    int    `json:"responses"`
}

// sourceAdd registers a job source (board, newsletter, referral, …).
// Counters are maintained by the CLI: applications++ on submit,
// responses++ on the first recruiter reply per application.
func sourceAdd(args []string) int {
	fs := flag.NewFlagSet("source add", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	name := fs.String("name", "", "source name (required)")
	kind := fs.String("kind", "apply", "apply|discovery")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if strings.TrimSpace(*name) == "" {
		fmt.Fprintln(os.Stderr, "emp source add: --name is required")
		return ExitErr
	}
	if *kind != "apply" && *kind != "discovery" {
		fmt.Fprintf(os.Stderr, "emp source add: invalid --kind %q (want apply|discovery)\n", *kind)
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
	var existing int
	err = tx.QueryRow(`SELECT 1 FROM job_sources WHERE name = ?`, *name).Scan(&existing)
	if err == nil {
		tx.Rollback()
		if *jsonOut {
			encodeJSON(policyResult{
				Input: *name, Kind: "source", Allowed: false,
				Reason: "duplicate", Detail: "source already registered: " + *name,
			})
			return ExitConflict
		}
		fmt.Printf("DUP: source already registered: %s\n", *name)
		return ExitConflict
	}
	if err != sql.ErrNoRows {
		tx.Rollback()
		return fail(err)
	}
	if _, err := tx.Exec(
		`INSERT INTO job_sources (name, kind, applications, responses) VALUES (?, ?, 0, 0)`,
		*name, *kind,
	); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := auditTx(tx, *actor, "source add", fmt.Sprintf("name=%s kind=%s", *name, *kind)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{"name": *name, "kind": *kind, "applications": 0, "responses": 0})
	}
	fmt.Printf("ok source %s (%s)\n", *name, *kind)
	return ExitOK
}

func sourceList(args []string) int {
	fs := flag.NewFlagSet("source list", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	kind := fs.String("kind", "", "filter by kind: apply|discovery")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if *kind != "" && *kind != "apply" && *kind != "discovery" {
		fmt.Fprintf(os.Stderr, "emp source list: invalid --kind %q\n", *kind)
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	query := `SELECT name, kind, applications, responses FROM job_sources WHERE 1 = 1`
	var params []any
	if *kind != "" {
		query += ` AND kind = ?`
		params = append(params, *kind)
	}
	query += ` ORDER BY applications DESC, name`

	rows, err := conn.Query(query, params...)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()

	var out []sourceRow
	for rows.Next() {
		var r sourceRow
		if err := rows.Scan(&r.Name, &r.Kind, &r.Applications, &r.Responses); err != nil {
			return fail(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		if out == nil {
			out = []sourceRow{}
		}
		return emitJSON(out)
	}
	if len(out) == 0 {
		fmt.Println("no sources")
		return ExitOK
	}
	for _, r := range out {
		fmt.Printf("%s (%s) · %d applications · %d responses\n",
			r.Name, r.Kind, r.Applications, r.Responses)
	}
	return ExitOK
}
