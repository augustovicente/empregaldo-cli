package commands_test

import (
	"encoding/json"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

func TestLessonAddValidation(t *testing.T) {
	setup(t)

	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"missing ats", []string{"lesson", "add", "some lesson"}, commands.ExitErr},
		{"missing text", []string{"lesson", "add", "--ats", "fixtureats"}, commands.ExitErr},
		{"valid positional", []string{"lesson", "add", "click the custom dropdown", "--ats", "fixtureats"}, commands.ExitOK},
		{"valid --lesson", []string{"lesson", "add", "--ats", "fixtureats", "--lesson", "wait for the spinner"}, commands.ExitOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if code, out := run(tc.args...); code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
		})
	}
	if n := tableCount(t, "job_ats_lessons"); n != 2 {
		t.Fatalf("job_ats_lessons rows = %d, want 2", n)
	}
}

// TestLessonReAddIncrementsHits: seeing the same lesson again bumps hits
// instead of duplicating the row, and get orders by hits.
func TestLessonReAddIncrementsHits(t *testing.T) {
	setup(t)
	mustRun(t, "lesson", "add", "ArrowDown then Enter submits", "--ats", "fixtureats", "--area", "search")
	mustRun(t, "lesson", "add", "ArrowDown then Enter submits", "--ats", "fixtureats", "--area", "search")
	mustRun(t, "lesson", "add", "wait for the debounce", "--ats", "fixtureats")

	if n := tableCount(t, "job_ats_lessons"); n != 2 {
		t.Fatalf("job_ats_lessons rows = %d, want 2 (re-add must not duplicate)", n)
	}

	out := mustRun(t, "lesson", "get", "--ats", "fixtureats", "--json")
	var rows []struct {
		Lesson string `json:"lesson"`
		Hits   int    `json:"hits"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rows) != 2 || rows[0].Lesson != "ArrowDown then Enter submits" || rows[0].Hits != 2 {
		t.Fatalf("rows = %+v, want the 2-hit lesson first", rows)
	}

	// Area filter narrows to the search lesson.
	out = mustRun(t, "lesson", "get", "--ats", "fixtureats", "--area", "search", "--json")
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rows) != 1 || rows[0].Hits != 2 {
		t.Fatalf("rows = %+v, want only the search lesson", rows)
	}

	// ATS lookup is case-insensitive.
	if out := mustRun(t, "lesson", "get", "--ats", "FIXTUREATS"); len(out) == 0 {
		t.Fatal("case-insensitive lookup returned nothing")
	}
}

func TestLessonGetNotFound(t *testing.T) {
	setup(t)
	if code, _ := run("lesson", "get", "--ats", "nope"); code != commands.ExitNotFound {
		t.Fatalf("plain text exit = %d, want %d", code, commands.ExitNotFound)
	}
	// --json is consistent with text: exit 2, but with a parseable empty
	// array on stdout instead of an error string.
	code, out := run("lesson", "get", "--ats", "nope", "--json")
	if code != commands.ExitNotFound {
		t.Fatalf("json exit = %d, want %d", code, commands.ExitNotFound)
	}
	if out != "[]\n" {
		t.Fatalf("json output = %q, want []", out)
	}
	if code, _ := run("lesson", "get"); code != commands.ExitErr {
		t.Fatalf("missing --ats exit = %d, want %d", code, commands.ExitErr)
	}
}
