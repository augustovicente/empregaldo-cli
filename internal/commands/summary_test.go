package commands_test

import (
	"encoding/json"
	"strings"
	"testing"
)

type summaryJSON struct {
	Date         string `json:"date"`
	Applications struct {
		Total          int            `json:"total"`
		SubmittedToday int            `json:"submitted_today"`
		ByStatus       map[string]int `json:"by_status"`
	} `json:"applications"`
	ConcursosOpen []struct {
		ID           int    `json:"id"`
		Orgao        string `json:"orgao"`
		NextDueAt    string `json:"next_due_at"`
		NextDueKind  string `json:"next_due_kind"`
		NextDueTitle string `json:"next_due_title"`
	} `json:"concursos_open"`
	PendingActions struct {
		Deadlines []struct {
			ID      int    `json:"id"`
			Title   string `json:"title"`
			DueAt   string `json:"due_at"`
			Overdue bool   `json:"overdue"`
		} `json:"deadlines"`
		Emails []struct {
			ID      int    `json:"id"`
			Kind    string `json:"kind"`
			Company string `json:"company"`
		} `json:"emails"`
	} `json:"pending_actions"`
}

func decodeSummary(t *testing.T, out string) summaryJSON {
	t.Helper()
	var s summaryJSON
	if err := json.Unmarshal([]byte(out), &s); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	return s
}

