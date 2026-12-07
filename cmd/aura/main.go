package main

import (
	"os"

	_ "github.com/mirrorboards-aura/aura-chain-sdk/go/sdkutil"

	"github.com/mirrorboards-aura/aura-node/cmd/aura/cmd"
)

// In main we call the rootCmd
func main() {
	rootCmd, _ := cmd.NewRootCmd()

	if err := cmd.Execute(rootCmd, "AURA"); err != nil {
		os.Exit(1)
	}
}
