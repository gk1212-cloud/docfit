package main

import (
	"os"

	"github.com/gk1212-cloud/docfit/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:], os.Stdout, os.Stderr))
}
