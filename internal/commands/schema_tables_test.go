package commands_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

// TestSchemaTablesCommand: `emp schema --tables` and `emp schema tables`
// render the same markdown reference, parsed from the embedded DDL, and the
// default output keeps its old shape.
func TestSchemaTablesCommand(t *testing.T) {
	t.Setenv("EMPREGALDO_DB", t.TempDir()+"/never-created.db")

	for _, args := range [][]string{{"schema", "--tables"}, {"schema", "tables"}} {
		out := mustRun(t, args...)
		if got := strings.Count(out, "\n### "); got != 13 {
			t.Errorf("%v: table sections = %d, want 13", args, got)
		}
		for _, want := range []string{
			"## Tables",
			"### job_applications",
			"| Column | Type | Constraints |",
			"| url_hash | TEXT | NOT NULL UNIQUE |",
			"| status | TEXT |",
			"### audit_log",
			"### tracked_deadlines",
		} {
			if !strings.Contains(out, want) {
				t.Errorf("%v: output missing %q", args, want)
			}
		}
	}

	// JSON mode exposes the same parsed structure for agents.
	out := mustRun(t, "schema", "--tables", "--json")
	var res struct {
		Tables []struct {
			Name    string `json:"name"`
			Columns []struct {
				Name        string `json:"name"`
				Type        string `json:"type"`
				Constraints string `json:"constraints"`
			} `json:"columns"`
		} `json:"tables"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(res.Tables) != 13 {
		t.Fatalf("tables = %d, want 13", len(res.Tables))
	}
	found := false
	for _, tbl := range res.Tables {
		if tbl.Name != "job_applications" {
			continue
		}
		for _, c := range tbl.Columns {
			if c.Name == "status" && strings.Contains(c.Constraints, "CHECK (status IN (") {
				found = true
			}
		}
	}
	if !found {
		t.Errorf("job_applications.status with its CHECK not in the JSON reference:\n%s", out)
	}

	// Default output is unchanged: mapping + DDL, no tables section.
	def := mustRun(t, "schema")
	if strings.Contains(def, "## Tables") {
		t.Error("default emp schema output gained the tables section; it belongs to --tables")
	}
	if !strings.Contains(def, "| Command | Tables | Status |") {
		t.Error("default emp schema output lost the verb mapping")
	}

	// Only the documented positional is accepted.
	if code, _ := run("schema", "nope"); code != commands.ExitErr {
		t.Errorf("schema nope: exit = %d, want %d", code, commands.ExitErr)
	}
}
