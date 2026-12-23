package commands

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strings"
)

func cmdApp(args []string) int {
	if len(args) == 0 {
		printAppUsage(os.Stderr)
		return ExitErr
	}
	if isHelp(args) {
		printAppUsage(os.Stdout)
		return ExitOK
	}
	switch args[0] {
	case "check":
		return appCheck(args[1:])
	case "add":
		return appAdd(args[1:])
	case "submit":
		return appSubmit(args[1:])
	case "block":
		return appBlock(args[1:])
	case "skip":
		return appSkip(args[1:])
	case "status":
		return appStatus(args[1:])
	case "reject":
		return appReject(args[1:])
	case "list":
		return appList(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp app: unknown subcommand %q (want check|add|submit|block|skip|status|reject|list)\n", args[0])
		return ExitErr
	}
}

// printAppUsage lists the app subcommands, including the owner-facing
// status/reject pair. Kept next to cmdApp so help and dispatch never drift.
func printAppUsage(w *os.File) {
	fmt.Fprint(w, `usage: emp app <subcommand> [flags]

Subcommands:
  check <url|company>    dedup, cooling and exclusion gate (read-only)
  add                    record a prepared application (--url required)
  submit                 submit an application (--url required)
  block                  block a URL (--url and --reason required)
  skip                   skip an application (--url required)
  status <id> <status>   change one application's status
  reject <id>            shortcut for: status <id> rejected
  list                   list applications

Statuses: prepared|submitted|blocked|skipped|rejected|interview|offer|withdrawn

list flags:
  --status <s>  --company <name>  --since YYYY-MM-DD  --today
  --limit N     --compact        --json
`)
}

// policyResult is the machine-readable answer of `emp app check`.
type policyResult struct {
	Input   string `json:"input"`
	Kind    string `json:"kind"` // url | company
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason,omitempty"` // duplicate | cooling | excluded
	Detail  string `json:"detail,omitempty"`
	URLHash string `json:"url_hash,omitempty"`
}

// checkPolicy runs the dedup + cooling + exclusion gate for a URL or company
// name. It never mutates anything.
func checkPolicy(conn *sql.DB, input string) (policyResult, error) {
	res := policyResult{Input: input}
	if isURL(input) {
		res.Kind = "url"
		res.URLHash = urlHash(input)
		var (
			id      int
			status  string
			company sql.NullString
			role    sql.NullString
			subAt   sql.NullString
		)
		err := conn.QueryRow(`
			SELECT a.id, a.status, a.role, a.submitted_at, c.name
			FROM job_applications a
			LEFT JOIN job_companies c ON c.id = a.job_company_id
			WHERE a.url_hash = ?`, res.URLHash,
		).Scan(&id, &status, &role, &subAt, &company)
		switch {
		case err == sql.ErrNoRows:
			res.Allowed = true
			return res, nil
		case err != nil:
			return res, err
		}
		detail := fmt.Sprintf("already applied: #%d status=%s", id, status)
		if company.Valid && company.String != "" {
			detail += " company=" + company.String
		}
		if role.Valid && role.String != "" {
			detail += " role=" + role.String
		}
		if subAt.Valid && subAt.String != "" {
			detail += " submitted_at=" + subAt.String
		}
		res.Reason, res.Detail = "duplicate", detail
		return res, nil
	}

	res.Kind = "company"
	name := strings.ToLower(strings.TrimSpace(input))
	if neverApplyTo(conn)[name] {
		res.Reason = "excluded"
		res.Detail = fmt.Sprintf("%s is in profile preference rules.never_apply_to", input)
		return res, nil
	}
	var cooling sql.NullString
	err := conn.QueryRow(
		`SELECT cooling_until FROM job_companies WHERE LOWER(name) = ?`, name,
	).Scan(&cooling)
	if err == sql.ErrNoRows {
		res.Allowed = true
		return res, nil
	}
	if err != nil {
		return res, err
	}
	if cooling.Valid && cooling.String != "" && cooling.String >= today() {
		res.Reason = "cooling"
		res.Detail = fmt.Sprintf("%s is cooling until %s", input, cooling.String)
		return res, nil
	}
	res.Allowed = true
	return res, nil
}

// gate enforces the policy for a write: returns the exit code to use (0 to
// proceed) after printing the conflict.
func gate(res policyResult, jsonOut bool) int {
	if res.Allowed {
		return ExitOK
	}
	if jsonOut {
		encodeJSON(res)
	} else {
		switch res.Reason {
		case "duplicate":
			fmt.Printf("DUP: %s\n", res.Detail)
		case "cooling":
			fmt.Printf("COOLING: %s\n", res.Detail)
		case "excluded":
			fmt.Printf("EXCLUDED: %s\n", res.Detail)
		}
	}
	return ExitConflict
}

func appCheck(args []string) int {
	fs := flag.NewFlagSet("app check", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: emp app check <url|company> [--json]")
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	res, err := checkPolicy(conn, fs.Arg(0))
	if err != nil {
		return fail(err)
	}
	if res.Allowed {
		if *jsonOut {
			return emitJSON(res)
		}
		fmt.Printf("OK: %s — clear to apply\n", res.Input)
		return ExitOK
	}
	return gate(res, *jsonOut)
}

type appFlags struct {
	home     string
	company  string
	role     string
	url      string
	source   string
	ats      string
	pack     string
	status   string
	location string
	notes    string
	run      int
	actor    string
	jsonOut  bool
	fs       *flag.FlagSet
}

func newAppFlags(name string, defaultStatus string) *appFlags {
	a := &appFlags{status: defaultStatus, run: 0}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	a.fs = fs
	fs.StringVar(&a.home, "home", "", "base directory for data/ (default: current directory)")
	fs.StringVar(&a.company, "company", "", "company name")
	fs.StringVar(&a.role, "role", "", "job role/title")
	fs.StringVar(&a.url, "url", "", "application URL (dedup key)")
	fs.StringVar(&a.source, "source", "", "job source name")
	fs.StringVar(&a.ats, "ats", "", "ATS name")
	fs.StringVar(&a.pack, "pack", "", "pack directory")
	fs.StringVar(&a.status, "status", defaultStatus, "application status")
	fs.StringVar(&a.location, "location", "", "location")
	fs.StringVar(&a.notes, "notes", "", "free-text notes")
	fs.IntVar(&a.run, "run", 0, "automation run id (default: latest run)")
	fs.StringVar(&a.actor, "actor", DefaultActor, "who is writing, recorded in audit_log")
	fs.BoolVar(&a.jsonOut, "json", false, "machine-readable output")
	return a
}

// ensureCompany returns the id of the company row, creating it if needed.
// Lookup is case-insensitive so "Acme" and "acme" never become two rows.
func ensureCompany(tx *sql.Tx, name string) (int, error) {
	name = strings.TrimSpace(name)
	var id int
	err := tx.QueryRow(`SELECT id FROM job_companies WHERE LOWER(name) = LOWER(?)`, name).Scan(&id)
	if err == nil {
		return id, nil
	}
	if err != sql.ErrNoRows {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO job_companies (name) VALUES (?)`, name)
	if err != nil {
		return 0, err
	}
	id64, err := res.LastInsertId()
	return int(id64), err
}

// latestRunID returns the most recent automation run id, or NULL.
func latestRunID(tx *sql.Tx) sql.NullInt64 {
	var id sql.NullInt64
	_ = tx.QueryRow(`SELECT id FROM automation_runs ORDER BY id DESC LIMIT 1`).Scan(&id)
	return id
}

func appAdd(args []string) int {
	a := newAppFlags("app add", "prepared")
	if err := parseInterspersed(a.fs, args); err != nil {
		return exitFor(err)
	}
	if a.url == "" {
		fmt.Fprintln(os.Stderr, "emp app add: --url is required (it is the dedup key)")
		return ExitErr
	}
	if !contains(validStatuses, a.status) {
		fmt.Fprintf(os.Stderr, "emp app add: invalid --status %q\n", a.status)
		return ExitErr
	}

	conn, _, err := openDB(a.home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	// Dedup gate on the URL, plus cooling/exclusion when a company is known.
	res, err := checkPolicy(conn, a.url)
	if err != nil {
		return fail(err)
	}
	if code := gate(res, a.jsonOut); code != ExitOK {
		return code
	}
	if a.company != "" {
		res, err = checkPolicy(conn, a.company)
		if err != nil {
			return fail(err)
		}
		if code := gate(res, a.jsonOut); code != ExitOK {
			return code
		}
	}

	hash := urlHash(a.url)
	tx, err := conn.Begin()
	if err != nil {
		return fail(err)
	}
	var companyID sql.NullInt64
	if a.company != "" {
		id, err := ensureCompany(tx, a.company)
		if err != nil {
			tx.Rollback()
			return fail(err)
		}
		companyID = sql.NullInt64{Int64: int64(id), Valid: true}
	}
	runID := a.run
	if runID <= 0 {
		if r := latestRunID(tx); r.Valid {
			runID = int(r.Int64)
		}
	}
	var runArg any
	if runID > 0 {
		runArg = runID
	}
	res2, err := tx.Exec(`
		INSERT INTO job_applications
			(job_company_id, role, location, url, url_hash, source, ats, pack_dir,
			 status, automation_run_id, notes)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		companyID, nullIfEmpty(a.role), nullIfEmpty(a.location), a.url, hash,
		nullIfEmpty(a.source), nullIfEmpty(a.ats), nullIfEmpty(a.pack),
		a.status, runArg, nullIfEmpty(a.notes),
	)
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	id, _ := res2.LastInsertId()
	if _, err := tx.Exec(
		`INSERT INTO job_application_events (job_application_id, at, kind, detail) VALUES (?, ?, 'note', ?)`,
		id, now(), "added with status="+a.status,
	); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := auditTx(tx, a.actor, "app add",
		fmt.Sprintf("id=%d status=%s url_hash=%s company=%s role=%s", id, a.status, hash, a.company, a.role)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if a.jsonOut {
		return emitJSON(map[string]any{
			"id": id, "url_hash": hash, "status": a.status, "company": a.company, "role": a.role,
		})
	}
	fmt.Printf("ok #%d · %s · %s\n", id, a.status, a.company)
	return ExitOK
}

func appSubmit(args []string) int {
	a := newAppFlags("app submit", "submitted")
	if err := parseInterspersed(a.fs, args); err != nil {
		return exitFor(err)
	}
	if a.url == "" {
		fmt.Fprintln(os.Stderr, "emp app submit: --url is required (it is the dedup key)")
		return ExitErr
	}

	conn, _, err := openDB(a.home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	hash := urlHash(a.url)

	// Policy gate: never re-submit a URL; never submit into a cooling or
	// excluded company.
	var existingStatus string
	var existingID int
	err = conn.QueryRow(`SELECT id, status FROM job_applications WHERE url_hash = ?`, hash).
		Scan(&existingID, &existingStatus)
	switch {
	case err == sql.ErrNoRows:
		if a.company != "" {
			res, perr := checkPolicy(conn, a.company)
			if perr != nil {
				return fail(perr)
			}
			if code := gate(res, a.jsonOut); code != ExitOK {
				return code
			}
		}
	case err != nil:
		return fail(err)
	case existingStatus == "submitted":
		res := policyResult{
			Input: a.url, Kind: "url", Allowed: false, Reason: "duplicate", URLHash: hash,
			Detail: fmt.Sprintf("already submitted: #%d", existingID),
		}
		return gate(res, a.jsonOut)
	}
	exists := err == nil

	tx, err := conn.Begin()
	if err != nil {
		return fail(err)
	}

	var companyID sql.NullInt64
	if a.company != "" {
		id, err := ensureCompany(tx, a.company)
		if err != nil {
			tx.Rollback()
			return fail(err)
		}
		companyID = sql.NullInt64{Int64: int64(id), Valid: true}
	}
	runID := a.run
	if runID <= 0 {
		if r := latestRunID(tx); r.Valid {
			runID = int(r.Int64)
		}
	}
	var runArg any
	if runID > 0 {
		runArg = runID
	}

	var id int64
	if exists {
		// Transition an existing (e.g. prepared) application to submitted.
		if _, err := tx.Exec(`
			UPDATE job_applications
			SET status = 'submitted', submitted_at = ?,
				automation_run_id = COALESCE(?, automation_run_id),
				source = COALESCE(NULLIF(source, ''), NULLIF(?, ''))
			WHERE id = ?`,
			now(), runArg, a.source, existingID,
		); err != nil {
			tx.Rollback()
			return fail(err)
		}
		id = int64(existingID)
	} else {
		res2, err := tx.Exec(`
			INSERT INTO job_applications
				(job_company_id, role, location, url, url_hash, source, ats, pack_dir,
				 status, submitted_at, automation_run_id, notes)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, 'submitted', ?, ?, ?)`,
			companyID, nullIfEmpty(a.role), nullIfEmpty(a.location), a.url, hash,
			nullIfEmpty(a.source), nullIfEmpty(a.ats), nullIfEmpty(a.pack),
			now(), runArg, nullIfEmpty(a.notes),
		)
		if err != nil {
			tx.Rollback()
			return fail(err)
		}
		id, _ = res2.LastInsertId()
	}
	if _, err := tx.Exec(
		`INSERT INTO job_application_events (job_application_id, at, kind, detail) VALUES (?, ?, 'submitted', ?)`,
		id, now(), runDetail(runID),
	); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if a.source != "" {
		if _, err := tx.Exec(`
			INSERT INTO job_sources (name, kind, applications, responses)
			VALUES (?, 'apply', 1, 0)
			ON CONFLICT(name) DO UPDATE SET applications = applications + 1`,
			a.source,
		); err != nil {
			tx.Rollback()
			return fail(err)
		}
	}
	if err := auditTx(tx, a.actor, "app submit",
		fmt.Sprintf("id=%d url_hash=%s source=%s run=%d", id, hash, a.source, runID)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if a.jsonOut {
		return emitJSON(map[string]any{
			"id": id, "url_hash": hash, "status": "submitted", "run": runID,
		})
	}
	fmt.Printf("ok #%d · submitted · run %d\n", id, runID)
	return ExitOK
}

func appBlock(args []string) int {
	fs := flag.NewFlagSet("app block", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	url := fs.String("url", "", "application URL (required)")
	reason := fs.String("reason", "", "block reason (required)")
	ats := fs.String("ats", "", "ATS name")
	run := fs.Int("run", 0, "automation run id (default: latest run)")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if *url == "" {
		fmt.Fprintln(os.Stderr, "emp app block: --url is required")
		return ExitErr
	}
	if *reason == "" {
		fmt.Fprintln(os.Stderr, "emp app block: --reason is required")
		return ExitErr
	}
	if !contains(validBlockReason, *reason) {
		fmt.Fprintf(os.Stderr, "emp app block: invalid --reason %q (want %s)\n",
			*reason, strings.Join(validBlockReason, "|"))
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	hash := urlHash(*url)
	tx, err := conn.Begin()
	if err != nil {
		return fail(err)
	}
	runID := *run
	if runID <= 0 {
		if r := latestRunID(tx); r.Valid {
			runID = int(r.Int64)
		}
	}
	var runArg any
	if runID > 0 {
		runArg = runID
	}
	if _, err := tx.Exec(`
		INSERT INTO job_application_blocks (automation_run_id, url_hash, reason, ats, resolved)
		VALUES (?, ?, ?, ?, 0)`,
		runArg, hash, *reason, nullIfEmpty(*ats),
	); err != nil {
		tx.Rollback()
		return fail(err)
	}

	var appID int
	err = tx.QueryRow(`SELECT id FROM job_applications WHERE url_hash = ?`, hash).Scan(&appID)
	appExists := err == nil
	if err != nil && err != sql.ErrNoRows {
		tx.Rollback()
		return fail(err)
	}
	if appExists {
		if _, err := tx.Exec(`UPDATE job_applications SET status = 'blocked' WHERE id = ?`, appID); err != nil {
			tx.Rollback()
			return fail(err)
		}
		if _, err := tx.Exec(
			`INSERT INTO job_application_events (job_application_id, at, kind, detail) VALUES (?, ?, 'blocked', ?)`,
			appID, now(), *reason,
		); err != nil {
			tx.Rollback()
			return fail(err)
		}
	}
	if err := auditTx(tx, *actor, "app block",
		fmt.Sprintf("url_hash=%s reason=%s ats=%s app_id=%s", hash, *reason, *ats, optionalInt(appExists, appID))); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"url_hash": hash, "reason": *reason, "app_id": appIDIf(appExists, appID), "updated_application": appExists,
		})
	}
	if appExists {
		fmt.Printf("blocked · reason stored · application #%d marked blocked\n", appID)
	} else {
		fmt.Println("blocked · reason stored · no application row for this URL")
	}
	return ExitOK
}

func appSkip(args []string) int {
	fs := flag.NewFlagSet("app skip", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	url := fs.String("url", "", "application URL (required)")
	company := fs.String("company", "", "company name")
	role := fs.String("role", "", "job role/title")
	reason := fs.String("reason", "", "skip reason")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if *url == "" {
		fmt.Fprintln(os.Stderr, "emp app skip: --url is required")
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	hash := urlHash(*url)
	tx, err := conn.Begin()
	if err != nil {
		return fail(err)
	}

	var id int64
	var appID int
	err = tx.QueryRow(`SELECT id FROM job_applications WHERE url_hash = ?`, hash).Scan(&appID)
	switch {
	case err == sql.ErrNoRows:
		var companyID sql.NullInt64
		if *company != "" {
			cid, cerr := ensureCompany(tx, *company)
			if cerr != nil {
				tx.Rollback()
				return fail(cerr)
			}
			companyID = sql.NullInt64{Int64: int64(cid), Valid: true}
		}
		runID := latestRunID(tx)
		notes := nullIfEmpty(*reason)
		res, ierr := tx.Exec(`
			INSERT INTO job_applications (job_company_id, role, url, url_hash, status, automation_run_id, notes)
			VALUES (?, ?, ?, ?, 'skipped', ?, ?)`,
			companyID, nullIfEmpty(*role), *url, hash, runID, notes,
		)
		if ierr != nil {
			tx.Rollback()
			return fail(ierr)
		}
		id, _ = res.LastInsertId()
		detail := "added with status=skipped"
		if *reason != "" {
			detail += " reason=" + *reason
		}
		if _, err := tx.Exec(
			`INSERT INTO job_application_events (job_application_id, at, kind, detail) VALUES (?, ?, 'note', ?)`,
			id, now(), detail,
		); err != nil {
			tx.Rollback()
			return fail(err)
		}
	case err != nil:
		tx.Rollback()
		return fail(err)
	default:
		id = int64(appID)
		if _, err := tx.Exec(`UPDATE job_applications SET status = 'skipped' WHERE id = ?`, appID); err != nil {
			tx.Rollback()
			return fail(err)
		}
		detail := "→ skipped"
		if *reason != "" {
			detail += " reason=" + *reason
		}
		if _, err := tx.Exec(
			`INSERT INTO job_application_events (job_application_id, at, kind, detail) VALUES (?, ?, 'status_change', ?)`,
			appID, now(), detail,
		); err != nil {
			tx.Rollback()
			return fail(err)
		}
	}
	if err := auditTx(tx, *actor, "app skip", fmt.Sprintf("id=%d url_hash=%s reason=%s", id, hash, *reason)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{"id": id, "status": "skipped", "url_hash": hash})
	}
	fmt.Printf("ok #%d · skipped\n", id)
	return ExitOK
}

func appStatus(args []string) int {
	fs := flag.NewFlagSet("app status", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: emp app status <id> <status> [--actor <name>]")
		return ExitErr
	}
	var id int
	if _, err := fmt.Sscanf(fs.Arg(0), "%d", &id); err != nil {
		fmt.Fprintf(os.Stderr, "emp app status: invalid id %q\n", fs.Arg(0))
		return ExitErr
	}
	newStatus := fs.Arg(1)
	if !contains(validStatuses, newStatus) {
		fmt.Fprintf(os.Stderr, "emp app status: invalid status %q (want %s)\n",
			newStatus, strings.Join(validStatuses, "|"))
		return ExitErr
	}
	return setAppStatus(*home, *actor, *jsonOut, id, newStatus)
}

// appReject is the owner-facing shortcut for `app status <id> rejected`.
func appReject(args []string) int {
	fs := flag.NewFlagSet("app reject", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: emp app reject <id> [--actor <name>] [--json]")
		return ExitErr
	}
	var id int
	if _, err := fmt.Sscanf(fs.Arg(0), "%d", &id); err != nil {
		fmt.Fprintf(os.Stderr, "emp app reject: invalid id %q\n", fs.Arg(0))
		return ExitErr
	}
	return setAppStatus(*home, *actor, *jsonOut, id, "rejected")
}

// setAppStatus applies one status transition to an application: the status
// update, a status_change event and the audit_log row, atomically. Shared by
// `app status` and the `app reject` shortcut.
func setAppStatus(home, actor string, jsonOut bool, id int, newStatus string) int {
	conn, _, err := openDB(home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	tx, err := conn.Begin()
	if err != nil {
		return fail(err)
	}
	var oldStatus string
	err = tx.QueryRow(`SELECT status FROM job_applications WHERE id = ?`, id).Scan(&oldStatus)
	if err == sql.ErrNoRows {
		tx.Rollback()
		fmt.Fprintf(os.Stderr, "emp app: application not found: #%d\n", id)
		return ExitNotFound
	}
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	if oldStatus == newStatus {
		tx.Rollback()
		if jsonOut {
			return emitJSON(map[string]any{"id": id, "status": newStatus, "changed": false})
		}
		fmt.Printf("#%d already %s\n", id, newStatus)
		return ExitOK
	}
	if _, err := tx.Exec(`UPDATE job_applications SET status = ? WHERE id = ?`, newStatus, id); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if _, err := tx.Exec(
		`INSERT INTO job_application_events (job_application_id, at, kind, detail) VALUES (?, ?, 'status_change', ?)`,
		id, now(), fmt.Sprintf("%s → %s", oldStatus, newStatus),
	); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := auditTx(tx, actor, "app status", fmt.Sprintf("id=%d %s → %s", id, oldStatus, newStatus)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if jsonOut {
		return emitJSON(map[string]any{"id": id, "status": newStatus, "changed": true})
	}
	fmt.Printf("ok #%d · %s → %s\n", id, oldStatus, newStatus)
	return ExitOK
}

type appRow struct {
	ID          int    `json:"id"`
	Company     string `json:"company"`
	Role        string `json:"role"`
	URL         string `json:"url"`
	Source      string `json:"source"`
	ATS         string `json:"ats"`
	Status      string `json:"status"`
	SubmittedAt string `json:"submitted_at"`
	PackDir     string `json:"pack_dir"`
	Notes       string `json:"notes"`
	// Date is the effective date used by --since/--today and --compact: the
	// submitted date, else the created date (first recorded event). It stays
	// out of the JSON so the existing --json contract is unchanged.
	Date string `json:"-"`
}

// appDateExpr resolves the date an application is counted under: its
// submission date, falling back to the created date (the first event row,
// written when the application is created). YYYY-MM-DD, empty when unknown.
const appDateExpr = `substr(COALESCE(NULLIF(a.submitted_at, ''), (
		SELECT MIN(e.at) FROM job_application_events e
		WHERE e.job_application_id = a.id), ''), 1, 10)`

func appList(args []string) int {
	fs := flag.NewFlagSet("app list", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	status := fs.String("status", "", "filter by status")
	company := fs.String("company", "", "filter by company (case-insensitive)")
	since := fs.String("since", "", "only applications on/after this date YYYY-MM-DD (submitted_at, else created date)")
	todayFlag := fs.Bool("today", false, "shortcut for --since <today>")
	limit := fs.Int("limit", 0, "maximum number of rows (default: all)")
	compact := fs.Bool("compact", false, "one line per application: date · company · role · status (text output)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if *status != "" && !contains(validStatuses, *status) {
		fmt.Fprintf(os.Stderr, "emp app list: invalid --status %q\n", *status)
		return ExitErr
	}
	if *since != "" && *todayFlag {
		fmt.Fprintln(os.Stderr, "emp app list: --since and --today are mutually exclusive")
		return ExitErr
	}
	if *since != "" && !validDate(*since) {
		fmt.Fprintf(os.Stderr, "emp app list: invalid --since %q (want YYYY-MM-DD)\n", *since)
		return ExitErr
	}
	if *limit < 0 {
		fmt.Fprintln(os.Stderr, "emp app list: --limit must be >= 0")
		return ExitErr
	}
	sinceDate := *since
	if *todayFlag {
		sinceDate = today()
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	query := `
		SELECT a.id, COALESCE(c.name, ''), COALESCE(a.role, ''), COALESCE(a.url, ''),
		       COALESCE(a.source, ''), COALESCE(a.ats, ''), a.status,
		       COALESCE(a.submitted_at, ''), COALESCE(a.pack_dir, ''), COALESCE(a.notes, ''),
		       ` + appDateExpr + `
		FROM job_applications a
		LEFT JOIN job_companies c ON c.id = a.job_company_id
		WHERE 1 = 1`
	var params []any
	if *status != "" {
		query += ` AND a.status = ?`
		params = append(params, *status)
	}
	if *company != "" {
		query += ` AND LOWER(COALESCE(c.name, '')) = LOWER(?)`
		params = append(params, *company)
	}
	if sinceDate != "" {
		query += ` AND ` + appDateExpr + ` >= ?`
		params = append(params, sinceDate)
	}
	query += ` ORDER BY a.id DESC`
	if *limit > 0 {
		query += ` LIMIT ?`
		params = append(params, *limit)
	}

	rows, err := conn.Query(query, params...)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()

	var out []appRow
	for rows.Next() {
		var r appRow
		if err := rows.Scan(&r.ID, &r.Company, &r.Role, &r.URL, &r.Source, &r.ATS,
			&r.Status, &r.SubmittedAt, &r.PackDir, &r.Notes, &r.Date); err != nil {
			return fail(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		if out == nil {
			out = []appRow{}
		}
		return emitJSON(out)
	}
	if len(out) == 0 {
		fmt.Println("no applications")
		return ExitOK
	}
	if *compact {
		for _, r := range out {
			fmt.Printf("%s · %s · %s · %s\n", orDash(r.Date), orDash(r.Company), orDash(r.Role), r.Status)
		}
		return ExitOK
	}
	for _, r := range out {
		line := fmt.Sprintf("#%d %s · %s", r.ID, r.Status, r.Company)
		if r.Role != "" {
			line += " — " + r.Role
		}
		if r.SubmittedAt != "" {
			line += " · " + r.SubmittedAt
		}
		if r.URL != "" {
			line += " · " + r.URL
		}
		fmt.Println(line)
	}
	return ExitOK
}

// orDash keeps compact lines column-aligned when a field is empty.
func orDash(s string) string {
	if strings.TrimSpace(s) == "" {
		return "-"
	}
	return s
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
}

func runDetail(runID int) string {
	if runID <= 0 {
		return "run=-"
	}
	return fmt.Sprintf("run=%d", runID)
}

func appIDIf(ok bool, id int) any {
	if !ok {
		return nil
	}
	return id
}

func optionalInt(ok bool, id int) string {
	if !ok {
		return "-"
	}
	return fmt.Sprint(id)
}
