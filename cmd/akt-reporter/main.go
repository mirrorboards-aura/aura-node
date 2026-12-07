// Command akt-reporter is the Aura sink reporter.
package main

import (
	"os"

	"github.com/mirrorboards-aura/aura-node/cmd/akt-reporter/cmd"
)

func main() {
	os.Exit(cmd.Execute(cmd.NewRootCmd()))
}
