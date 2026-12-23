package commands_test

import (
	"strings"
	"testing"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

// TestHelpExitCodes: every --help path exits 0 and works without a database.
func TestHelpExitCodes(t *testing.T) {
	t.Setenv("EMPREGALDO_DB", t.TempDir()+"/never-created.db")

	tests := [][]string{
		{"--help"},
		{"help"},
		{"app", "--help"},
		{"app", "-h"},
		{"app", "help"},
		{"app", "list", "--help"},
		{"app", "status", "--help"},
		{"app", "reject", "--help"},
		{"stats", "--help"},
		{"stats", "funnel", "--help"},
		{"stats", "responses-by-source", "--help"},
		{"stats", "blocked", "--help"},
		{"schema", "--help"},
		{"summary", "--help"},
		{"status", "--help"},
		{"concurso", "list", "--help"},
		{"deadline", "due", "--help"},
	}
	for _, args := range tests {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			if code, out := run(args...); code != commands.ExitOK {
				t.Fatalf("exit = %d, want %d\n%s", code, commands.ExitOK, out)
			}
		})
	}
}

// TestGroupUsageWithoutSubcommand: a bare group command is still a usage
// error (help is only help when asked for).
func TestGroupUsageWithoutSubcommand(t *testing.T) {
	t.Setenv("EMPREGALDO_DB", t.TempDir()+"/never-created.db")
	for _, cmd := range []string{
		"app", "stats", "concurso", "deadline", "email", "export",
		"import", "lesson", "profile", "run", "source",
	} {
		t.Run(cmd, func(t *testing.T) {
			if code, out := run(cmd); code != commands.ExitErr {
				t.Fatalf("exit = %d, want %d\n%s", code, commands.ExitErr, out)
			}
		})
	}
}

// TestGroupHelpListsSubcommands: the help text is the discoverable surface.
func TestGroupHelpListsSubcommands(t *testing.T) {
	app := mustRun(t, "app", "--help")
	for _, want := range []string{
		"check", "add", "submit", "block", "skip", "status", "reject", "list",
		"--since", "--today", "--limit", "--compact",
	} {
		if !strings.Contains(app, want) {
			t.Errorf("emp app --help missing %q", want)
		}
	}

	stats := mustRun(t, "stats", "--help")
	for _, want := range []string{"funnel", "responses-by-source", "blocked", "--since", "--json"} {
		if !strings.Contains(stats, want) {
			t.Errorf("emp stats --help missing %q", want)
		}
	}
}
