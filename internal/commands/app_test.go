package commands_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
	"github.com/augustovicente/empregaldo-cli/internal/db"
)

// seedCompany writes a company row with an optional cooling_until date,
// bypassing the CLI (no command in this slice sets cooling).
func seedCompany(t *testing.T, name, coolingUntil string) {
	t.Helper()
	conn, err := db.Open(dbPath())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	var cooling any
	if coolingUntil != "" {
		cooling = coolingUntil
	}
	if _, err := conn.Exec(
		`INSERT INTO job_companies (name, cooling_until) VALUES (?, ?)`, name, cooling,
	); err != nil {
		t.Fatalf("seed company: %v", err)
	}
}

func TestAppCheckPolicy(t *testing.T) {
	setup(t)

	const freshURL = "https://jobs.example.com/fixture/role-1"
	const appliedURL = "https://jobs.example.com/fixture/role-2"

	// Seed state: one application already on file, one cooling company,
	// one excluded company.
	mustRun(t, "app", "add", "--url", appliedURL,
		"--company", "Applied Fixtures", "--role", "Engineer")
	seedCompany(t, "Cooling Fixtures", time.Now().AddDate(0, 0, 30).Format("2006-01-02"))
	seedCompany(t, "Old Cooling Fixtures", time.Now().AddDate(0, 0, -10).Format("2006-01-02"))
	mustRun(t, "profile", "set", "rules.never_apply_to", `["Excluded Fixtures"]`)

	tests := []struct {
		name       string
		target     string
		wantExit   int
		wantReason string // empty when allowed
	}{
		{"fresh url is allowed", freshURL, commands.ExitOK, ""},
		{"duplicate url exits 3", appliedURL, commands.ExitConflict, "duplicate"},
		{"unknown company is allowed", "Unknown Fixtures Ltd", commands.ExitOK, ""},
		{"cooling company in the future exits 3", "Cooling Fixtures", commands.ExitConflict, "cooling"},
		{"cooling date in the past allows", "Old Cooling Fixtures", commands.ExitOK, ""},
		{"excluded company exits 3", "Excluded Fixtures", commands.ExitConflict, "excluded"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			code, out := run("app", "check", tc.target, "--json")
			if code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
			var res struct {
				Allowed bool   `json:"allowed"`
				Reason  string `json:"reason"`
			}
			if err := json.Unmarshal([]byte(out), &res); err != nil {
				t.Fatalf("invalid json: %v\n%s", err, out)
			}
			if tc.wantReason == "" {
				if !res.Allowed || res.Reason != "" {
					t.Fatalf("want allowed, got %+v", res)
				}
				return
			}
			if res.Allowed || res.Reason != tc.wantReason {
				t.Fatalf("reason = %q (allowed=%v), want %q", res.Reason, res.Allowed, tc.wantReason)
			}
		})
	}
}

// TestDedupSameURLOnAdd: adding the same URL twice must exit 3 the second
// time (url_hash UNIQUE enforced by the CLI gate before insert).
func TestDedupSameURLOnAdd(t *testing.T) {
	setup(t)
	const u = "https://jobs.example.com/fixture/dup"

	if code, out := run("app", "add", "--url", u, "--company", "Dup Fixtures", "--role", "Dev"); code != commands.ExitOK {
		t.Fatalf("first add: exit %d\n%s", code, out)
	}
	code, out := run("app", "add", "--url", u, "--company", "Dup Fixtures", "--role", "Dev")
	if code != commands.ExitConflict {
		t.Fatalf("second add: exit %d, want %d\n%s", code, commands.ExitConflict, out)
	}
	if !strings.Contains(out, "DUP:") {
		t.Fatalf("want DUP reason, got: %s", out)
	}
	if n := tableCount(t, "job_applications"); n != 1 {
		t.Fatalf("job_applications rows = %d, want 1", n)
	}
}

// TestCoolingFutureBlocksPastAllows exercises the gate through `emp app
// check` for both directions of cooling_until.
func TestCoolingFutureBlocksPastAllows(t *testing.T) {
	setup(t)

	seedCompany(t, "Hot Co", time.Now().AddDate(0, 0, 1).Format("2006-01-02"))
	seedCompany(t, "Warm Co", time.Now().AddDate(0, 0, -1).Format("2006-01-02"))

	if code, _ := run("app", "check", "Hot Co"); code != commands.ExitConflict {
		t.Fatalf("future cooling: exit = %d, want %d", code, commands.ExitConflict)
	}
	if code, _ := run("app", "check", "Warm Co"); code != commands.ExitOK {
		t.Fatalf("past cooling: exit = %d, want %d", code, commands.ExitOK)
	}
}

// TestSubmitBlockedByExclusion: writes must honor the exclusion list too.
func TestSubmitBlockedByExclusion(t *testing.T) {
	setup(t)
	mustRun(t, "profile", "set", "rules.never_apply_to", `["Never Fixtures"]`)

	code, out := run("app", "submit",
		"--url", "https://jobs.example.com/fixture/x",
		"--company", "Never Fixtures", "--role", "Engineer")
	if code != commands.ExitConflict {
		t.Fatalf("exit = %d, want %d\n%s", code, commands.ExitConflict, out)
	}
	if n := tableCount(t, "job_applications"); n != 0 {
		t.Fatalf("job_applications rows = %d, want 0", n)
	}
}
