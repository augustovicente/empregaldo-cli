package commands_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
	"github.com/augustovicente/empregaldo-cli/internal/db"
)

// setup creates a fresh temp-dir database and runs `emp init`.
// It points EMPREGALDO_DB at t.TempDir() so no test touches real data.
func setup(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("EMPREGALDO_DB", filepath.Join(dir, "empregaldo.db"))
	if code := commands.Dispatch([]string{"init"}); code != commands.ExitOK {
		t.Fatalf("emp init failed with exit %d", code)
	}
	return dir
}

// run executes a command, capturing stdout and returning the exit code.
func run(args ...string) (int, string) {
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		panic(err)
	}
	os.Stdout = w
	code := commands.Dispatch(args)
	w.Close()
	os.Stdout = old
	var buf bytes.Buffer
	io.Copy(&buf, r)
	r.Close()
	return code, buf.String()
}

// mustRun fails the test unless the command exits 0.
func mustRun(t *testing.T, args ...string) string {
	t.Helper()
	code, out := run(args...)
	if code != commands.ExitOK {
		t.Fatalf("%s: exit %d, want 0\n%s", strings.Join(args, " "), code, out)
	}
	return out
}

// tableCount returns the number of rows in a table.
func tableCount(t *testing.T, table string) int {
	t.Helper()
	conn, err := db.Open(dbPath())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	var n int
	if err := conn.QueryRow("SELECT COUNT(*) FROM " + table).Scan(&n); err != nil {
		t.Fatalf("count %s: %v", table, err)
	}
	return n
}

func dbPath() string {
	return os.Getenv("EMPREGALDO_DB")
}

// sourceCounter reads one counter column of job_sources.
func sourceCounter(t *testing.T, name, column string) int {
	t.Helper()
	conn, err := db.Open(dbPath())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	var n int
	if err := conn.QueryRow("SELECT "+column+" FROM job_sources WHERE name = ?", name).Scan(&n); err != nil {
		t.Fatalf("read %s.%s: %v", name, column, err)
	}
	return n
}
