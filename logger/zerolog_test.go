package logger

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLogLevelIsLocalToEachLogger(t *testing.T) {
	dir := t.TempDir()
	verbosePath := filepath.Join(dir, "verbose.log")
	quietPath := filepath.Join(dir, "quiet.log")
	verbose := NewLogger(&LogConfig{Level: "debug", OutputPath: verbosePath})
	quiet := NewLogger(&LogConfig{Level: "warn", OutputPath: quietPath})
	verbose.Debug("verbose debug entry")
	quiet.Info("quiet info entry")
	quiet.Warn("quiet warning entry")
	if err := verbose.Close(); err != nil {
		t.Fatal(err)
	}
	if err := quiet.Close(); err != nil {
		t.Fatal(err)
	}
	verboseContents, err := os.ReadFile(verbosePath)
	if err != nil {
		t.Fatal(err)
	}
	quietContents, err := os.ReadFile(quietPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(verboseContents), "verbose debug entry") || strings.Contains(string(quietContents), "quiet info entry") || !strings.Contains(string(quietContents), "quiet warning entry") {
		t.Fatal("logger instances did not maintain independent log levels")
	}
}
