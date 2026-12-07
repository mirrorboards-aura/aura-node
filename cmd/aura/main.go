package main

import (
	"os"

	_ "pkg.akt.dev/go/sdkutil"

	"pkg.akt.dev/node/v2/cmd/aura/cmd"
)

// In main we call the rootCmd
func main() {
	rootCmd, _ := cmd.NewRootCmd()

	if err := cmd.Execute(rootCmd, "AURA"); err != nil {
		os.Exit(1)
	}
}
