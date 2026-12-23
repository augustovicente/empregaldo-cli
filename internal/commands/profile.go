package commands

import (
	"database/sql"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
)

type prefRow struct {
	Key       string `json:"key"`
	Value     string `json:"value"`
	Scope     string `json:"scope"`
	UpdatedAt string `json:"updated_at"`
}

func cmdProfile(args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, "usage: emp profile get|set|list ...")
		return ExitErr
	}
	switch args[0] {
	case "get":
		return profileGet(args[1:])
	case "set":
		return profileSet(args[1:])
	case "list":
		return profileList(args[1:])
	default:
		fmt.Fprintf(os.Stderr, "emp profile: unknown subcommand %q (want get|set|list)\n", args[0])
		return ExitErr
	}
}

func profileGet(args []string) int {
	fs := flag.NewFlagSet("profile get", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if fs.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: emp profile get <key> [--json]")
		return ExitErr
	}
	key := fs.Arg(0)

	conn, _, err := openDB(*home)
	if err != nil {
		return fail(err)
	}
	defer conn.Close()

	var row prefRow
	err = conn.QueryRow(
		`SELECT key, value, scope, updated_at FROM profile_preferences WHERE key = ?`, key,
	).Scan(&row.Key, &row.Value, &row.Scope, &row.UpdatedAt)
	if err == sql.ErrNoRows {
		fmt.Fprintf(os.Stderr, "emp profile: key not found: %s\n", key)
		return ExitNotFound
	}
	if err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(row)
	}
	fmt.Printf("%s = %s (%s, updated %s)\n", row.Key, row.Value, row.Scope, row.UpdatedAt)
	return ExitOK
}

func profileSet(args []string) int {
	fs := flag.NewFlagSet("profile set", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	scope := fs.String("scope", "private", "preference scope: private|global")
	actor := fs.String("actor", DefaultActor, "who is writing, recorded in audit_log")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return exitFor(err)
	}
	if fs.NArg() != 2 {
		fmt.Fprintln(os.Stderr, "usage: emp profile set <key> <value> [--scope private|global] [--actor <name>]")
		return ExitErr
	}
	key, value := fs.Arg(0), fs.Arg(1)
	if !contains(validScopes, *scope) {
		fmt.Fprintf(os.Stderr, "emp profile: invalid --scope %q (want private|global)\n", *scope)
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
	if _, err := tx.Exec(`
		INSERT INTO profile_preferences (key, value, scope, updated_at)
		VALUES (?, ?, ?, ?)
		ON CONFLICT(key) DO UPDATE SET
			value = excluded.value,
			scope = excluded.scope,
			updated_at = excluded.updated_at`,
		key, value, *scope, now(),
	); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := auditTx(tx, *actor, "profile set", fmt.Sprintf("key=%s scope=%s", key, *scope)); err != nil {
		tx.Rollback()
		return fail(err)
	}
	if err := tx.Commit(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"key": key, "value": value, "scope": *scope, "ok": true,
		})
	}
	fmt.Printf("ok %s (%s)\n", key, *scope)
	return ExitOK
}

func profileList(args []string) int {
	fs := flag.NewFlagSet("profile list", flag.ContinueOnError)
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

	rows, err := conn.Query(`SELECT key, value, scope, updated_at FROM profile_preferences ORDER BY key`)
	if err != nil {
		return fail(err)
	}
	defer rows.Close()

	var out []prefRow
	for rows.Next() {
		var r prefRow
		if err := rows.Scan(&r.Key, &r.Value, &r.Scope, &r.UpdatedAt); err != nil {
			return fail(err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return fail(err)
	}

	if *jsonOut {
		if out == nil {
			out = []prefRow{}
		}
		return emitJSON(out)
	}
	if len(out) == 0 {
		fmt.Println("no preference keys set")
		return ExitOK
	}
	for _, r := range out {
		fmt.Printf("%s = %s (%s)\n", r.Key, r.Value, r.Scope)
	}
	return ExitOK
}

// neverApplyTo parses the rules.never_apply_to preference: a JSON array of
// names or a plain comma-separated list. Matching is case-insensitive.
func neverApplyTo(conn *sql.DB) map[string]bool {
	out := map[string]bool{}
	var raw string
	err := conn.QueryRow(`SELECT value FROM profile_preferences WHERE key = 'rules.never_apply_to'`).Scan(&raw)
	if err != nil || strings.TrimSpace(raw) == "" {
		return out
	}
	raw = strings.TrimSpace(raw)
	if strings.HasPrefix(raw, "[") {
		var list []string
		if err := json.Unmarshal([]byte(raw), &list); err == nil {
			for _, s := range list {
				out[strings.ToLower(strings.TrimSpace(s))] = true
			}
			return out
		}
	}
	for _, s := range strings.Split(raw, ",") {
		if s = strings.ToLower(strings.TrimSpace(s)); s != "" {
			out[s] = true
		}
	}
	return out
}
