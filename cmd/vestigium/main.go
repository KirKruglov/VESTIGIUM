// Command vestigium is the entry point for the vestigium CLI.
package main

import (
	"os"

	"github.com/KirKruglov/vestigium/internal/command"
)

// version is the build version, overridable at link time with
// -ldflags "-X main.version=X.Y.Z". It defaults to "dev" for local builds.
var version = "dev"

func main() {
	os.Exit(command.Execute(version))
}
