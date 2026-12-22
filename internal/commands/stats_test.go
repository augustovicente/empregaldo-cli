package commands_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
	"github.com/augustovicente/empregaldo-cli/internal/db"
)

type funnelJSON struct {
	Since    string         `json:"since"`
	Total    int            `json:"total"`
	ByStatus map[string]int `json:"by_status"`
	BySource []struct {
		Source       string `json:"source"`
		Applications int    `json:"applications"`
	} `json:"by_source"`
	BlockedReasons map[string]int `json:"blocked_reasons"`
}

// TestStatsFunnel seeds a small funnel through the CLI and checks every
// section of `emp stats funnel --json`.
func TestStatsFunnel(t *testing.T) {
	setup(t)

	// Seed a run and four applications: one submitted, one prepared, one
	// skipped, one blocked attempt (block before an application row exists).
	mustRun(t, "run", "start", "--kind", "job_applications", "--target", "10")

	mustRun(t, "app", "submit",
		"--url", "https://jobs.example.com/fixture/funnel-1",
		"--company", "Fixture Corp", "--role", "Engineer", "--source", "boardx")
	mustRun(t, "app", "add",
		"--url", "https://jobs.example.com/fixture/funnel-2",
		"--company", "Sample GmbH", "--role", "DevOps", "--source", "jobboard")
	mustRun(t, "app", "skip",
		"--url", "https://jobs.example.com/fixture/funnel-3",
		"--company", "Demo BV", "--reason", "not a fit")
	mustRun(t, "app", "block",
		"--url", "https://jobs.example.com/fixture/funnel-4",
		"--reason", "captcha", "--ats", "fixtureats")

	since := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	out := mustRun(t, "stats", "funnel", "--since", since, "--json")

	var report funnelJSON
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}

	if report.Since != since {
		t.Errorf("since = %q, want %q", report.Since, since)
	}
	if report.Total != 3 {
		t.Errorf("total = %d, want 3 (blocked attempt has no application row)", report.Total)
	}

	wantStatus := map[string]int{"submitted": 1, "prepared": 1, "skipped": 1}
	if len(report.ByStatus) != len(wantStatus) {
		t.Errorf("by_status = %v, want %v", report.ByStatus, wantStatus)
	}
	for status, want := range wantStatus {
		if got := report.ByStatus[status]; got != want {
			t.Errorf("by_status[%s] = %d, want %d", status, got, want)
		}
	}

	wantSource := map[string]int{"boardx": 1, "jobboard": 1, "(unset)": 1}
	if len(report.BySource) != len(wantSource) {
		t.Errorf("by_source = %v, want %d entries", report.BySource, len(wantSource))
	}
	for _, sc := range report.BySource {
		if want := wantSource[sc.Source]; sc.Applications != want {
			t.Errorf("by_source[%s] = %d, want %d", sc.Source, sc.Applications, want)
		}
	}

	if got := report.BlockedReasons["captcha"]; got != 1 {
		t.Errorf("blocked_reasons[captcha] = %d, want 1 (whole map: %v)", got, report.BlockedReasons)
	}
	if len(report.BlockedReasons) != 1 {
		t.Errorf("blocked_reasons = %v, want exactly one reason", report.BlockedReasons)
	}
}

// TestStatsFunnelSinceValidation: --since is optional (30-day default), but
// a malformed date is still a usage error.
func TestStatsFunnelSinceValidation(t *testing.T) {
	setup(t)
	if code, _ := run("stats", "funnel", "--json"); code != commands.ExitOK {
		t.Fatalf("missing --since: exit = %d, want %d (default window)", code, commands.ExitOK)
	}
	if code, _ := run("stats", "funnel", "--since", "yesterday"); code != commands.ExitErr {
		t.Fatalf("bad --since: exit = %d, want %d", code, commands.ExitErr)
	}
}

