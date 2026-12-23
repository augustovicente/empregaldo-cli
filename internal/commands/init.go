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
		return exitFor(err)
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
	// Honest counts: 13 domain tables + the schema_migrations bookkeeping
	// table (14 rows in sqlite_master in total).
	domainTables, migrationTables := 0, 0
	for _, name := range tables {
		if name == "schema_migrations" {
			migrationTables++
		} else {
			domainTables++
		}
	}

	if *jsonOut {
		return emitJSON(map[string]any{
			"path":               path,
			"migrations_applied": applied,
			"domain_tables":      domainTables,
			"schema_migrations":  migrationTables,
			"tables_total":       len(tables),
			"fresh":              applied > 0,
		})
	}
	if applied == 0 {
		fmt.Printf("already initialized: %s · schema up to date · %d domain tables + schema_migrations\n",
			path, domainTables)
	} else {
		fmt.Printf("initialized: %s · %d migration applied · %d domain tables + schema_migrations\n",
			path, applied, domainTables)
	}
	return ExitOK
}
