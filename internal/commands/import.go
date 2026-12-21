package commands

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func cmdImport(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp import readme|logs <path>")
		return ExitErr
	}
	switch args[0] {
	case "readme":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: emp import readme <path>")
			return ExitErr
		}
		return importReadme(args[2:], args[1])
	case "logs":
		if len(args) < 2 {
			fmt.Fprintln(os.Stderr, "usage: emp import logs <path>")
			return ExitErr
		}
		return importLogs(args[2:], args[1])
	default:
		fmt.Fprintf(os.Stderr, "emp import: unknown subcommand %q (want readme|logs)\n", args[0])
		return ExitErr
	}
}

// importRow is a normalized application record parsed from a legacy file.
type importRow struct {
	company     string
	role        string
	url         string
	status      string
	source      string
	ats         string
	pack        string
	location    string
	notes       string
	submittedAt string
}

// importOutcome is the shared result shape of both importers.
type importOutcome struct {
	Path     string `json:"path"`
	Inserted int    `json:"inserted"`
	Skipped  int    `json:"skipped"` // already in the DB (idempotency)
	Invalid  int    `json:"invalid"` // rows that could not be parsed
}

func reportImport(o importOutcome, jsonOut bool) int {
	if jsonOut {
		return emitJSON(o)
	}
	fmt.Printf("imported %s · inserted %d · skipped %d (already present) · invalid %d\n",
		o.Path, o.Inserted, o.Skipped, o.Invalid)
	return ExitOK
}

// ── markdown table parser ────────────────────────────────────────

// header aliases → importRow field.
var readmeHeaderAlias = map[string]string{
	"company": "company", "employer": "company",
	"role": "role", "title": "role", "position": "role",
	"url": "url", "link": "url",
	"status": "status", "state": "status",
	"source": "source",
	"pack":   "pack", "pack_dir": "pack", "folder": "pack", "dir": "pack",
	"ats":       "ats",
	"location":  "location",
	"submitted": "submittedAt", "submitted_at": "submittedAt", "date": "submittedAt",
	"notes": "notes", "note": "notes",
}

// parseReadmeTable extracts application rows from the markdown table(s) of a
// legacy README. Blocks whose header lacks both a company/role column and a
// status/url column are ignored (they are not application tables).
func parseReadmeTable(data []byte) ([]importRow, int) {
	var rows []importRow
	invalid := 0
	lines := strings.Split(string(data), "\n")

	i := 0
	for i < len(lines) {
		line := strings.TrimSpace(lines[i])
		if !strings.HasPrefix(line, "|") {
			i++
			continue
		}
		// Collect one contiguous table block.
		var block []string
		for i < len(lines) && strings.HasPrefix(strings.TrimSpace(lines[i]), "|") {
			block = append(block, strings.TrimSpace(lines[i]))
			i++
		}
		if len(block) < 2 {
			continue
		}
		header := splitCells(block[0])
		fields := map[string]int{}
		for idx, h := range header {
			if f, ok := readmeHeaderAlias[strings.ToLower(strings.TrimSpace(h))]; ok {
				if _, dup := fields[f]; !dup {
					fields[f] = idx
				}
			}
		}
		_, hasCompany := fields["company"]
		_, hasRole := fields["role"]
		_, hasStatus := fields["status"]
		_, hasURL := fields["url"]
		if !(hasCompany || hasRole) || !(hasStatus || hasURL) {
			continue // not an applications table
		}
		for _, line := range block[1:] {
			cells := splitCells(line)
			if isSeparatorRow(cells) {
				continue
			}
			get := func(f string) string {
				idx, ok := fields[f]
				if !ok || idx >= len(cells) {
					return ""
				}
				return strings.TrimSpace(cells[idx])
			}
			row := importRow{
				company: get("company"), role: get("role"), url: get("url"),
				status: get("status"), source: get("source"), ats: get("ats"),
				pack: get("pack"), location: get("location"), notes: get("notes"),
				submittedAt: get("submittedAt"),
			}
			if row.company == "" && row.role == "" && row.url == "" {
				invalid++
				continue
			}
			rows = append(rows, row)
		}
	}
	return rows, invalid
}

