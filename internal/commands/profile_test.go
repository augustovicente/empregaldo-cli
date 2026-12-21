package commands_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

// TestProfileSetGetRoundtrip: set → get returns the same value, scope and a
// fresh timestamp; list contains the key.
func TestProfileSetGetRoundtrip(t *testing.T) {
	setup(t)

	tests := []struct {
		key   string
		value string
		scope string
	}{
		{"rules.example_flag", "on", "private"},
		{"jobs.example_target", "10", "global"},
		{"contact.example_key", "value with spaces", "private"},
	}

	for _, tc := range tests {
		t.Run(tc.key, func(t *testing.T) {
			out := mustRun(t, "profile", "set", tc.key, tc.value, "--scope", tc.scope)
			if !strings.Contains(out, "ok "+tc.key) {
				t.Fatalf("set output: %s", out)
			}

			out = mustRun(t, "profile", "get", tc.key, "--json")
			var row struct {
				Key       string `json:"key"`
				Value     string `json:"value"`
				Scope     string `json:"scope"`
				UpdatedAt string `json:"updated_at"`
			}
			if err := json.Unmarshal([]byte(out), &row); err != nil {
				t.Fatalf("invalid json: %v\n%s", err, out)
			}
			if row.Key != tc.key || row.Value != tc.value || row.Scope != tc.scope {
				t.Fatalf("got %+v, want key=%s value=%s scope=%s", row, tc.key, tc.value, tc.scope)
			}
			if row.UpdatedAt == "" {
				t.Fatal("updated_at is empty")
			}
		})
	}

	// list --json carries every key.
	out := mustRun(t, "profile", "list", "--json")
	var rows []map[string]string
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rows) != len(tests) {
		t.Fatalf("list rows = %d, want %d", len(rows), len(tests))
	}
}

// TestProfileOverwrite: setting the same key twice updates in place (still
// one row) and the new value wins.
func TestProfileOverwrite(t *testing.T) {
	setup(t)
	mustRun(t, "profile", "set", "rules.example_key", "first")
	mustRun(t, "profile", "set", "rules.example_key", "second")

	out := mustRun(t, "profile", "get", "rules.example_key")
	if !strings.Contains(out, "= second") {
		t.Fatalf("get output: %s", out)
	}
	if n := tableCount(t, "profile_preferences"); n != 1 {
		t.Fatalf("profile rows = %d, want 1", n)
	}
	// Two writes → two audit rows.
	if n := tableCount(t, "audit_log"); n != 2 {
		t.Fatalf("audit rows = %d, want 2", n)
	}
}

// TestProfileGetNotFound: missing key exits 2.
func TestProfileGetNotFound(t *testing.T) {
	setup(t)
	if code, _ := run("profile", "get", "rules.missing"); code != commands.ExitNotFound {
		t.Fatalf("exit = %d, want %d", code, commands.ExitNotFound)
	}
}

// TestProfileInvalidScope: bad --scope is a usage error.
func TestProfileInvalidScope(t *testing.T) {
	setup(t)
	if code, _ := run("profile", "set", "k", "v", "--scope", "nope"); code != commands.ExitErr {
		t.Fatalf("exit = %d, want %d", code, commands.ExitErr)
	}
}
