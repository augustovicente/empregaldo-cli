package commands_test

import (
	"encoding/json"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

func TestEmailLogValidation(t *testing.T) {
	setup(t)

	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"missing message-id", []string{"email", "log", "--kind", "test"}, commands.ExitErr},
		{"invalid kind", []string{"email", "log", "--message-id", "m-x", "--kind", "nope"}, commands.ExitErr},
		{"valid log", []string{"email", "log", "--message-id", "m-1", "--kind", "confirmation"}, commands.ExitOK},
		{"duplicate message-id", []string{"email", "log", "--message-id", "m-1", "--kind", "test"}, commands.ExitConflict},
		{"linked application missing", []string{"email", "log", "--message-id", "m-2", "--kind", "test", "--app", "99"}, commands.ExitNotFound},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if code, out := run(tc.args...); code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
		})
	}
}

func TestEmailListActionNeeded(t *testing.T) {
	setup(t)
	mustRun(t, "email", "log", "--message-id", "m-act", "--kind", "recruiter_question", "--action-needed")
	mustRun(t, "email", "log", "--message-id", "m-plain", "--kind", "confirmation")
	mustRun(t, "email", "log", "--message-id", "m-arch", "--kind", "test", "--action-needed", "--archived")

	// Only the unarchived action-needed mail shows up.
	out := mustRun(t, "email", "list", "--action-needed", "--json")
	var rows []emailJSON
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rows) != 1 || rows[0].MessageID != "m-act" {
		t.Fatalf("rows = %+v, want only m-act", rows)
	}

	// No filter → all three.
	out = mustRun(t, "email", "list", "--json")
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rows) != 3 {
		t.Fatalf("rows = %d, want 3", len(rows))
	}
}

type emailJSON struct {
	MessageID string `json:"message_id"`
	Kind      string `json:"kind"`
}

// TestEmailResponseCounter: the first response-kind mail per application
// bumps job_sources.responses; later responses and confirmations do not.
func TestEmailResponseCounter(t *testing.T) {
	setup(t)
	mustRun(t, "app", "submit",
		"--url", "https://jobs.example.com/fixture/mail-1",
		"--company", "Fixture Corp", "--role", "Engineer", "--source", "boardx")

	if got := sourceCounter(t, "boardx", "responses"); got != 0 {
		t.Fatalf("responses before mail = %d, want 0", got)
	}

	// Confirmation is not a response.
	mustRun(t, "email", "log", "--message-id", "m-conf", "--kind", "confirmation", "--app", "1")
	if got := sourceCounter(t, "boardx", "responses"); got != 0 {
		t.Fatalf("responses after confirmation = %d, want 0", got)
	}

	// First response counts.
	mustRun(t, "email", "log", "--message-id", "m-resp1", "--kind", "rejection", "--app", "1")
	if got := sourceCounter(t, "boardx", "responses"); got != 1 {
		t.Fatalf("responses after first response = %d, want 1", got)
	}

	// Second response for the same application must not double count.
	mustRun(t, "email", "log", "--message-id", "m-resp2", "--kind", "test", "--app", "1")
	if got := sourceCounter(t, "boardx", "responses"); got != 1 {
		t.Fatalf("responses after second response = %d, want 1", got)
	}
}
