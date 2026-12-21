package commands_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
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

// TestStatsFunnelSinceValidation: bad dates are usage errors.
func TestStatsFunnelSinceValidation(t *testing.T) {
	setup(t)
	if code, _ := run("stats", "funnel"); code != commands.ExitErr {
		t.Fatalf("missing --since: exit = %d, want %d", code, commands.ExitErr)
	}
	if code, _ := run("stats", "funnel", "--since", "yesterday"); code != commands.ExitErr {
		t.Fatalf("bad --since: exit = %d, want %d", code, commands.ExitErr)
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