// TestSummarySections seeds every section and checks the digest: today's
// submissions, status totals, open concursos ordered by next due date and
// the pending owner actions (7-day deadline window + action-needed emails).
func TestSummarySections(t *testing.T) {
	setup(t)

	// Two applications submitted today, one prepared then rejected.
	mustRun(t, "app", "submit", "--url", "https://jobs.example.com/fixture/s1",
		"--company", "Alpha Fixtures", "--role", "Engineer")
	mustRun(t, "app", "submit", "--url", "https://jobs.example.com/fixture/s2",
		"--company", "Beta Fixtures", "--role", "Analyst")
	mustRun(t, "app", "add", "--url", "https://jobs.example.com/fixture/s3",
		"--company", "Gamma Fixtures", "--role", "Clerk")
	mustRun(t, "app", "reject", "3")

	// Three concursos: two open, one already closed.
	mustRun(t, "concurso", "add", "--orgao", "Board Open", "--cargo", "Analista", "--close", dateOffset(5))
	mustRun(t, "concurso", "add", "--orgao", "Board Exam", "--cargo", "Tecnico", "--prova", dateOffset(2))
	mustRun(t, "concurso", "add", "--orgao", "Board Closed", "--close", dateOffset(1))
	mustRun(t, "concurso", "update", "1", "--status", "aberto")
	mustRun(t, "concurso", "update", "2", "--status", "aberto")
	mustRun(t, "concurso", "update", "3", "--status", "encerrado")

	// The tracked deadline for concurso #1 is nearer than its close date.
	mustRun(t, "deadline", "add", "--domain", "concurso", "--ref", "1",
		"--title", "Pagar taxa", "--due", dateOffset(1))
	// Pending actions: overdue + soon count, far and done do not.
	mustRun(t, "deadline", "add", "--domain", "personal", "--title", "Overdue action", "--due", dateOffset(-2))
	mustRun(t, "deadline", "add", "--domain", "personal", "--title", "Far action", "--due", dateOffset(30))
	mustRun(t, "deadline", "add", "--domain", "personal", "--title", "Done action", "--due", dateOffset(1))
	mustRun(t, "deadline", "done", "4")

	// One action-needed email, one informational email, one archived action.
	mustRun(t, "email", "log", "--message-id", "m1", "--kind", "interview_invite",
		"--company", "Alpha Fixtures", "--action-needed")
	mustRun(t, "email", "log", "--message-id", "m2", "--kind", "confirmation",
		"--company", "Beta Fixtures")
	mustRun(t, "email", "log", "--message-id", "m3", "--kind", "test",
		"--company", "Gamma Fixtures", "--action-needed", "--archived")

	out := mustRun(t, "summary", "--json")
	s := decodeSummary(t, out)

	if s.Date != dateOffset(0) {
		t.Errorf("date = %q, want %q", s.Date, dateOffset(0))
	}
	if s.Applications.SubmittedToday != 2 {
		t.Errorf("submitted_today = %d, want 2", s.Applications.SubmittedToday)
	}
	if s.Applications.Total != 3 {
		t.Errorf("total = %d, want 3", s.Applications.Total)
	}
	wantStatus := map[string]int{"submitted": 2, "rejected": 1, "prepared": 0}
	for status, want := range wantStatus {
		if got := s.Applications.ByStatus[status]; got != want {
			t.Errorf("by_status[%s] = %d, want %d", status, got, want)
		}
	}
	if len(s.Applications.ByStatus) != len(commandsStatuses()) {
		t.Errorf("by_status has %d keys, want every status (%d)",
			len(s.Applications.ByStatus), len(commandsStatuses()))
	}

	if len(s.ConcursosOpen) != 2 {
		t.Fatalf("concursos_open = %+v, want the 2 open ones", s.ConcursosOpen)
	}
	// Board Open: deadline in 1d beats close in 5d. Board Exam: prova in 2d.
	if s.ConcursosOpen[0].Orgao != "Board Open" || s.ConcursosOpen[0].NextDueAt != dateOffset(1) ||
		s.ConcursosOpen[0].NextDueKind != "deadline" || s.ConcursosOpen[0].NextDueTitle != "Pagar taxa" {
		t.Errorf("concursos_open[0] = %+v, want Board Open with the 1d deadline", s.ConcursosOpen[0])
	}
	if s.ConcursosOpen[1].Orgao != "Board Exam" || s.ConcursosOpen[1].NextDueKind != "prova" {
		t.Errorf("concursos_open[1] = %+v, want Board Exam by prova date", s.ConcursosOpen[1])
	}

	if len(s.PendingActions.Deadlines) != 2 {
		t.Fatalf("pending deadlines = %+v, want overdue + soon only", s.PendingActions.Deadlines)
	}
	if s.PendingActions.Deadlines[0].Title != "Overdue action" || !s.PendingActions.Deadlines[0].Overdue {
		t.Errorf("pending deadlines[0] = %+v, want the overdue one first", s.PendingActions.Deadlines[0])
	}
	if s.PendingActions.Deadlines[1].Title != "Pagar taxa" || s.PendingActions.Deadlines[1].Overdue {
		t.Errorf("pending deadlines[1] = %+v, want Pagar taxa not overdue", s.PendingActions.Deadlines[1])
	}
	if len(s.PendingActions.Emails) != 1 || s.PendingActions.Emails[0].ID != 1 ||
		s.PendingActions.Emails[0].Kind != "interview_invite" {
		t.Errorf("pending emails = %+v, want only the non-archived action-needed one", s.PendingActions.Emails)
	}

	// The alias emits the exact same document.
	if alias := mustRun(t, "status", "--json"); alias != out {
		t.Errorf("emp status --json differs from emp summary --json:\n%s\nvs\n%s", alias, out)
	}

	// Human output stays compact but keeps every section.
	text := mustRun(t, "summary")
	for _, want := range []string{
		"submitted today: 2", "concursos open (2)", "actions pending (3)",
		"Board Open", "Overdue action", "interview_invite",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("summary output missing %q:\n%s", want, text)
		}
	}
}

// TestSummaryEmpty: every section is present and JSON lists are [] not null.
func TestSummaryEmpty(t *testing.T) {
	setup(t)

	out := mustRun(t, "summary", "--json")
	s := decodeSummary(t, out)
	if s.Applications.Total != 0 || s.Applications.SubmittedToday != 0 {
		t.Errorf("applications = %+v, want zeros", s.Applications)
	}
	if s.ConcursosOpen == nil || s.PendingActions.Deadlines == nil || s.PendingActions.Emails == nil {
		t.Errorf("empty sections must be [] not null: %s", out)
	}
	text := mustRun(t, "summary")
	for _, want := range []string{"concursos open: none", "actions pending: none"} {
		if !strings.Contains(text, want) {
			t.Errorf("summary output missing %q:\n%s", want, text)
		}
	}
}

// commandsStatuses mirrors the status enum for the by_status key count. It is
// read back from `emp schema --json` so the test never hardcodes the list.
func commandsStatuses() []string {
	var res struct {
		Enums map[string][]string `json:"enums"`
	}
	code, out := run("schema", "--json")
	if code != 0 {
		return nil
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		return nil
	}
	return res.Enums["job_applications.status"]
}
