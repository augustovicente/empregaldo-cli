package commands_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

// seedAnalytics builds a small dataset through the CLI: two sources, three
// submitted applications, one counted response, one non-response email and
// two blocked attempts inside a run.
func seedAnalytics(t *testing.T) {
	t.Helper()
	setup(t)
	mustRun(t, "run", "start", "--kind", "job_applications", "--target", "5")
	mustRun(t, "source", "add", "--name", "alpha")
	mustRun(t, "source", "add", "--name", "beta")

	mustRun(t, "app", "submit", "--url", "https://jobs.example.com/fixture/ana-1",
		"--company", "Fixture Corp", "--role", "Engineer", "--source", "alpha")
	mustRun(t, "app", "submit", "--url", "https://jobs.example.com/fixture/ana-2",
		"--company", "Fixture Corp", "--role", "Engineer", "--source", "alpha")
	mustRun(t, "app", "submit", "--url", "https://jobs.example.com/fixture/ana-3",
		"--company", "Fixture Corp", "--role", "Engineer", "--source", "beta")

	// App 1 gets a response (and a second one that must not double count at
	// the stats level either), app 3 only a confirmation.
	mustRun(t, "email", "log", "--message-id", "ana-m1", "--kind", "interview_invite", "--app", "1")
	mustRun(t, "email", "log", "--message-id", "ana-m2", "--kind", "test", "--app", "1")
	mustRun(t, "email", "log", "--message-id", "ana-m3", "--kind", "confirmation", "--app", "3")

	mustRun(t, "app", "block", "--url", "https://jobs.example.com/fixture/ana-4", "--reason", "captcha")
	mustRun(t, "app", "block", "--url", "https://jobs.example.com/fixture/ana-5", "--reason", "dead_link")
}

