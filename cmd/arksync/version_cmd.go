package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
)

// version defaults to "dev" for a local `go build`. Release builds (EMP01.1)
// override it via -ldflags "-X main.version=...", so it must be a var, not
// a const.
var version = "dev"

func cmdVersion(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("version", flag.ContinueOnError)
	fs.SetOutput(stderr)
	var jsonOutput bool
	fs.BoolVar(&jsonOutput, "json", false, "emit machine-readable JSON")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return ExitSuccess
		}
		return ExitGeneralError
	}

	if jsonOutput {
		_ = writeJSON(stdout, map[string]string{"version": version})
		return ExitSuccess
	}
	fmt.Fprintf(stdout, "arksync %s\n", version)
	return ExitSuccess
}
