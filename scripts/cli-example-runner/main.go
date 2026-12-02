// cli-example-runner combines a private connection profile with a reusable suite.
// The real CLI still performs all parsing, validation and execution.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"syscall"

	"gopkg.in/yaml.v3"
)

func readMapping(path string) (map[string]interface{}, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc map[string]interface{}
	if err := yaml.Unmarshal(data, &doc); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if len(doc) == 0 {
		return nil, fmt.Errorf("%s must contain a YAML mapping", path)
	}
	return doc, nil
}

// merge recursively merges mappings. Profile values override suite defaults;
// sequences (including servers) are replaced as a whole, never appended.
func merge(dst, overrides map[string]interface{}) {
	for key, value := range overrides {
		left, leftOK := dst[key].(map[string]interface{})
		right, rightOK := value.(map[string]interface{})
		if leftOK && rightOK {
			merge(left, right)
		} else {
			dst[key] = value
		}
	}
}

func execute(connection, suite, binary, command string, args []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
	profile, err := readMapping(connection)
	if err != nil {
		return 2, err
	}
	// Keep task definitions in the suite; a connection profile only supplies
	// connection settings, inventory, concurrency and feature variables.
	for key := range profile {
		switch key {
		case "global", "servers", "inventory", "concurrency", "vars":
		default:
			return 2, fmt.Errorf("unsupported connection profile field %q", key)
		}
	}
	doc, err := readMapping(suite)
	if err != nil {
		return 2, err
	}
	merge(doc, profile)
	data, err := yaml.Marshal(doc)
	if err != nil {
		return 2, err
	}
	// Place beside the suite so roles, includes and fixtures retain their base.
	file, err := os.CreateTemp(filepath.Dir(suite), ".cli-test-*.yml")
	if err != nil {
		return 2, err
	}
	defer os.Remove(file.Name())
	if _, err := file.Write(data); err != nil {
		file.Close()
		return 2, err
	}
	if err := file.Close(); err != nil {
		return 2, err
	}
	path, err := filepath.Abs(file.Name())
	if err != nil {
		return 2, err
	}
	cmd := exec.Command(binary, append([]string{command, "--config", path}, args...)...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
	if err := cmd.Start(); err != nil {
		return 2, err
	}
	// Give the CLI a chance to cancel SSH work and let our deferred cleanup run.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(signals)
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case sig := <-signals:
			_ = cmd.Process.Signal(sig)
		case <-done:
		}
	}()
	if err := cmd.Wait(); err != nil {
		var status *exec.ExitError
		if errors.As(err, &status) {
			return status.ExitCode(), nil
		}
		return 2, err
	}
	return 0, nil
}

func main() {
	connection := flag.String("connection", "examples/cli-tests/connection.local.yml", "private connection profile")
	suite := flag.String("suite", "examples/cli-tests/full.yml", "suite YAML file")
	binary := flag.String("binary", "./fleetkite", "fleetkite executable (build it first)")
	command := flag.String("command", "run", "FleetKite command: run, validate or inspect")
	flag.Parse()
	switch *command {
	case "run", "validate", "inspect":
	default:
		fmt.Fprintln(os.Stderr, "command must be run, validate or inspect")
		os.Exit(2)
	}
	code, err := execute(*connection, *suite, *binary, *command, flag.Args(), os.Stdin, os.Stdout, os.Stderr)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
	}
	os.Exit(code)
}
