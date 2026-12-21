package commands_test

import (
	"encoding/json"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

func TestSourceAddValidation(t *testing.T) {
	setup(t)

	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"missing name", []string{"source", "add"}, commands.ExitErr},
		{"invalid kind", []string{"source", "add", "--name", "boardx", "--kind", "nope"}, commands.ExitErr},
		{"valid apply", []string{"source", "add", "--name", "boardx", "--kind", "apply"}, commands.ExitOK},
		{"duplicate", []string{"source", "add", "--name", "boardx"}, commands.ExitConflict},
		{"valid discovery", []string{"source", "add", "--name", "newsletter", "--kind", "discovery"}, commands.ExitOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if code, out := run(tc.args...); code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
		})
	}
	if n := tableCount(t, "job_sources"); n != 2 {
		t.Fatalf("job_sources rows = %d, want 2", n)
	}
}

// TestSourceListAndCounters: list filters by kind and shows the counters the
// app commands maintain.
func TestSourceListAndCounters(t *testing.T) {
	setup(t)
	mustRun(t, "source", "add", "--name", "boardx", "--kind", "apply")
	mustRun(t, "source", "add", "--name", "newsletter", "--kind", "discovery")
	mustRun(t, "app", "submit",
		"--url", "https://jobs.example.com/fixture/src-1",
		"--company", "Fixture Corp", "--role", "Engineer", "--source", "boardx")
	mustRun(t, "app", "submit",
		"--url", "https://jobs.example.com/fixture/src-2",
		"--company", "Fixture Corp", "--role", "Engineer", "--source", "boardx")

	if got := sourceCounter(t, "boardx", "applications"); got != 2 {
		t.Fatalf("boardx applications = %d, want 2", got)
	}

	out := mustRun(t, "source", "list", "--kind", "discovery", "--json")
	var rows []struct {
		Name string `json:"name"`
		Kind string `json:"kind"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rows) != 1 || rows[0].Name != "newsletter" {
		t.Fatalf("rows = %+v, want only newsletter", rows)
	}

	// Ordered by applications desc: boardx first.
	out = mustRun(t, "source", "list", "--json")
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rows) != 2 || rows[0].Name != "boardx" {
		t.Fatalf("rows = %+v, want boardx first", rows)
	}

	if code, _ := run("source", "list", "--kind", "nope"); code != commands.ExitErr {
		t.Fatalf("invalid --kind: exit = %d, want %d", code, commands.ExitErr)
	}
}
