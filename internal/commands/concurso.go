package commands

import (
	"database/sql"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"
)

func cmdConcurso(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp concurso add|update|list|due|action ...")
		return ExitErr
	}
	switch args[0] {
	case "add":
		return concursoAdd(args[1:])
	case "update":
		return concursoUpdate(args[1:])
	case "list":
		return concursoList(args[1:])
	case "due":
		return concursoDue(args[1:])
	case "action":
		return concursoAction(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp concurso: unknown subcommand %q (want add|update|list|due|action)\n", args[0])
		return ExitErr
	}
}

var (
	validConcursoStatus   = []string{"edital_previsto", "aberto", "encerrado", "resultado"}
	validConcursoModality = []string{"efetivo", "clt", "pss"}
	validConcursoAction   = []string{"inscrito", "isencao_pedida", "consulta_gabarito", "recurso", "reminder_sent"}
)

// concursoFlags holds every field an add/update can set. Empty string means
// "not provided" (kept on update, defaulted on insert).
type concursoFlags struct {
	home           string
	orgao          string
	cargo          string
	banca          string
	salario        float64
	level          string
	modality       string
	city           string
	state          string
	inscricaoOpen  string
	inscricaoClose string
	provaDate      string
	taxa           float64
	isencaoWindow  string
	status         string
	link           string
	notes          string
	actor          string
	jsonOut        bool
	fs             *flag.FlagSet
}

func newConcursoFlags(name string) *concursoFlags {
	c := &concursoFlags{}
	fs := flag.NewFlagSet(name, flag.ContinueOnError)
	c.fs = fs
	fs.StringVar(&c.home, "home", "", "base directory for data/ (default: current directory)")
	fs.StringVar(&c.orgao, "orgao", "", "issuing body (required for add)")
	fs.StringVar(&c.cargo, "cargo", "", "position")
	fs.StringVar(&c.banca, "banca", "", "exam board")
	fs.Float64Var(&c.salario, "salario", 0, "gross salary")
	fs.StringVar(&c.level, "level", "", "level/grade")
	fs.StringVar(&c.modality, "modality", "", "efetivo|clt|pss")
	fs.StringVar(&c.city, "city", "", "city")
	fs.StringVar(&c.state, "state", "", "state/region")
	fs.StringVar(&c.inscricaoOpen, "open", "", "registration opens (YYYY-MM-DD)")
	fs.StringVar(&c.inscricaoClose, "close", "", "registration closes (YYYY-MM-DD)")
	fs.StringVar(&c.provaDate, "prova", "", "exam date (YYYY-MM-DD)")
	fs.Float64Var(&c.taxa, "taxa", 0, "registration fee")
	fs.StringVar(&c.isencaoWindow, "isencao-window", "", "fee-exemption window (free text)")
	fs.StringVar(&c.status, "status", "", "edital_previsto|aberto|encerrado|resultado")
	fs.StringVar(&c.link, "link", "", "edital link")
	fs.StringVar(&c.notes, "notes", "", "free-text notes")
	fs.StringVar(&c.actor, "actor", DefaultActor, "who is writing, recorded in audit_log")
	fs.BoolVar(&c.jsonOut, "json", false, "machine-readable output")
	return c
}

// validate checks enum/date fields; empty values are allowed (not provided).
func (c *concursoFlags) validate(needOrgao bool) error {
	if needOrgao && strings.TrimSpace(c.orgao) == "" {
		return fmt.Errorf("--orgao is required")
	}
	if c.status != "" && !contains(validConcursoStatus, c.status) {
		return fmt.Errorf("invalid --status %q (want %s)", c.status, strings.Join(validConcursoStatus, "|"))
	}
	if c.modality != "" && !contains(validConcursoModality, c.modality) {
		return fmt.Errorf("invalid --modality %q (want %s)", c.modality, strings.Join(validConcursoModality, "|"))
	}
	for label, v := range map[string]string{
		"--open": c.inscricaoOpen, "--close": c.inscricaoClose, "--prova": c.provaDate,
	} {
		if v != "" && !validDate(v) {
			return fmt.Errorf("invalid %s %q (want YYYY-MM-DD)", label, v)
		}
	}
	return nil
}

