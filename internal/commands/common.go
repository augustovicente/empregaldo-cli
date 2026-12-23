// Package commands implements the emp subcommands, one file per verb.
package commands

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/augustovicente/empregaldo-cli/internal/db"
)

// Exit codes. They are part of the CLI contract: agents branch on them
// without parsing output.
const (
	ExitOK       = 0
	ExitErr      = 1 // usage or runtime error
	ExitNotFound = 2
	ExitConflict = 3 // duplicate application, company cooling, exclusion hit
)

// DefaultActor is the audit_log actor when --actor is not given.
const DefaultActor = "agent"

// Valid values mirrored from the schema CHECK constraints.
var (
	validStatuses        = []string{"prepared", "submitted", "blocked", "skipped", "rejected", "interview", "offer", "withdrawn"}
	validRunKinds        = []string{"job_applications", "job_email_scan", "concurso_scan"}
	validBlockReason     = []string{"captcha", "email_code", "dead_link", "language", "login_gate", "stack_mismatch", "other"}
	validScopes          = []string{"private", "global"}
	validEmailKinds      = []string{"interview_invite", "recruiter_question", "test", "rejection", "confirmation", "other"}
	validDeadlineDomains = []string{"concurso", "job_application", "personal"}
)

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}
	return false
}

func now() string { return time.Now().Format(time.RFC3339) }

// dbPath resolves the database location: EMPREGALDO_DB wins, otherwise
// data/empregaldo.db under home (default: current directory).
func dbPath(home string) string {
	if p := strings.TrimSpace(os.Getenv("EMPREGALDO_DB")); p != "" {
		return p
	}
	if home == "" {
		home, _ = os.Getwd()
	}
	return filepath.Join(home, "data", "empregaldo.db")
}

// openDB opens an already-initialized database for a read/write command.
func openDB(home string) (*sql.DB, string, error) {
	p := dbPath(home)
	conn, err := db.Open(p)
	if err != nil {
		return nil, p, err
	}
	if !db.IsInitialized(conn) {
		conn.Close()
		return nil, p, fmt.Errorf("no schema at %s — run `emp init` first", p)
	}
	return conn, p, nil
}

// auditTx writes the audit_log row inside the caller's transaction, so every
// mutating command is one atomic write.
func auditTx(tx *sql.Tx, actor, command, detail string) error {
	if actor == "" {
		actor = DefaultActor
	}
	_, err := tx.Exec(
		`INSERT INTO audit_log (at, actor, command, detail) VALUES (?, ?, ?, ?)`,
		now(), actor, command, detail,
	)
	return err
}

// urlHash is the dedup key for an application URL: normalized (trimmed,
// lowercased, trailing slash removed) SHA-256, hex encoded.
func urlHash(u string) string {
	norm := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(u), "/"))
	sum := sha256.Sum256([]byte(norm))
	return hex.EncodeToString(sum[:])
}

func isURL(s string) bool {
	l := strings.ToLower(strings.TrimSpace(s))
	return strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://")
}

// today returns the local date in YYYY-MM-DD.
func today() string { return time.Now().Format("2006-01-02") }

// responseKinds are the email kinds that count as a recruiter response
// (used by the response-rate-per-source counters and stats).
var responseKinds = []string{"interview_invite", "recruiter_question", "test", "rejection"}

func isResponseKind(kind string) bool { return contains(responseKinds, kind) }

// validDate reports whether s is a YYYY-MM-DD date.
func validDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

// parseWindow parses a due-window argument: "Nd" means N days from now, a
// YYYY-MM-DD date means the end of that day. A bare number is not accepted.
func parseWindow(s string, def time.Duration) (time.Time, error) {
	if s == "" {
		return time.Now().Add(def), nil
	}
	if validDate(s) {
		d, _ := time.Parse("2006-01-02", s)
		return d.Add(24*time.Hour - time.Second), nil
	}
	n := strings.TrimSuffix(s, "d")
	if n == s {
		return time.Time{}, fmt.Errorf("want Nd (e.g. 3d) or YYYY-MM-DD, got %q", s)
	}
	days, err := strconv.Atoi(n)
	if err != nil || days < 0 {
		return time.Time{}, fmt.Errorf("want Nd (e.g. 3d) or YYYY-MM-DD, got %q", s)
	}
	return time.Now().AddDate(0, 0, days), nil
}

// encodeJSON writes v as indented JSON to stdout.
func encodeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// emitJSON writes v as JSON and maps the outcome to an exit code.
func emitJSON(v any) int {
	if err := encodeJSON(v); err != nil {
		fmt.Fprintf(os.Stderr, "emp: encode json: %v\n", err)
		return ExitErr
	}
	return ExitOK
}

// fail prints err to stderr and returns the generic error exit code.
func fail(err error) int {
	fmt.Fprintf(os.Stderr, "emp: %v\n", err)
	return ExitErr
}

// exitFor maps a flag-parse error to an exit code: --help/-h already printed
// the usage and is a success, every other parse error is a usage error.
func exitFor(err error) int {
	if err == flag.ErrHelp {
		return ExitOK
	}
	return ExitErr
}

// isHelp reports whether the first argument asks for help, so group
// commands (app, stats, …) can print their subcommand list and exit 0.
func isHelp(args []string) bool {
	if len(args) == 0 {
		return false
	}
	switch args[0] {
	case "help", "-h", "--help":
		return true
	}
	return false
}

// parseInterspersed parses args for fs allowing flags after positional
// arguments (stdlib flag stops at the first positional). Flags are moved to
// the front, positionals stay in order, then a single Parse runs so fs.Args()
// yields the positionals.
func parseInterspersed(fs *flag.FlagSet, args []string) error {
	var flagArgs, posArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if len(a) < 2 || a[0] != '-' || a == "-" {
			posArgs = append(posArgs, a)
			continue
		}
		name := strings.TrimLeft(a, "-")
		if strings.Contains(name, "=") {
			flagArgs = append(flagArgs, a)
			continue
		}
		f := fs.Lookup(name)
		if f == nil {
			flagArgs = append(flagArgs, a) // unknown: let Parse report it
			continue
		}
		if bf, ok := f.Value.(interface{ IsBoolFlag() bool }); ok && bf.IsBoolFlag() {
			flagArgs = append(flagArgs, a)
			continue
		}
		flagArgs = append(flagArgs, a)
		if i+1 < len(args) {
			i++
			flagArgs = append(flagArgs, args[i])
		}
	}
	return fs.Parse(append(flagArgs, posArgs...))
}
