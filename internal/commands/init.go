package commands

import (
	"flag"
	"fmt"
	"os"

	"github.com/augustovicente/empregaldo-cli/internal/db"
)

func cmdInit(args []string) int {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	home := fs.String("home", "", "base directory for data/ (default: current directory)")
	jsonOut := fs.Bool("json", false, "machine-readable output")
	if err := parseInterspersed(fs, args); err != nil {
		return ExitErr
	}

	path := dbPath(*home)
	conn, err := db.Open(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "emp init: %v\n", err)
		return ExitErr
	}
	defer conn.Close()

	applied, err := db.Migrate(conn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "emp init: %v\n", err)
		return ExitErr
	}
	tables, err := db.TableNames(conn)
	if err != nil {
		fmt.Fprintf(os.Stderr, "emp init: %v\n", err)
		return ExitErr
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"path":               path,
			"migrations_applied": applied,
			"tables":             len(tables),
			"fresh":              applied > 0,
		})
	}
	if applied == 0 {
		fmt.Printf("already initialized: %s · schema up to date · %d tables\n", path, len(tables))
	} else {
		fmt.Printf("initialized: %s · %d migration applied · %d tables\n", path, applied, len(tables))
	}
	return ExitOK
}
