package commands

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strings"
)

func cmdEmail(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp email log|list ...")
		return ExitErr
	}
	switch args[0] {
	case "log":
		return emailLog(args[1:])
	case "list":
		return emailList(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp email: unknown subcommand %q (want log|list)\n", args[0])
		return ExitErr
	}
}

type emailRow struct {
	ID            int    `json:"id"`
	MessageID     string `json:"message_id"`
	At            string `json:"at"`
	From          string `json:"from"`
	Company       string `json:"company"`
	ApplicationID int    `json:"application_id"`
	Kind          string `json:"kind"`
	ActionNeeded  bool   `json:"action_needed"`
	ApprovalState string `json:"approval_state"`
	Archived      bool   `json:"archived"`
}

// emailLog records one classified recruiter email in a single transaction.
// When the mail is linked to an application and counts as a response, the
// source's response counter is bumped the first time that application hears
// back (message_id UNIQUE makes re-logging the same mail a conflict).
func emailLog(args []string) int {
	fs := flag.NewFlagSet("email log", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	messageID := fs.String("message-id", "", "mail message id (required, unique)")
	at := fs.String("at", "", "timestamp RFC3339 (default: now)")
	from := fs.String("from", "", "sender address")
	company := fs.String("company", "", "company name")
	appID := fs.Int("app", 0, "linked application id (optional)")
	kind := fs.String("kind", "", "interview_invite|recruiter_question|test|rejection|confirmation|other (required)")
	actionNeeded := fs.Bool("action-needed", false, "needs owner action/approval")
	approvalState := fs.String("approval-state", "", "approval state text")
	archived := fs.Bool("archived", false, "already archived")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}

	if strings.TrimSpace(*messageID) == "" {
		fmt.Fprintln(os.Stderr, "emp email log: --message-id is required")
		return ExitErr
	}
	if !contains(validEmailKinds, *kind) {
		fmt.Fprintf(os.Stderr, "emp email log: invalid --kind %q (want %s)\n",
			*kind, strings.Join(validEmailKinds, "|"))
		return ExitErr
	}
	when := *at
	if when == "" {
		when = now()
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

	// Duplicate message_id is a conflict, not a silent overwrite.
	var dup int
	err = tx.QueryRow(`SELECT 1 FROM job_application_emails WHERE message_id = ?`, *messageID).Scan(&dup)
	if err == nil {
		tx.Rollback()
		if *jsonOut {
			encodeJSON(policyResult{
				Input: *messageID, Kind: "message_id", Allowed: false,
				Reason: "duplicate", Detail: "message already logged: " + *messageID,
			})
			return ExitConflict
		}
		fmt.Printf("DUP: message already logged: %s\n", *messageID)
		return ExitConflict
	}
	if err != sql.ErrNoRows {
		tx.Rollback()
		return fail(err)
	}

	var appSource sql.NullString
	if *appID > 0 {
		err = tx.QueryRow(`SELECT COALESCE(source, '') FROM job_applications WHERE id = ?`, *appID).Scan(&appSource)
		if err == sql.ErrNoRows {
			tx.Rollback()
			fmt.Fprintf(os.Stderr, "emp email log: application not found: #%d\n", *appID)
			return ExitNotFound
		}
		if err != nil {
			tx.Rollback()
			return fail(err)
		}
	}

	res, err := tx.Exec(`
		INSERT INTO job_application_emails
			(message_id, at, from_addr, company, job_application_id, kind,
			 action_needed, approval_state, archived)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		*messageID, when, nullIfEmpty(*from), nullIfEmpty(*company),
		nullableID(*appID), *kind, boolInt(*actionNeeded),
		nullIfEmpty(*approvalState), boolInt(*archived),
	)
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	id, _ := res.LastInsertId()

	if *appID > 0 {
		// Count the response once per application: the first response-kind
		// mail bumps job_sources.responses for the application's source.
		if isResponseKind(*kind) {
			var prior int
			if err := tx.QueryRow(`
				SELECT COUNT(*) FROM job_application_emails
				WHERE job_application_id = ? AND message_id != ?
				  AND kind IN ('interview_invite', 'recruiter_question', 'test', 'rejection')`,
				*appID, *messageID,
			).Scan(&prior); err != nil {
				tx.Rollback()
				return fail(err)
			}
			if prior == 0 && appSource.Valid && appSource.String != "" {
				if _, err := tx.Exec(
					`UPDATE job_sources SET responses = responses + 1 WHERE name = ?`,
					appSource.String,
				); err != nil {
					tx.Rollback()
					return fail(err)
				}
			}
		}
		// An email is activity: record it so the stats window sees it.
		if _, err := tx.Exec(
			`INSERT INTO job_application_events (job_application_id, at, kind, detail) VALUES (?, ?, 'email_in', ?)`,
			*appID, when, *kind,
		); err != nil {
			tx.Rollback()
			return fail(err)
		}
	}

	if err := auditTx(tx, *actor, "email log",
		fmt.Sprintf("message_id=%s kind=%s app_id=%d action_needed=%t",
			*messageID, *kind, *appID, *actionNeeded)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"id": id, "message_id": *messageID, "kind": *kind, "application_id": *appID,
			"action_needed": *actionNeeded,
		})
	}
	fmt.Printf("ok email #%d · %s · %s\n", id, *kind, *messageID)
	return ExitOK
}

func emailList(args []string) int {
	fs := flag.NewFlagSet("email list", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	actionNeeded := fs.Bool("action-needed", false, "only mails that need action and are not archived")
	kind := fs.String("kind", "", "filter by kind")
	company := fs.String("company", "", "filter by company (case-insensitive)")
	appID := fs.Int("app", 0, "filter by application id")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	query := `
		SELECT id, message_id, at, COALESCE(from_addr, ''), COALESCE(company, ''),
		       COALESCE(job_application_id, 0), kind, action_needed,
		       COALESCE(approval_state, ''), archived
		FROM job_application_emails WHERE 1 = 1`
	var params []any
	if *actionNeeded {
		query += ` AND action_needed = 1 AND archived = 0`
	}
	if *kind != "" {
		query += ` AND kind = ?`
		params = append(params, *kind)
	}
	if *company != "" {
		query += ` AND LOWER(COALESCE(company, '')) = LOWER(?)`
		params = append(params, *company)
	}
	if *appID > 0 {
		query += ` AND job_application_id = ?`
		params = append(params, *appID)
	}
	query += ` ORDER BY at DESC, id DESC`

	rows, err := conn.Query(query, params...)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()

	var out []emailRow
	for rows.Next() {
		var (
			r        emailRow
			actioned int
			archived int
		)
		if err := rows.Scan(&r.ID, &r.MessageID, &r.At, &r.From, &r.Company,
			&r.ApplicationID, &r.Kind, &actioned, &r.ApprovalState, &archived); err != nil {
			return fail(err)
		}
		r.ActionNeeded = actioned != 0
		r.Archived = archived != 0
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		if out == nil {
			out = []emailRow{}
		}
		return emitJSON(out)
	}
	if len(out) == 0 {
		fmt.Println("no emails")
		return ExitOK
	}
	for _, r := range out {
		line := fmt.Sprintf("#%d %s · %s · %s", r.ID, r.At, r.Kind, r.MessageID)
		if r.Company != "" {
			line += " · " + r.Company
		}
		if r.ActionNeeded && !r.Archived {
			line += " · NEEDS ACTION"
		}
		fmt.Println(line)
	}
	return ExitOK
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func nullableID(id int) any {
	if id <= 0 {
		return nil
	}
	return id
}
