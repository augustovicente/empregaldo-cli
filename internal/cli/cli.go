// Package cli dispatches emp subcommands and owns the exit-code contract.
package cli

import (
	"os"

	"github.com/augustovicente/empregaldo-cli/internal/commands"
)

// Run executes emp with the given arguments (without the program name) and
// returns the process exit code: 0 ok, 1 usage/runtime error, 2 not found,
// 3 policy conflict.
func Run(args []string) int {
	code := commands.Dispatch(args)
	os.Stdout.Sync()
	os.Stderr.Sync()
	return code
}
