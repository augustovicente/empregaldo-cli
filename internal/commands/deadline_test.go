package commands_test

import (
	"encoding/json"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

func TestDeadlineAddValidation(t *testing.T) {
	setup(t)

	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"missing domain", []string{"deadline", "add", "--title", "x", "--due", dateOffset(1)}, commands.ExitErr},
		{"invalid domain", []string{"deadline", "add", "--domain", "nope", "--title", "x", "--due", dateOffset(1)}, commands.ExitErr},
		{"missing title", []string{"deadline", "add", "--domain", "personal", "--due", dateOffset(1)}, commands.ExitErr},
		{"invalid due", []string{"deadline", "add", "--domain", "personal", "--title", "x", "--due", "someday"}, commands.ExitErr},
		{"date-only due", []string{"deadline", "add", "--domain", "personal", "--title", "x", "--due", dateOffset(1)}, commands.ExitOK},
		{"rfc3339 due", []string{"deadline", "add", "--domain", "concurso", "--title", "y", "--due", "2026-12-23T10:00:00-03:00"}, commands.ExitOK},
		// ISO-8601 with an offset missing its colon is accepted too.
		{"offset without colon", []string{"deadline", "add", "--domain", "concurso", "--title", "z", "--due", "2026-12-23T10:00:00-0300"}, commands.ExitOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if code, out := run(tc.args...); code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
		})
	}
	if n := tableCount(t, "tracked_deadlines"); n != 3 {
		t.Fatalf("tracked_deadlines rows = %d, want only the 3 valid ones", n)
	}
}

// TestDeadlineDueWindow: the window is inclusive of overdue items
// (t <= cutoff) and excludes done rows.
func TestDeadlineDueWindow(t *testing.T) {
	setup(t)
	mustRun(t, "deadline", "add", "--domain", "job_application", "--title", "Overdue", "--due", dateOffset(-3))
	mustRun(t, "deadline", "add", "--domain", "concurso", "--title", "Soon", "--due", dateOffset(2))
	mustRun(t, "deadline", "add", "--domain", "personal", "--title", "Far", "--due", dateOffset(40))
	mustRun(t, "deadline", "add", "--domain", "personal", "--title", "Done soon", "--due", dateOffset(1))
	mustRun(t, "deadline", "done", "4")

	tests := []struct {
		name string
		args []string
		want []string // titles, ordered by due_at
	}{
		{"default 7d includes overdue", []string{"deadline", "due", "--json"},
			[]string{"Overdue", "Soon"}},
		{"1d excludes soon", []string{"deadline", "due", "--in", "1d", "--json"},
			[]string{"Overdue"}},
		{"40d includes far", []string{"deadline", "due", "--in", "40d", "--json"},
			[]string{"Overdue", "Soon", "Far"}},
		{"domain filter", []string{"deadline", "due", "--in", "40d", "--domain", "concurso", "--json"},
			[]string{"Soon"}},
		{"done excluded", []string{"deadline", "due", "--in", "1d", "--domain", "personal", "--json"},
			nil},
		{"absolute cutoff", []string{"deadline", "due", "--in", dateOffset(5), "--json"},
			[]string{"Overdue", "Soon"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := mustRun(t, tc.args...)
			var rows []struct {
				Title string `json:"title"`
			}
			if err := json.Unmarshal([]byte(out), &rows); err != nil {
				t.Fatalf("invalid json: %v\n%s", err, out)
			}
			if len(rows) != len(tc.want) {
				t.Fatalf("rows = %+v, want titles %v", rows, tc.want)
			}
			for i, w := range tc.want {
				if rows[i].Title != w {
					t.Fatalf("rows[%d].title = %q, want %q (all: %+v)", i, rows[i].Title, w, rows)
				}
			}
		})
	}

	if code, _ := run("deadline", "due", "--in", "soon"); code != commands.ExitErr {
		t.Fatalf("invalid --in: exit = %d, want %d", code, commands.ExitErr)
	}
	if code, _ := run("deadline", "due", "--domain", "nope"); code != commands.ExitErr {
		t.Fatalf("invalid --domain: exit = %d, want %d", code, commands.ExitErr)
	}
	if code, _ := run("deadline", "due", "--in", "1x"); code != commands.ExitErr {
		t.Fatalf("invalid --in unit: exit = %d, want %d", code, commands.ExitErr)
	}
	// A bare number is not a window: the unit is mandatory (Nd).
	if code, _ := run("deadline", "due", "--in", "3"); code != commands.ExitErr {
		t.Fatalf("bare --in: exit = %d, want %d", code, commands.ExitErr)
	}
	if code, _ := run("deadline", "due", "--in", "3d"); code != commands.ExitOK {
		t.Fatalf("--in 3d: exit = %d, want %d", code, commands.ExitOK)
	}
}

func TestDeadlineDone(t *testing.T) {
	setup(t)
	mustRun(t, "deadline", "add", "--domain", "personal", "--title", "Task", "--due", dateOffset(1))

	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"missing id", []string{"deadline", "done"}, commands.ExitErr},
		{"non-numeric id", []string{"deadline", "done", "abc"}, commands.ExitErr},
		{"unknown id", []string{"deadline", "done", "99"}, commands.ExitNotFound},
		{"done ok", []string{"deadline", "done", "1"}, commands.ExitOK},
		{"already done is ok", []string{"deadline", "done", "1"}, commands.ExitOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if code, out := run(tc.args...); code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
		})
	}
}
