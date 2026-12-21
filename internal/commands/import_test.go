package commands_test

import (
	"encoding/json"
	"path/filepath"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

// snapshot of the rows an import can create.
type importCounts struct {
	applications int
	companies    int
	events       int
	audit        int
}

func counts(t *testing.T) importCounts {
	t.Helper()
	return importCounts{
		applications: tableCount(t, "job_applications"),
		companies:    tableCount(t, "job_companies"),
		events:       tableCount(t, "job_application_events"),
		audit:        tableCount(t, "audit_log"),
	}
}

func runImport(t *testing.T, kind, path string) (int, string) {
	t.Helper()
	return run("import", kind, path)
}

// TestImportReadmeIdempotent: importing the fixture README twice must yield
// identical row counts — the second run inserts nothing.
func TestImportReadmeIdempotent(t *testing.T) {
	setup(t)
	fixture := filepath.Join("testdata", "readme_fixture.md")

	code, out := runImport(t, "readme", fixture)
	if code != commands.ExitOK {
		t.Fatalf("first import: exit %d\n%s", code, out)
	}
	// 3 application rows, 3 companies; the sources table must be ignored.
	if c := counts(t); c.applications != 3 || c.companies != 3 {
		t.Fatalf("after first import: %+v, want applications=3 companies=3", c)
	}
	first := counts(t)

	code, out = runImport(t, "readme", fixture)
	if code != commands.ExitOK {
		t.Fatalf("second import: exit %d\n%s", code, out)
	}
	second := counts(t)
	if second.applications != first.applications ||
		second.companies != first.companies ||
		second.events != first.events {
		t.Fatalf("row counts changed on re-import: first=%+v second=%+v", first, second)
	}
	// Only the audit trail grows — one audit row per import run.
	if second.audit != first.audit+1 {
		t.Fatalf("audit rows = %d, want %d", second.audit, first.audit+1)
	}
}

// TestImportLogsIdempotent: same contract for the flat submitted.log format.
func TestImportLogsIdempotent(t *testing.T) {
	setup(t)
	fixture := filepath.Join("testdata", "logs_fixture.log")

	if code, out := runImport(t, "logs", fixture); code != commands.ExitOK {
		t.Fatalf("first import: exit %d\n%s", code, out)
	}
	if c := counts(t); c.applications != 2 || c.companies != 2 {
		t.Fatalf("after first import: %+v, want applications=2 companies=2", c)
	}
	first := counts(t)

	if code, out := runImport(t, "logs", fixture); code != commands.ExitOK {
		t.Fatalf("second import: exit %d\n%s", code, out)
	}
	second := counts(t)
	if second != (importCounts{
		applications: first.applications,
		companies:    first.companies,
		events:       first.events,
		audit:        first.audit + 1,
	}) {
		t.Fatalf("row counts changed on re-import: first=%+v second=%+v", first, second)
	}
}

// TestImportBothFixtures: readme + logs together (distinct URLs), each run
// twice, must never duplicate a row across sources either.
func TestImportBothFixtures(t *testing.T) {
	setup(t)
	readme := filepath.Join("testdata", "readme_fixture.md")
	logs := filepath.Join("testdata", "logs_fixture.log")

	for i := 0; i < 2; i++ {
		if code, out := runImport(t, "readme", readme); code != commands.ExitOK {
			t.Fatalf("readme pass %d: exit %d\n%s", i, code, out)
		}
		if code, out := runImport(t, "logs", logs); code != commands.ExitOK {
			t.Fatalf("logs pass %d: exit %d\n%s", i, code, out)
		}
	}
	// 3 (readme) + 2 (log) applications; 3 + 2 distinct companies.
	if c := counts(t); c.applications != 5 || c.companies != 5 {
		t.Fatalf("counts after double pass: %+v, want applications=5 companies=5", c)
	}
}

// TestImportMissingFile: a bad path is a runtime error, not a crash.
func TestImportMissingFile(t *testing.T) {
	setup(t)
	if code, _ := runImport(t, "readme", filepath.Join("testdata", "does_not_exist.md")); code != commands.ExitErr {
		t.Fatalf("exit = %d, want %d", code, commands.ExitErr)
	}
}

// tableDeltaJSON mirrors the dry-run per-table breakdown.
type tableDeltaJSON struct {
	Insert int `json:"insert"`
	Skip   int `json:"skip"`
}

// importJSON mirrors the import outcome JSON.
type importJSON struct {
	Inserted int                       `json:"inserted"`
	Skipped  int                       `json:"skipped"`
	Invalid  int                       `json:"invalid"`
	DryRun   bool                      `json:"dry_run"`
	Tables   map[string]tableDeltaJSON `json:"tables"`
}

// TestImportDryRun: --dry-run performs the full parse and reports exactly
// what the following real import does, without writing rows or audit entries.
func TestImportDryRun(t *testing.T) {
	tests := []struct {
		name     string
		kind     string
		fixture  string
		wantApps int
	}{
		{"readme", "readme", "readme_fixture.md", 3},
		{"logs", "logs", "logs_fixture.log", 2},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			setup(t)
			path := filepath.Join("testdata", tc.fixture)
			before := counts(t)

			code, out := run("import", tc.kind, path, "--dry-run", "--json")
			if code != commands.ExitOK {
				t.Fatalf("dry-run: exit %d\n%s", code, out)
			}
			var dry importJSON
			if err := json.Unmarshal([]byte(out), &dry); err != nil {
				t.Fatalf("invalid json: %v\n%s", err, out)
			}
			if !dry.DryRun {
				t.Fatalf("dry_run flag missing in %s", out)
			}
			if dry.Inserted != tc.wantApps {
				t.Fatalf("dry-run inserted = %d, want %d", dry.Inserted, tc.wantApps)
			}
			for table, want := range map[string]int{
				"job_applications":       tc.wantApps,
				"job_companies":          tc.wantApps,
				"job_application_events": tc.wantApps,
			} {
				if got := dry.Tables[table].Insert; got != want {
					t.Fatalf("dry-run %s insert = %d, want %d", table, got, want)
				}
			}
			if after := counts(t); after != before {
				t.Fatalf("dry-run wrote rows: before=%+v after=%+v", before, after)
			}

			// The real import must agree with the prediction.
			code, out = run("import", tc.kind, path, "--json")
			if code != commands.ExitOK {
				t.Fatalf("import: exit %d\n%s", code, out)
			}
			var real importJSON
			if err := json.Unmarshal([]byte(out), &real); err != nil {
				t.Fatalf("invalid json: %v\n%s", err, out)
			}
			if real.Inserted != dry.Inserted || real.Skipped != dry.Skipped || real.Invalid != dry.Invalid {
				t.Fatalf("dry-run %+v != real import %+v", dry, real)
			}
			after := counts(t)
			if after.applications != before.applications+tc.wantApps {
				t.Fatalf("applications = %d, want %d", after.applications, before.applications+tc.wantApps)
			}
			if after.audit != before.audit+1 {
				t.Fatalf("audit rows = %d, want %d", after.audit, before.audit+1)
			}

			// A second dry-run predicts the no-op re-import, which matches.
			code, out = run("import", tc.kind, path, "--dry-run", "--json")
			if code != commands.ExitOK {
				t.Fatalf("second dry-run: exit %d\n%s", code, out)
			}
			var again importJSON
			if err := json.Unmarshal([]byte(out), &again); err != nil {
				t.Fatalf("invalid json: %v\n%s", err, out)
			}
			if again.Inserted != 0 || again.Skipped != tc.wantApps {
				t.Fatalf("second dry-run = %+v, want inserted 0 skipped %d", again, tc.wantApps)
			}
			code, out = run("import", tc.kind, path, "--json")
			if code != commands.ExitOK {
				t.Fatalf("second import: exit %d\n%s", code, out)
			}
			var againReal importJSON
			if err := json.Unmarshal([]byte(out), &againReal); err != nil {
				t.Fatalf("invalid json: %v\n%s", err, out)
			}
			if againReal.Inserted != 0 || againReal.Skipped != again.Skipped {
				t.Fatalf("second import %+v != second dry-run %+v", againReal, again)
			}
			if final := counts(t); final.applications != after.applications || final.audit != after.audit+1 {
				t.Fatalf("second import counts = %+v, want applications %d audit %d",
					final, after.applications, after.audit+1)
			}
		})
	}
}
