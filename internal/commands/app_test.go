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

// TestAppListFilters covers the agent-facing list flags: --since/--today on
// the effective date (submitted_at, else the created date), --limit and
// --compact. The default text and JSON output must stay unchanged.
func TestAppListFilters(t *testing.T) {
	setup(t)

	mustRun(t, "app", "add", "--url", "https://jobs.example.com/fixture/list-1",
		"--company", "Alpha Fixtures", "--role", "Dev")
	mustRun(t, "app", "submit", "--url", "https://jobs.example.com/fixture/list-2",
		"--company", "Beta Fixtures", "--role", "Ops")
	mustRun(t, "app", "submit", "--url", "https://jobs.example.com/fixture/list-3",
		"--company", "Gamma Fixtures", "--role", "QA")

	// Age #3's submission out of today's window: submitted_at wins over the
	// created event even when the event is recent.
	conn, err := db.Open(dbPath())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if _, err := conn.Exec(`UPDATE job_applications SET submitted_at = ? WHERE id = 3`,
		dateOffset(-10)+"T12:00:00Z"); err != nil {
		conn.Close()
		t.Fatalf("age application: %v", err)
	}
	conn.Close()

	ids := func(t *testing.T, out string) []int {
		t.Helper()
		var rows []struct {
			ID int `json:"id"`
		}
		if err := json.Unmarshal([]byte(out), &rows); err != nil {
			t.Fatalf("invalid json: %v\n%s", err, out)
		}
		got := make([]int, len(rows))
		for i, r := range rows {
			got[i] = r.ID
		}
		return got
	}

	tests := []struct {
		name string
		args []string
		want []int
	}{
		{"no filter keeps every row newest first", []string{"app", "list", "--json"}, []int{3, 2, 1}},
		{"since yesterday drops the old one", []string{"app", "list", "--since", dateOffset(-1), "--json"}, []int{2, 1}},
		{"today is the same filter", []string{"app", "list", "--today", "--json"}, []int{2, 1}},
		{"wide since keeps all", []string{"app", "list", "--since", dateOffset(-30), "--json"}, []int{3, 2, 1}},
		{"limit keeps the newest", []string{"app", "list", "--limit", "1", "--json"}, []int{3}},
		{"limit after filter", []string{"app", "list", "--today", "--limit", "1", "--json"}, []int{2}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := ids(t, mustRun(t, tc.args...))
			if len(got) != len(tc.want) {
				t.Fatalf("ids = %v, want %v", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("ids = %v, want %v", got, tc.want)
				}
			}
		})
	}

	// The default JSON contract has no new key.
	plain := mustRun(t, "app", "list", "--json")
	if strings.Contains(plain, `"date":`) {
		t.Errorf("default JSON gained a date key:\n%s", plain)
	}

	// Default text output is the pre-existing format, unchanged.
	text := mustRun(t, "app", "list")
	if !strings.Contains(text, "#1 prepared · Alpha Fixtures") {
		t.Errorf("default text output changed:\n%s", text)
	}

	// --compact: one line per application, date · company · role · status.
	compact := mustRun(t, "app", "list", "--compact")
	lines := strings.Split(strings.TrimSpace(compact), "\n")
	if len(lines) != 3 {
		t.Fatalf("compact lines = %d, want 3:\n%s", len(lines), compact)
	}
	for _, want := range []string{
		dateOffset(0) + " · Beta Fixtures · Ops · submitted",
		dateOffset(-10) + " · Gamma Fixtures · QA · submitted",
		dateOffset(0) + " · Alpha Fixtures · Dev · prepared",
	} {
		if !strings.Contains(compact, want) {
			t.Errorf("compact output missing %q:\n%s", want, compact)
		}
	}
	if filtered := mustRun(t, "app", "list", "--compact", "--today"); strings.Contains(filtered, "Gamma Fixtures") {
		t.Errorf("--compact ignored --today:\n%s", filtered)
	}

	// Flag validation.
	for _, args := range [][]string{
		{"app", "list", "--since", "yesterday"},
		{"app", "list", "--since", dateOffset(0), "--today"},
		{"app", "list", "--limit", "-1"},
	} {
		if code, out := run(args...); code != commands.ExitErr {
			t.Errorf("%v: exit = %d, want %d\n%s", args, code, commands.ExitErr, out)
		}
	}
}

// TestAppRejectShortcut: `app reject <id>` is exactly `app status <id>
// rejected`, with the same event + audit rows, and `app status` keeps working.
func TestAppRejectShortcut(t *testing.T) {
	setup(t)
	mustRun(t, "app", "add", "--url", "https://jobs.example.com/fixture/reject-1",
		"--company", "Reject Fixtures", "--role", "Dev")

	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"missing id", []string{"app", "reject"}, commands.ExitErr},
		{"non-numeric id", []string{"app", "reject", "abc"}, commands.ExitErr},
		{"unknown id", []string{"app", "reject", "99"}, commands.ExitNotFound},
		{"reject ok", []string{"app", "reject", "1", "--json"}, commands.ExitOK},
		{"already rejected is ok", []string{"app", "reject", "1"}, commands.ExitOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if code, out := run(tc.args...); code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
		})
	}

	out := mustRun(t, "app", "list", "--json")
	if !strings.Contains(out, `"status": "rejected"`) {
		t.Errorf("application not rejected:\n%s", out)
	}
	// add note + one status_change; add audit + one reject audit.
	if n := tableCount(t, "job_application_events"); n != 2 {
		t.Errorf("job_application_events = %d, want 2", n)
	}
	if n := tableCount(t, "audit_log"); n != 2 {
		t.Errorf("audit_log = %d, want 2", n)
	}

	// The general form is still the documented way to set any status.
	mustRun(t, "app", "status", "1", "interview")
	out = mustRun(t, "app", "list", "--json")
	if !strings.Contains(out, `"status": "interview"`) {
		t.Errorf("app status did not update:\n%s", out)
	}
}
