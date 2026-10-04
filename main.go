// Command spruce is a TUI front-end over the package upgrade workflows already
// on the system. It never reimplements a package manager — each backend drives
// the real tool and streams progress back to the UI.
package main

import (
	"os"

	"go.dalton.dog/spruce/cmd"
)

func main() {
	if err := cmd.Execute(); err != nil {
		os.Exit(1)
	}
}