// TestStatsDefaultWindow seeds activity inside and outside the default
// window, then checks that omitting --since keeps only the last 30 days
// across all three stats subcommands, while an explicit --since still
// selects an older window.
func TestStatsDefaultWindow(t *testing.T) {
	setup(t)

	mustRun(t, "run", "start", "--kind", "job_applications", "--target", "5") // run 1
	mustRun(t, "source", "add", "--name", "recent")
	mustRun(t, "source", "add", "--name", "stale")

	mustRun(t, "app", "submit", "--url", "https://jobs.example.com/fixture/recent-1",
		"--company", "Fixture Corp", "--role", "Engineer", "--source", "recent")
	mustRun(t, "app", "submit", "--url", "https://jobs.example.com/fixture/stale-1",
		"--company", "Fixture Corp", "--role", "Engineer", "--source", "stale")
	mustRun(t, "email", "log", "--message-id", "recent-m1", "--kind", "interview_invite", "--app", "1")
	mustRun(t, "email", "log", "--message-id", "stale-m1", "--kind", "interview_invite", "--app", "2")

	// One block tied to run 1 (to be aged out) and one tied to run 2 (today).
	mustRun(t, "app", "block", "--url", "https://jobs.example.com/fixture/block-old",
		"--reason", "captcha", "--run", "1")
	mustRun(t, "run", "start", "--kind", "job_applications", "--target", "5") // run 2
	mustRun(t, "app", "block", "--url", "https://jobs.example.com/fixture/block-new",
		"--reason", "dead_link", "--run", "2")

	// Age the "stale" rows to 31 days ago: the application's events and
	// submission date, its response email, and the first automation run.
	oldAt := dateOffset(-31) + "T12:00:00Z"
	conn, err := db.Open(dbPath())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer conn.Close()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := conn.Exec(query, args...); err != nil {
			t.Fatalf("exec %q: %v", query, err)
		}
	}
	exec(`UPDATE job_applications SET submitted_at = ? WHERE id = 2`, oldAt)
	exec(`UPDATE job_application_events SET at = ? WHERE job_application_id = 2`, oldAt)
	exec(`UPDATE job_application_emails SET at = ? WHERE message_id = 'stale-m1'`, oldAt)
	exec(`UPDATE automation_runs SET date = ? WHERE id = 1`, dateOffset(-31))

	wantSince := dateOffset(-30)

	// funnel: the stale application is outside the default window.
	out := mustRun(t, "stats", "funnel", "--json")
	var funnel funnelJSON
	if err := json.Unmarshal([]byte(out), &funnel); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if funnel.Since != wantSince {
		t.Errorf("funnel since = %q, want %q (resolved default)", funnel.Since, wantSince)
	}
	if funnel.Total != 1 || funnel.ByStatus["submitted"] != 1 {
		t.Errorf("funnel total/by_status = %d %v, want only the recent submitted app",
			funnel.Total, funnel.ByStatus)
	}
	if len(funnel.BySource) != 1 || funnel.BySource[0].Source != "recent" {
		t.Errorf("funnel by_source = %+v, want only recent", funnel.BySource)
	}

	// responses-by-source: same window for applications and response emails.
	out = mustRun(t, "stats", "responses-by-source", "--json")
	var responses struct {
		Since   string `json:"since"`
		Sources []struct {
			Source    string `json:"source"`
			Responses int    `json:"responses"`
		} `json:"sources"`
	}
	if err := json.Unmarshal([]byte(out), &responses); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if responses.Since != wantSince {
		t.Errorf("responses since = %q, want %q", responses.Since, wantSince)
	}
	if len(responses.Sources) != 1 || responses.Sources[0].Source != "recent" ||
		responses.Sources[0].Responses != 1 {
		t.Errorf("responses sources = %+v, want recent with 1 response", responses.Sources)
	}

	// blocked: the old run's block is outside the window.
	out = mustRun(t, "stats", "blocked", "--json")
	var blocked struct {
		Since   string         `json:"since"`
		Reasons map[string]int `json:"blocked_reasons"`
	}
	if err := json.Unmarshal([]byte(out), &blocked); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if blocked.Since != wantSince {
		t.Errorf("blocked since = %q, want %q", blocked.Since, wantSince)
	}
	if blocked.Reasons["dead_link"] != 1 || len(blocked.Reasons) != 1 {
		t.Errorf("blocked reasons = %v, want only dead_link", blocked.Reasons)
	}

	// An explicit --since still selects an older window with everything.
	since := dateOffset(-60)
	out = mustRun(t, "stats", "funnel", "--since", since, "--json")
	var wide funnelJSON
	if err := json.Unmarshal([]byte(out), &wide); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if wide.Since != since {
		t.Errorf("explicit since = %q, want %q", wide.Since, since)
	}
	if wide.Total != 2 {
		t.Errorf("explicit window total = %d, want 2 (both applications)", wide.Total)
	}
	out = mustRun(t, "stats", "blocked", "--since", since, "--json")
	var wideBlocked struct {
		Reasons map[string]int `json:"blocked_reasons"`
	}
	if err := json.Unmarshal([]byte(out), &wideBlocked); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if wideBlocked.Reasons["captcha"] != 1 || wideBlocked.Reasons["dead_link"] != 1 {
		t.Errorf("explicit window blocked = %v, want captcha and dead_link", wideBlocked.Reasons)
	}
}

// TestRunFinishComputesCounts: counts are derived from data at finish time.
func TestRunFinishComputesCounts(t *testing.T) {
	setup(t)
	mustRun(t, "run", "start", "--kind", "job_applications", "--target", "5")
	mustRun(t, "app", "submit",
		"--url", "https://jobs.example.com/fixture/run-1",
		"--company", "Fixture Corp", "--role", "Engineer")
	mustRun(t, "app", "skip",
		"--url", "https://jobs.example.com/fixture/run-2",
		"--company", "Sample GmbH")
	mustRun(t, "app", "block",
		"--url", "https://jobs.example.com/fixture/run-3",
		"--reason", "dead_link")

	out := mustRun(t, "run", "finish", "--summary", "counts test", "--json")
	var res struct {
		Submitted int    `json:"submitted"`
		Blocked   int    `json:"blocked"`
		Skipped   int    `json:"skipped"`
		Summary   string `json:"summary"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if res.Submitted != 1 || res.Blocked != 1 || res.Skipped != 1 {
		t.Fatalf("counts = submitted %d blocked %d skipped %d, want 1/1/1",
			res.Submitted, res.Blocked, res.Skipped)
	}
	if res.Summary != "counts test" {
		t.Errorf("summary = %q", res.Summary)
	}
}

// TestRunFinishNotFound: finishing without any run exits 2.
func TestRunFinishNotFound(t *testing.T) {
	setup(t)
	if code, _ := run("run", "finish"); code != commands.ExitNotFound {
		t.Fatalf("exit = %d, want %d", code, commands.ExitNotFound)
	}
}