func TestStatsResponsesBySource(t *testing.T) {
	seedAnalytics(t)
	since := dateOffset(-1)

	out := mustRun(t, "stats", "responses-by-source", "--since", since, "--json")
	var report struct {
		Since   string `json:"since"`
		Sources []struct {
			Source       string  `json:"source"`
			Applications int     `json:"applications"`
			Responses    int     `json:"responses"`
			Rate         float64 `json:"response_rate"`
		} `json:"sources"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if report.Since != since {
		t.Errorf("since = %q, want %q", report.Since, since)
	}
	bySource := map[string][2]int{}
	rates := map[string]float64{}
	for _, r := range report.Sources {
		bySource[r.Source] = [2]int{r.Applications, r.Responses}
		rates[r.Source] = r.Rate
	}
	if got := bySource["alpha"]; got != [2]int{2, 1} {
		t.Errorf("alpha apps/responses = %v, want [2 1] (all: %+v)", got, report.Sources)
	}
	if got := bySource["beta"]; got != [2]int{1, 0} {
		t.Errorf("beta apps/responses = %v, want [1 0] (all: %+v)", got, report.Sources)
	}
	if rates["alpha"] != 0.5 {
		t.Errorf("alpha rate = %v, want 0.5", rates["alpha"])
	}

	// A future window has no activity.
	out = mustRun(t, "stats", "responses-by-source", "--since", dateOffset(7), "--json")
	var future struct {
		Sources []struct {
			Source string `json:"source"`
		} `json:"sources"`
	}
	if err := json.Unmarshal([]byte(out), &future); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(future.Sources) != 0 {
		t.Errorf("future window sources = %+v, want none", future.Sources)
	}
}

func TestStatsBlocked(t *testing.T) {
	seedAnalytics(t)

	out := mustRun(t, "stats", "blocked", "--since", dateOffset(-1), "--json")
	var report struct {
		Blocked map[string]int `json:"blocked_reasons"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if report.Blocked["captcha"] != 1 || report.Blocked["dead_link"] != 1 || len(report.Blocked) != 2 {
		t.Fatalf("blocked = %v, want captcha 1 + dead_link 1", report.Blocked)
	}

	// The histogram is windowed: nothing was blocked after tomorrow.
	out = mustRun(t, "stats", "blocked", "--since", dateOffset(7), "--json")
	var future struct {
		Blocked map[string]int `json:"blocked_reasons"`
	}
	if err := json.Unmarshal([]byte(out), &future); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(future.Blocked) != 0 {
		t.Fatalf("future window blocked = %v, want none", future.Blocked)
	}
}

// TestExportInsights renders insights.md from seeded data and checks the
// numbers land in the markdown.
func TestExportInsights(t *testing.T) {
	seedAnalytics(t)
	since := dateOffset(-1)
	out := filepath.Join(t.TempDir(), "insights.md")

	mustRun(t, "export", "insights", "--since", since, "--out", out)
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read rendered insights: %v", err)
	}
	md := string(data)
	for _, want := range []string{
		"window: since " + since,
		"| submitted | 3 |",
		"| alpha | 2 | 1 | 50.0% |",
		"| beta | 1 | 0 | 0.0% |",
		"| captcha | 1 |",
		"| dead_link | 1 |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("insights.md missing %q\n---\n%s", want, md)
		}
	}

	// --json emits the underlying numbers instead of markdown.
	jsonOut := mustRun(t, "export", "insights", "--since", since, "--json")
	var report struct {
		Since  string `json:"since"`
		Funnel struct {
			Total int `json:"total"`
		} `json:"funnel"`
		Responses []struct {
			Source string `json:"source"`
		} `json:"responses_by_source"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &report); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, jsonOut)
	}
	if report.Since != since || report.Funnel.Total != 3 || len(report.Responses) != 2 {
		t.Fatalf("report = %+v, want since %s, total 3, 2 sources", report, since)
	}

	// Validation: --since always required, --out required without --json.
	if code, _ := run("export", "insights", "--out", out); code != commands.ExitErr {
		t.Fatalf("missing --since: exit = %d, want %d", code, commands.ExitErr)
	}
	if code, _ := run("export", "insights", "--since", since); code != commands.ExitErr {
		t.Fatalf("missing --out: exit = %d, want %d", code, commands.ExitErr)
	}
	if code, _ := run("export", "insights", "--since", "yesterday", "--out", out); code != commands.ExitErr {
		t.Fatalf("bad --since: exit = %d, want %d", code, commands.ExitErr)
	}
}

// TestExportReport renders the full activity report: the windowed analytics
// plus the current operational state (open deadlines, next concursos).
func TestExportReport(t *testing.T) {
	seedAnalytics(t)
	since := dateOffset(-1)
	mustRun(t, "deadline", "add", "--domain", "personal", "--title", "Already done", "--due", dateOffset(2))
	mustRun(t, "deadline", "add", "--domain", "personal", "--title", "Renew docs", "--due", dateOffset(5))
	mustRun(t, "deadline", "done", "1")
	mustRun(t, "concurso", "add", "--orgao", "Board Past", "--cargo", "Intern", "--close", dateOffset(-10))
	mustRun(t, "concurso", "add", "--orgao", "Board Far", "--cargo", "Clerk", "--close", dateOffset(30))
	mustRun(t, "concurso", "add", "--orgao", "Board Soon", "--cargo", "Analyst", "--close", dateOffset(5), "--status", "aberto")

	out := filepath.Join(t.TempDir(), "report.md")
	mustRun(t, "export", "report", "--since", since, "--out", out)
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("read rendered report: %v", err)
	}
	md := string(data)
	for _, want := range []string{
		"window: since " + since,
		"| submitted | 3 |",
		"| alpha | 2 | 1 | 50.0% |",
		"| captcha | 1 |",
		"| personal | Renew docs |",
		// Same date format as concurso list, not an RFC3339 timestamp.
		"| " + dateOffset(5) + " | Board Soon | Analyst | aberto |",
	} {
		if !strings.Contains(md, want) {
			t.Errorf("report.md missing %q\n---\n%s", want, md)
		}
	}
	if strings.Contains(md, "Already done") {
		t.Errorf("report.md lists a done deadline\n---\n%s", md)
	}
	if strings.Contains(md, "Board Past") {
		t.Errorf("report.md lists an already-closed concurso\n---\n%s", md)
	}
	if strings.Index(md, "Board Soon") > strings.Index(md, "Board Far") {
		t.Errorf("concursos not ordered by closing date\n---\n%s", md)
	}

	// --json emits the underlying rows instead of markdown.
	jsonOut := mustRun(t, "export", "report", "--since", since, "--json")
	var report struct {
		Since  string `json:"since"`
		Funnel struct {
			Total int `json:"total"`
		} `json:"funnel"`
		OpenDeadlines []struct {
			Title string `json:"title"`
		} `json:"open_deadlines"`
		Concursos []struct {
			Orgao string `json:"orgao"`
			Close string `json:"close"`
		} `json:"concursos_by_close"`
	}
	if err := json.Unmarshal([]byte(jsonOut), &report); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, jsonOut)
	}
	if report.Since != since || report.Funnel.Total != 3 {
		t.Fatalf("report = %+v, want since %s and total 3", report, since)
	}
	if len(report.OpenDeadlines) != 1 || report.OpenDeadlines[0].Title != "Renew docs" {
		t.Fatalf("open deadlines = %+v, want only Renew docs", report.OpenDeadlines)
	}
	if len(report.Concursos) != 2 || report.Concursos[0].Orgao != "Board Soon" {
		t.Fatalf("concursos = %+v, want Board Soon first and Board Past excluded", report.Concursos)
	}
	if report.Concursos[0].Close != dateOffset(5) {
		t.Fatalf("close = %q, want %q (YYYY-MM-DD)", report.Concursos[0].Close, dateOffset(5))
	}

	// A future window empties the analytics but keeps current state.
	futureOut := filepath.Join(t.TempDir(), "future.md")
	mustRun(t, "export", "report", "--since", dateOffset(7), "--out", futureOut)
	data, err = os.ReadFile(futureOut)
	if err != nil {
		t.Fatalf("read future report: %v", err)
	}
	future := string(data)
	if !strings.Contains(future, "| **total** | **0** |") {
		t.Errorf("future report funnel not empty\n---\n%s", future)
	}
	if !strings.Contains(future, "Board Soon") {
		t.Errorf("future report dropped the operational sections\n---\n%s", future)
	}

	// Validation: --since always required, --out required without --json.
	if code, _ := run("export", "report", "--out", out); code != commands.ExitErr {
		t.Fatalf("missing --since: exit = %d, want %d", code, commands.ExitErr)
	}
	if code, _ := run("export", "report", "--since", since); code != commands.ExitErr {
		t.Fatalf("missing --out: exit = %d, want %d", code, commands.ExitErr)
	}
	if code, _ := run("export", "report", "--since", "yesterday", "--out", out); code != commands.ExitErr {
		t.Fatalf("bad --since: exit = %d, want %d", code, commands.ExitErr)
	}
}
