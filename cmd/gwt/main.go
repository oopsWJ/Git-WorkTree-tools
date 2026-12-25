package main

import (
	"context"
	"fmt"
	"os"

	"github.com/oopsWJ/Git-WorkTree-tools/internal/cli"
	"github.com/oopsWJ/Git-WorkTree-tools/internal/jobs"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "__codegraph-worker" {
		if err := jobs.Work(context.Background(), os.Args[2:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	if err := cli.Run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "gwt:", err)
		os.Exit(1)
	}
}
