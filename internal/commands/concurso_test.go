package commands_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

func dateOffset(days int) string {
	return time.Now().AddDate(0, 0, days).Format("2006-01-02")
}

func TestConcursoAddValidation(t *testing.T) {
	setup(t)

	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"missing orgao", []string{"concurso", "add", "--cargo", "X"}, commands.ExitErr},
		{"invalid status", []string{"concurso", "add", "--orgao", "Board A", "--status", "nope"}, commands.ExitErr},
		{"invalid modality", []string{"concurso", "add", "--orgao", "Board A", "--modality", "temp"}, commands.ExitErr},
		{"invalid close date", []string{"concurso", "add", "--orgao", "Board A", "--close", "someday"}, commands.ExitErr},
		{"valid add", []string{"concurso", "add", "--orgao", "Board A", "--cargo", "Analyst", "--close", dateOffset(10)}, commands.ExitOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if code, out := run(tc.args...); code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
		})
	}
	if n := tableCount(t, "concursos"); n != 1 {
		t.Fatalf("concursos rows = %d, want only the valid one", n)
	}
}

// TestConcursoAddUpsert: re-sending the same natural key (orgao, cargo,
// state) updates in place — a tracker run must not create duplicates.
func TestConcursoAddUpsert(t *testing.T) {
	setup(t)

	first := mustRun(t, "concurso", "add", "--orgao", "Fixture Board", "--cargo", "Tech", "--close", dateOffset(5))
	if !containsStr(first, "created") {
		t.Fatalf("first add output: %s", first)
	}
	second := mustRun(t, "concurso", "add", "--orgao", "fixture board", "--cargo", "Tech", "--close", dateOffset(6))
	if !containsStr(second, "updated") {
		t.Fatalf("second add output: %s", second)
	}
	if n := tableCount(t, "concursos"); n != 1 {
		t.Fatalf("concursos rows = %d, want 1", n)
	}

	// The updated close date won the.
	out := mustRun(t, "concurso", "list", "--json")
	var rows []struct {
		Close string `json:"inscricao_close"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rows) != 1 || rows[0].Close != dateOffset(6) {
		t.Fatalf("rows = %+v, want single row closing %s", rows, dateOffset(6))
	}
}

func TestConcursoUpdate(t *testing.T) {
	setup(t)
	mustRun(t, "concurso", "add", "--orgao", "Fixture Board", "--cargo", "Clerk")

	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"missing id", []string{"concurso", "update"}, commands.ExitErr},
		{"unknown id", []string{"concurso", "update", "99", "--status", "aberto"}, commands.ExitNotFound},
		{"no fields", []string{"concurso", "update", "1"}, commands.ExitErr},
		{"invalid status", []string{"concurso", "update", "1", "--status", "nope"}, commands.ExitErr},
		{"valid update", []string{"concurso", "update", "1", "--status", "aberto", "--banca", "Fixture Banca"}, commands.ExitOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if code, out := run(tc.args...); code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
		})
	}

	out := mustRun(t, "concurso", "list", "--status", "aberto", "--json")
	var rows []struct {
		Banca string `json:"banca"`
	}
	if err := json.Unmarshal([]byte(out), &rows); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if len(rows) != 1 || rows[0].Banca != "Fixture Banca" {
		t.Fatalf("rows = %+v, want updated banca", rows)
	}
}

// TestConcursoDueWindow: closes inside the window only; past and far-future
// closes never appear.
func TestConcursoDueWindow(t *testing.T) {
	setup(t)
	mustRun(t, "concurso", "add", "--orgao", "Board Past", "--close", dateOffset(-3))
	mustRun(t, "concurso", "add", "--orgao", "Board Soon", "--close", dateOffset(5))
	mustRun(t, "concurso", "add", "--orgao", "Board Far", "--close", dateOffset(90))

	tests := []struct {
		name string
		in   string
		want []string // orgaos expected, in order
	}{
		{"default 30d window", "30d", []string{"Board Soon"}},
		{"window past far board", "120d", []string{"Board Soon", "Board Far"}},
		{"one day window excludes soon", "1d", nil},
		{"absolute cutoff", dateOffset(10), []string{"Board Soon"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			out := mustRun(t, "concurso", "due", "--in", tc.in, "--json")
			var rows []struct {
				Orgao string `json:"orgao"`
			}
			if err := json.Unmarshal([]byte(out), &rows); err != nil {
				t.Fatalf("invalid json: %v\n%s", err, out)
			}
			if len(rows) != len(tc.want) {
				t.Fatalf("rows = %+v, want %+v", rows, tc.want)
			}
			for i, w := range tc.want {
				if rows[i].Orgao != w {
					t.Fatalf("rows[%d] = %s, want %s (all: %+v)", i, rows[i].Orgao, w, rows)
				}
			}
		})
	}

	if code, _ := run("concurso", "due", "--in", "soon"); code != commands.ExitErr {
		t.Fatalf("invalid --in: exit = %d, want %d", code, commands.ExitErr)
	}
}

func TestConcursoAction(t *testing.T) {
	setup(t)
	mustRun(t, "concurso", "add", "--orgao", "Fixture Board")

	tests := []struct {
		name     string
		args     []string
		wantExit int
	}{
		{"missing id", []string{"concurso", "action", "--kind", "inscrito"}, commands.ExitErr},
		{"unknown concurso", []string{"concurso", "action", "99", "--kind", "inscrito"}, commands.ExitNotFound},
		{"invalid kind", []string{"concurso", "action", "1", "--kind", "nope"}, commands.ExitErr},
		{"valid action", []string{"concurso", "action", "1", "--kind", "inscrito", "--detail", "done"}, commands.ExitOK},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if code, out := run(tc.args...); code != tc.wantExit {
				t.Fatalf("exit = %d, want %d\n%s", code, tc.wantExit, out)
			}
		})
	}
	if n := tableCount(t, "concursos_actions"); n != 1 {
		t.Fatalf("concursos_actions rows = %d, want 1", n)
	}
	// Every successful write leaves an audit row (add + action; failed
	// validations never reach the write path).
	if n := tableCount(t, "audit_log"); n != 2 {
		t.Fatalf("audit_log rows = %d, want 2", n)
	}
}

func containsStr(s, sub string) bool {
	return len(s) >= len(sub) && (func() bool {
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				return true
			}
		}
		return false
	})()
}
