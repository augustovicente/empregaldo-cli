package commands_test

import (
	"strings"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/db"
)

// TestInitIdempotent: running `emp init` twice must succeed the second time
// and change nothing — no duplicate tables, no re-applied migrations.
func TestInitIdempotent(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("EMPREGALDO_DB", dir+"/empregaldo.db")

	first := mustRun(t, "init")
	if !strings.Contains(first, "initialized") {
		t.Fatalf("first init output: %s", first)
	}
	second := mustRun(t, "init")
	if !strings.Contains(second, "already initialized") {
		t.Fatalf("second init output: %s", second)
	}

	conn, err := db.Open(dir + "/empregaldo.db")
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()

	// Exactly the 13 documented tables + schema_migrations, each once.
	want := []string{
		"audit_log", "automation_runs", "concursos", "concursos_actions",
		"job_application_blocks", "job_application_emails", "job_application_events",
		"job_applications", "job_ats_lessons", "job_companies", "job_sources",
		"profile_preferences", "tracked_deadlines", "schema_migrations",
	}
	got, err := db.TableNames(conn)
	if err != nil {
		t.Fatalf("table names: %v", err)
	}
	if len(got) != len(want) {
		t.Fatalf("tables = %d (%v), want %d", len(got), got, len(want))
	}
	seen := map[string]int{}
	for _, name := range got {
		seen[name]++
	}
	for _, name := range want {
		if seen[name] != 1 {
			t.Errorf("table %s appears %d times, want exactly 1", name, seen[name])
		}
	}

	applied, err := db.AppliedMigrations(conn)
	if err != nil {
		t.Fatalf("applied migrations: %v", err)
	}
	if len(applied) != 1 || applied[0] != "0001_init.sql" {
		t.Fatalf("applied migrations = %v, want [0001_init.sql]", applied)
	}
}

// TestSchemaMatchesMigration keeps schema.sql and the initial migration in
// lockstep: both must carry identical bytes.
func TestSchemaMatchesMigration(t *testing.T) {
	files := db.SchemaFiles()
	if files["schema.sql"] != files["migrations/0001_init.sql"] {
		t.Fatal("schema.sql and migrations/0001_init.sql differ — regenerate one from the other")
	}
}

// TestSchemaCommandDoesNotNeedDB: `emp schema` prints mapping + DDL anywhere.
func TestSchemaCommandDoesNotNeedDB(t *testing.T) {
	t.Setenv("EMPREGALDO_DB", t.TempDir()+"/never-created.db")
	out := mustRun(t, "schema")
	for _, want := range []string{"profile_preferences", "job_applications", "url_hash", "CREATE TABLE"} {
		if !strings.Contains(out, want) {
			t.Errorf("emp schema output missing %q", want)
		}
	}
}