func splitCells(line string) []string {
	line = strings.Trim(line, "|")
	parts := strings.Split(line, "|")
	out := make([]string, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

func isSeparatorRow(cells []string) bool {
	if len(cells) == 0 {
		return true
	}
	for _, c := range cells {
		c = strings.TrimSpace(strings.Trim(c, ":"))
		if c == "" || strings.Trim(c, "-") == "" {
			continue
		}
		return false
	}
	return true
}

// ── flat log parser ──────────────────────────────────────────────

// parseLogLines reads a submitted.log-style file: one record per line,
//
//	company | role | url | status
//
// where status defaults to "submitted". Blank lines and # comments are
// ignored.
func parseLogLines(data []byte) ([]importRow, int) {
	var rows []importRow
	invalid := 0
	for _, raw := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		cells := splitCells(line)
		if len(cells) < 3 {
			invalid++
			continue
		}
		row := importRow{
			company: cells[0],
			role:    cells[1],
			url:     cells[2],
			status:  "submitted",
		}
		if len(cells) >= 4 && cells[3] != "" {
			row.status = cells[3]
		}
		if row.url == "" {
			invalid++
			continue
		}
		rows = append(rows, row)
	}
	return rows, invalid
}

// ── shared ingest ────────────────────────────────────────────────

// normalizeRow validates/defaults one parsed row. Returns ok=false when the
// row cannot be ingested (bad status or missing identity).
func normalizeRow(r *importRow) bool {
	if r.status == "" {
		r.status = "prepared"
	}
	if !contains(validStatuses, r.status) {
		return false
	}
	if strings.TrimSpace(r.company) == "" && strings.TrimSpace(r.role) == "" {
		return false
	}
	if r.url == "" {
		// No URL: derive a stable dedup key from company+role so re-imports
		// still collapse onto one row.
		r.url = "nourl:" + strings.ToLower(strings.TrimSpace(r.company)) + ":" +
			strings.ToLower(strings.TrimSpace(r.role))
	}
	return true
}

// submittedAtFor decides the submitted_at value: an explicit date wins,
// otherwise statuses that imply submission get "now".
func submittedAtFor(status, raw string) any {
	raw = strings.TrimSpace(raw)
	if raw != "" {
		if t, err := time.Parse("2006-01-02", raw); err == nil {
			return t.Format(time.RFC3339)
		}
		if _, err := time.Parse(time.RFC3339, raw); err == nil {
			return raw
		}
		return raw
	}
	switch status {
	case "submitted", "rejected", "interview", "offer", "withdrawn":
		return now()
	}
	return nil
}

// ingestRows inserts normalized rows idempotently: a row whose dedup key
// already exists is skipped, never duplicated. One transaction, one audit row.
func ingestRows(conn *sql.DB, rows []importRow, command, actor, file string) (importOutcome, error) {
	o := importOutcome{Path: file}

	tx, err := conn.Begin()
	if err != nil {
		return o, err
	}
	basename := filepath.Base(file)

	for _, r := range rows {
		if !normalizeRow(&r) {
			o.Invalid++
			continue
		}
		hash := urlHash(r.url)

		var exists int
		if err := tx.QueryRow(`SELECT 1 FROM job_applications WHERE url_hash = ?`, hash).Scan(&exists); err == nil {
			o.Skipped++
			continue
		} else if err != sql.ErrNoRows {
			tx.Rollback()
			return o, err
		}

		var companyID any
		if strings.TrimSpace(r.company) != "" {
			id, err := ensureCompany(tx, r.company)
			if err != nil {
				tx.Rollback()
				return o, err
			}
			companyID = id
		}
		subAt := submittedAtFor(r.status, r.submittedAt)

		res, err := tx.Exec(`
			INSERT INTO job_applications
				(job_company_id, role, location, url, url_hash, source, ats, pack_dir,
				 status, submitted_at, notes)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			companyID, nullIfEmpty(r.role), nullIfEmpty(r.location), r.url, hash,
			nullIfEmpty(r.source), nullIfEmpty(r.ats), nullIfEmpty(r.pack),
			r.status, subAt, nullIfEmpty(r.notes),
		)
		if err != nil {
			tx.Rollback()
			return o, err
		}
		id, _ := res.LastInsertId()

		at := now()
		if subAt != nil {
			at = subAt.(string)
		}
		if _, err := tx.Exec(
			`INSERT INTO job_application_events (job_application_id, at, kind, detail) VALUES (?, ?, 'note', ?)`,
			id, at, "imported from "+basename,
		); err != nil {
			tx.Rollback()
			return o, err
		}
		o.Inserted++
	}

	if err := auditTx(tx, actor, command,
		fmt.Sprintf("file=%s inserted=%d skipped=%d invalid=%d", file, o.Inserted, o.Skipped, o.Invalid)); err != nil {
		tx.Rollback()
		return o, err
	}
	if err := tx.Commit(); err != nil {
		return o, err
	}
	return o, nil
}

func importReadme(args []string, path string) int {
	fs := flag.NewFlagSet("import readme", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return ExitErr
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return fail(err)
	}
	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	rows, invalid := parseReadmeTable(data)
	outcome, err := ingestRows(conn, rows, "import readme", *actor, path)
	if err != nil {
		return fail(err)
	}
	outcome.Invalid += invalid
	return reportImport(outcome, *jsonOut)
}

func importLogs(args []string, path string) int {
	fs := flag.NewFlagSet("import logs", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return ExitErr
	}

	data, err := os.ReadFile(path)
	if err != nil {
		return fail(err)
	}
	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	rows, invalid := parseLogLines(data)
	outcome, err := ingestRows(conn, rows, "import logs", *actor, path)
	if err != nil {
		return fail(err)
	}
	outcome.Invalid += invalid
	return reportImport(outcome, *jsonOut)
}