// fields returns the raw column/value pairs for the provided (non-empty)
// fields, used for both INSERT and UPDATE.
func (c *concursoFlags) fields() ([]string, []any) {
	var cols []string
	var params []any
	add := func(col string, v any, provided bool) {
		if provided {
			cols = append(cols, col)
			params = append(params, v)
		}
	}
	add("orgao", c.orgao, c.orgao != "")
	add("cargo", c.cargo, c.cargo != "")
	add("banca", c.banca, c.banca != "")
	add("salario_bruto", c.salario, c.salario != 0)
	add("level", c.level, c.level != "")
	add("modality", c.modality, c.modality != "")
	add("city", c.city, c.city != "")
	add("state", c.state, c.state != "")
	add("inscricao_open", c.inscricaoOpen, c.inscricaoOpen != "")
	add("inscricao_close", c.inscricaoClose, c.inscricaoClose != "")
	add("prova_date", c.provaDate, c.provaDate != "")
	add("taxa", c.taxa, c.taxa != 0)
	add("isencao_window", c.isencaoWindow, c.isencaoWindow != "")
	add("status", c.status, c.status != "")
	add("link", c.link, c.link != "")
	add("notes", c.notes, c.notes != "")
	return cols, params
}

// setClause builds "col = ?, …" for the provided fields.
func (c *concursoFlags) setClause() (string, []any) {
	cols, params := c.fields()
	assignments := make([]string, len(cols))
	for i, col := range cols {
		assignments[i] = col + " = ?"
	}
	return strings.Join(assignments, ", "), params
}

