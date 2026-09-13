// Command syncgo is the single binary providing both the syncgo CLI and
// the background sync daemon (constitution Principle I: Library-First —
// this file is a thin adapter over internal/cli).
package main

import (
	"fmt"
	"os"

	"github.com/hugoltsp/go-sync/internal/cli"
)

func main() {
	if err := cli.NewRootCommand().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
