package main

import (
	"fmt"
	"os"

	"github.com/b92c/bbstack/internal/cli"
)

func main() {
	// Fast-path for lifecycle hooks: bypasses Cobra/TUI initialization for ~10ms cold-start.
	if len(os.Args) >= 2 && os.Args[1] == "hook" {
		if err := cli.RunHookFastPath(os.Args[2:], nil); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}

	if err := cli.Execute(cli.AppHooks{}); err != nil {
		os.Exit(1)
	}
}
