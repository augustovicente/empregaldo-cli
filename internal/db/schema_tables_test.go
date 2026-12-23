package db

import (
	"strings"
	"testing"
)

// TestParseSchemaTables: a small DDL with wrapped CHECKs, quoted defaults,
// FKs and a commented-out statement is parsed into exact columns.
func TestParseSchemaTables(t *testing.T) {
	const ddl = `
-- CREATE TABLE IF NOT EXISTS commented_out (x TEXT);
CREATE TABLE IF NOT EXISTS owners (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE
);

CREATE TABLE IF NOT EXISTS demo (
    id       INTEGER PRIMARY KEY AUTOINCREMENT,
    owner_id INTEGER REFERENCES owners(id),
    kind     TEXT NOT NULL DEFAULT 'a'
             CHECK (kind IN ('a', 'b')),
    note     TEXT DEFAULT 'hello, world',
    amount   REAL
);
`
	tables := ParseSchemaTables(ddl)
	if len(tables) != 2 {
		t.Fatalf("tables = %+v, want owners + demo (the commented one is ignored)", tables)
	}
	if tables[0].Name != "owners" || tables[1].Name != "demo" {
		t.Fatalf("table names = %s, %s", tables[0].Name, tables[1].Name)
	}

	demo := tables[1]
	want := []Column{
		{Name: "id", Type: "INTEGER", Constraints: "PRIMARY KEY AUTOINCREMENT"},
		{Name: "owner_id", Type: "INTEGER", Constraints: "REFERENCES owners(id)"},
		{Name: "kind", Type: "TEXT", Constraints: "NOT NULL DEFAULT 'a' CHECK (kind IN ('a', 'b'))"},
		{Name: "note", Type: "TEXT", Constraints: "DEFAULT 'hello, world'"},
		{Name: "amount", Type: "REAL"},
	}
	if len(demo.Columns) != len(want) {
		t.Fatalf("demo columns = %+v, want %d", demo.Columns, len(want))
	}
	for i, w := range want {
		if demo.Columns[i] != w {
			t.Errorf("column %d = %+v, want %+v", i, demo.Columns[i], w)
		}
	}
}

// TestSchemaTablesMatchesEmbeddedDDL: the reference is generated from the real
// schema, so every CREATE TABLE shows up with its columns.
func TestSchemaTablesMatchesEmbeddedDDL(t *testing.T) {
	tables := SchemaTables()
	names := map[string]bool{}
	for _, t := range tables {
		names[t.Name] = true
	}
	for _, want := range []string{
		"profile_preferences", "job_companies", "automation_runs", "job_applications",
		"job_application_events", "job_application_blocks", "job_sources",
		"job_application_emails", "job_ats_lessons", "concursos", "concursos_actions",
		"tracked_deadlines", "audit_log",
	} {
		if !names[want] {
			t.Errorf("table %s missing from parsed schema", want)
		}
	}
	if len(tables) != 13 {
		t.Errorf("tables = %d, want the 13 domain tables", len(tables))
	}

	for _, tbl := range tables {
		if len(tbl.Columns) == 0 {
			t.Errorf("table %s has no columns", tbl.Name)
		}
	}

	// Spot-check a multi-line CHECK column of the real schema.
	var apps Table
	for _, t := range tables {
		if t.Name == "job_applications" {
			apps = t
		}
	}
	cols := map[string]Column{}
	for _, c := range apps.Columns {
		cols[c.Name] = c
	}
	if c := cols["url_hash"]; c.Type != "TEXT" || c.Constraints != "NOT NULL UNIQUE" {
		t.Errorf("url_hash = %+v, want TEXT NOT NULL UNIQUE", c)
	}
	if c := cols["status"]; !strings.HasPrefix(c.Constraints, "NOT NULL DEFAULT 'prepared' CHECK (status IN (") {
		t.Errorf("status = %+v, want the wrapped CHECK on one line", c)
	}
}
