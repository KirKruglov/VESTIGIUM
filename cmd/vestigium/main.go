// Command vestigium is the entry point for the vestigium CLI.
package main

import (
	"os"

	"github.com/KirKruglov/vestigium/internal/command"
)

func main() {
	if err := command.NewRootCommand().Execute(); err != nil {
		os.Exit(1)
	}
}