// concursoAdd upserts by the natural key (orgao, cargo, state) so a tracker
// run can re-send the same edital without creating duplicates.
func concursoAdd(args []string) int {
	c := newConcursoFlags("concurso add")
	if err := parseInterspersed(c.fs, args); err != nil {
		return exitFor(err)
	}
	if err := c.validate(true); err != nil {
		fmt.Fprintf(os.Stderr, "emp concurso add: %v\n", err)
		return ExitErr
	}

	conn, _, err := openDB(c.home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	tx, err := conn.Begin()
	if err != nil {
		return fail(err)
	}

	// Natural key lookup (case-insensitive, NULLs as empty strings).
	var id int
	err = tx.QueryRow(`
		SELECT id FROM concursos
		WHERE LOWER(orgao) = LOWER(?)
		  AND LOWER(COALESCE(cargo, '')) = LOWER(?)
		  AND LOWER(COALESCE(state, '')) = LOWER(?)`,
		c.orgao, c.cargo, c.state,
	).Scan(&id)

	action := "updated"
	switch {
	case err == sql.ErrNoRows:
		cols, params := c.fields()
		if len(cols) == 0 {
			tx.Rollback()
			return fail(fmt.Errorf("nothing to insert"))
		}
		placeholders := strings.TrimSuffix(strings.Repeat("?, ", len(cols)), ", ")
		res, ierr := tx.Exec(
			`INSERT INTO concursos (`+strings.Join(cols, ", ")+`) VALUES (`+placeholders+`)`,
			params...,
		)
		if ierr != nil {
			tx.Rollback()
			return fail(ierr)
		}
		id64, _ := res.LastInsertId()
		id = int(id64)
		action = "created"
	case err != nil:
		tx.Rollback()
		return fail(err)
	default:
		set, params := c.setClause()
		if set != "" {
			if _, err := tx.Exec(`UPDATE concursos SET `+set+` WHERE id = ?`,
				append(params, id)...); err != nil {
				tx.Rollback()
				return fail(err)
			}
		}
	}

	if err := auditTx(tx, c.actor, "concurso add",
		fmt.Sprintf("id=%d action=%s orgao=%s cargo=%s", id, action, c.orgao, c.cargo)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if c.jsonOut {
		return emitJSON(map[string]any{
			"id": id, "orgao": c.orgao, "cargo": c.cargo, "action": action,
		})
	}
	fmt.Printf("ok concurso #%d · %s · %s\n", id, action, c.orgao)
	return ExitOK
}

func concursoUpdate(args []string) int {
	c := newConcursoFlags("concurso update")
	if err := parseInterspersed(c.fs, args); err != nil {
		return exitFor(err)
	}
	if c.fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: emp concurso update <id> [flags]")
		return ExitErr
	}
	var id int
	if _, err := fmt.Sscanf(c.fs.Arg(0), "%d", &id); err != nil {
		fmt.Fprintf(os.Stderr, "emp concurso update: invalid id %q\n", c.fs.Arg(0))
		return ExitErr
	}
	if err := c.validate(false); err != nil {
		fmt.Fprintf(os.Stderr, "emp concurso update: %v\n", err)
		return ExitErr
	}
	set, params := c.setClause()
	if set == "" {
		fmt.Fprintln(os.Stderr, "emp concurso update: provide at least one field to update")
		return ExitErr
	}

	conn, _, err := openDB(c.home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	tx, err := conn.Begin()
	if err != nil {
		return fail(err)
	}
	var exists int
	err = tx.QueryRow(`SELECT 1 FROM concursos WHERE id = ?`, id).Scan(&exists)
	if err == sql.ErrNoRows {
		tx.Rollback()
		fmt.Fprintf(os.Stderr, "emp concurso update: concurso not found: #%d\n", id)
		return ExitNotFound
	}
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	if _, err := tx.Exec(`UPDATE concursos SET `+set+` WHERE id = ?`,
		append(params, id)...); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := auditTx(tx, c.actor, "concurso update", fmt.Sprintf("id=%d fields=%d", id, len(params))); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if c.jsonOut {
		return emitJSON(map[string]any{"id": id, "updated": true})
	}
	fmt.Printf("ok concurso #%d · updated\n", id)
	return ExitOK
}

type concursoRow struct {
	ID             int     `json:"id"`
	Orgao          string  `json:"orgao"`
	Cargo          string  `json:"cargo"`
	Banca          string  `json:"banca"`
	City           string  `json:"city"`
	State          string  `json:"state"`
	InscricaoOpen  string  `json:"inscricao_open"`
	InscricaoClose string  `json:"inscricao_close"`
	ProvaDate      string  `json:"prova_date"`
	Status         string  `json:"status"`
	Link           string  `json:"link"`
	SalarioBruto   float64 `json:"salario_bruto"`
}

const concursoSelect = `
	SELECT id, orgao, COALESCE(cargo, ''), COALESCE(banca, ''), COALESCE(city, ''),
	       COALESCE(state, ''), COALESCE(inscricao_open, ''), COALESCE(inscricao_close, ''),
	       COALESCE(prova_date, ''), status, COALESCE(link, ''), COALESCE(salario_bruto, 0)
	FROM concursos`

func scanConcurso(row interface{ Scan(...any) error }) (concursoRow, error) {
	var r concursoRow
	err := row.Scan(&r.ID, &r.Orgao, &r.Cargo, &r.Banca, &r.City, &r.State,
		&r.InscricaoOpen, &r.InscricaoClose, &r.ProvaDate, &r.Status, &r.Link, &r.SalarioBruto)
	return r, err
}

func concursoList(args []string) int {
	fs := flag.NewFlagSet("concurso list", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	status := fs.String("status", "", "filter by status")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if *status != "" && !contains(validConcursoStatus, *status) {
		fmt.Fprintf(os.Stderr, "emp concurso list: invalid --status %q\n", *status)
		return ExitErr
	}

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	query := concursoSelect + ` WHERE 1 = 1`
	var params []any
	if *status != "" {
		query += ` AND status = ?`
		params = append(params, *status)
	}
	query += ` ORDER BY inscricao_close IS NULL, inscricao_close, id`

	rows, err := conn.Query(query, params...)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()

	var out []concursoRow
	for rows.Next() {
		r, err := scanConcurso(rows)
		if err != nil {
			return fail(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		if out == nil {
			out = []concursoRow{}
		}
		return emitJSON(out)
	}
	if len(out) == 0 {
		fmt.Println("no concursos")
		return ExitOK
	}
	for _, r := range out {
		line := fmt.Sprintf("#%d %s · %s", r.ID, r.Orgao, r.Status)
		if r.Cargo != "" {
			line += " · " + r.Cargo
		}
		if r.InscricaoClose != "" {
			line += " · closes " + r.InscricaoClose
		}
		fmt.Println(line)
	}
	return ExitOK
}

// concursoDue lists concursos whose registration closes inside the window
// [today, today+N] (default 30d). Closed (past) deadlines never appear.
func concursoDue(args []string) int {
	fs := flag.NewFlagSet("concurso due", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	in := fs.String("in", "30d", "window: Nd or YYYY-MM-DD (default 30d)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	cutoff, err := parseWindow(*in, 30*24*time.Hour)
	if err != nil {
		fmt.Fprintf(os.Stderr, "emp concurso due: invalid --in: %v\n", err)
		return ExitErr
	}
	cutoffDate := cutoff.Format("2006-01-02")

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	rows, err := conn.Query(concursoSelect+`
		WHERE inscricao_close IS NOT NULL
		  AND inscricao_close >= ? AND inscricao_close <= ?
		ORDER BY inscricao_close, id`, today(), cutoffDate)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()

	var out []concursoRow
	for rows.Next() {
		r, err := scanConcurso(rows)
		if err != nil {
			return fail(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		if out == nil {
			out = []concursoRow{}
		}
		return emitJSON(out)
	}
	if len(out) == 0 {
		fmt.Println("no concursos due in window")
		return ExitOK
	}
	for _, r := range out {
		fmt.Printf("#%d closes %s · %s · %s\n", r.ID, r.InscricaoClose, r.Orgao, r.Cargo)
	}
	return ExitOK
}

// concursoAction appends a row to concursos_actions (inscrito, isenção,
// consulta de gabarito, recurso, reminder sent).
func concursoAction(args []string) int {
	fs := flag.NewFlagSet("concurso action", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	kind := fs.String("kind", "", strings.Join(validConcursoAction, "|")+" (required)")
	detail := fs.String("detail", "", "free-text detail")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: emp concurso action <id> --kind <kind> [--detail <text>]")
		return ExitErr
	}
	var id int
	if _, err := fmt.Sscanf(fs.Arg(0), "%d", &id); err != nil {
		fmt.Fprintf(os.Stderr, "emp concurso action: invalid id %q\n", fs.Arg(0))
		return ExitErr
	}
	if !contains(validConcursoAction, *kind) {
		fmt.Fprintf(os.Stderr, "emp concurso action: invalid --kind %q (want %s)\n",
			*kind, strings.Join(validConcursoAction, "|"))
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
	var exists int
	err = tx.QueryRow(`SELECT 1 FROM concursos WHERE id = ?`, id).Scan(&exists)
	if err == sql.ErrNoRows {
		tx.Rollback()
		fmt.Fprintf(os.Stderr, "emp concurso action: concurso not found: #%d\n", id)
		return ExitNotFound
	}
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	res, err := tx.Exec(
		`INSERT INTO concursos_actions (concurso_id, at, kind, detail) VALUES (?, ?, ?, ?)`,
		id, now(), *kind, nullIfEmpty(*detail),
	)
	if err != nil {
		tx.Rollback()
		return fail(err)
	}
	actionID, _ := res.LastInsertId()
	if err := auditTx(tx, *actor, "concurso action",
		fmt.Sprintf("concurso_id=%d action_id=%d kind=%s", id, actionID, *kind)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"id": actionID, "concurso_id": id, "kind": *kind,
		})
	}
	fmt.Printf("ok action #%d · concurso #%d · %s\n", actionID, id, *kind)
	return ExitOK
}
