package commands

import (
	"fmt"
	"os"
)

// Dispatch routes the first argument to a command and returns its exit code.
func Dispatch(args []string) int {
	if len(args) == 0 {
		printUsage(os.Stderr)
		return ExitErr
	}
	name, rest := args[0], args[1:]
	switch name {
	case "help", "-h", "--help":
		printUsage(os.Stdout)
		return ExitOK
	case "version", "--version":
		fmt.Println("emp dev")
		return ExitOK
	}
	fn, ok := registry[name]
	if !ok {
		fmt.Fprintf(os.Stderr, "emp: unknown command %q\n\n", name)
		printUsage(os.Stderr)
		return ExitErr
	}
	return fn(rest)
}

var registry = map[string]func([]string) int{
	"init":    cmdInit,
	"schema":  cmdSchema,
	"profile": cmdProfile,
	"app":     cmdApp,
	"run":     cmdRun,
	"stats":   cmdStats,
	"export":  cmdExport,
	"import":  cmdImport,
}

func printUsage(w *os.File) {
	fmt.Fprint(w, `emp — local-first database CLI for job-search and concurso tracking

Usage:
  emp <command> [subcommand] [flags]

Commands:
  init      create the database and run migrations
  schema    print the verb→table mapping and the DDL
  profile   get|set|list preference keys
  app       check|add|submit|block|skip|status|list applications
  run       start|finish|list automation runs
  stats     funnel — counts by status, source and block reason
  export    readme — render the applications markdown view
  import    readme|logs — ingest legacy markdown/flat-log files

Conventions:
  --json            machine-readable output on every read command
  --actor <name>    who is writing (default "agent"), recorded in audit_log
  --home <dir>      base directory for data/empregaldo.db (default: cwd)
  EMPREGALDO_DB     env var overriding the database path entirely

Exit codes: 0 ok · 1 error · 2 not found · 3 policy conflict
`)
}
