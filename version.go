package fleetkite

import (
	_ "embed"
	"strings"
)

//go:embed VERSION
var version string

// Version returns the base version used by the desktop app and CLI.
func Version() string {
	return strings.TrimSpace(version)
}
