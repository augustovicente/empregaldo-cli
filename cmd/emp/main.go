// Command emp is the local-first database CLI for job-search and concurso
// tracking bots. It is the single writer of the SQLite database.
package main

import (
	"os"

	"github.com/augustovicente/empregaldo-cli/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
