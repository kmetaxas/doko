// Command doko is the Doko document management system. It offers three
// interfaces — CLI, REST API, and Web UI — all backed by the same application
// services.
package main

import (
	"os"

	"github.com/kmetaxas/doko/internal/transport/cli"
)

func main() {
	if err := cli.NewRoot().Execute(); err != nil {
		os.Exit(1)
	}
}
