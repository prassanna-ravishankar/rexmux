// Command rexmux is agent-to-agent mail for coding agents running in Rex.
package main

import (
	"fmt"
	"os"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) > 1 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	fmt.Fprintln(os.Stderr, "rexmux: prototype in progress; see DESIGN.md")
	os.Exit(1)
}
