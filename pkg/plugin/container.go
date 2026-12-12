package plugin

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/ipadroid/fleetkite/pkg/util"
	"golang.org/x/crypto/ssh"
)

type containerArgs struct {
	name, image, state string
	ports              []string
	env                map[string]interface{}
}

// ValidateContainerArgs validates Docker and Podman arguments before template expansion.
func ValidateContainerArgs(args map[string]interface{}) error {
	_, err := parseContainerArgs(args, true)
	return err
}

func parseContainerArgs(args map[string]interface{}, allowTemplates bool) (containerArgs, error) {
	var parsed containerArgs
	var err error
	parsed.name, err = GetStringArg(args, "name", "")
	if err != nil {
		return parsed, err
	}
	if strings.TrimSpace(parsed.name) == "" {
		return parsed, fmt.Errorf("name is required")
	}
	parsed.state, err = GetStringArg(args, "state", "started")
	if err != nil {
		return parsed, err
	}
	switch parsed.state {
	case "started", "stopped", "absent":
	default:
		if !allowTemplates || !strings.Contains(parsed.state, "{{") {
			return parsed, fmt.Errorf("invalid state: %s", parsed.state)
		}
	}
	parsed.image, err = GetStringArg(args, "image", "")
	if err != nil {
		return parsed, err
	}
	if parsed.state == "started" && strings.TrimSpace(parsed.image) == "" {
		return parsed, fmt.Errorf("image is required for state started")
	}
	for _, arg := range []struct{ key, value string }{{"name", parsed.name}, {"image", parsed.image}} {
		if allowTemplates && strings.Contains(arg.value, "{{") {
			continue
		}
		if invalidContainerToken(arg.value) {
			return parsed, fmt.Errorf("argument %s is malformed", arg.key)
		}
	}

	if !allowTemplates || !containerCollectionTemplate(args["ports"]) {
		parsed.ports, err = GetStringSliceArg(args, "ports")
		if err != nil {
			return parsed, err
		}
		for _, port := range parsed.ports {
			if allowTemplates && strings.Contains(port, "{{") {
				continue
			}
			if port == "" || invalidContainerToken(port) {
				return parsed, fmt.Errorf("argument ports contains an invalid port mapping")
			}
		}
	}
	if !allowTemplates || !containerCollectionTemplate(args["env"]) {
		parsed.env, err = GetMapArg(args, "env")
		if err != nil {
			return parsed, err
		}
		for key, value := range parsed.env {
			if key == "" || strings.ContainsAny(key, "=\x00") {
				return parsed, fmt.Errorf("argument env contains an invalid variable name")
			}
			switch v := value.(type) {
			case string:
				if strings.ContainsRune(v, 0) {
					return parsed, fmt.Errorf("argument env contains a value with NUL")
				}
			case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
			default:
				return parsed, fmt.Errorf("argument env must contain scalar values")
			}
		}
	}
	return parsed, nil
}

func invalidContainerToken(value string) bool {
	return strings.HasPrefix(value, "-") || strings.Contains(value, "{{") ||
		strings.IndexFunc(value, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0
}

func containerCollectionTemplate(value interface{}) bool {
	text, ok := value.(string)
	text = strings.TrimSpace(text)
	return ok && strings.HasPrefix(text, "{{") && strings.HasSuffix(text, "}}")
}

// CommonContainerExecute handles core logic for both docker and podman.
func CommonContainerExecute(ctx context.Context, conn ServerConnection, binary string, args map[string]interface{}) (Result, error) {
	if IsCheckMode(ctx) {
		return Result{Status: StatusSkipped, Msg: "[check mode] container mutation skipped"}, nil
	}
	parsed, err := parseContainerArgs(args, false)
	if err != nil {
		return Result{Status: StatusFailed}, err
	}

	image, state := parsed.image, parsed.state
	eName := util.ShellEscape(parsed.name)
	eImage := util.ShellEscape(image)

	inspectFormat := util.ShellEscape("{{.State.Running}}:{{.Config.Image}}")
	inspectCmd := fmt.Sprintf("%s container inspect --format %s -- %s", binary, inspectFormat, eName)
	out, stderr, err := runGenericCommand(conn, inspectCmd)

	exists := err == nil
	isRunning := false
	curImage := ""
	if exists {
		running, inspectedImage, found := strings.Cut(strings.TrimRight(out, "\r\n"), ":")
		if !found || (running != "true" && running != "false") || inspectedImage == "" ||
			invalidContainerToken(inspectedImage) {
			return Result{Status: StatusFailed}, fmt.Errorf("unexpected container inspect output: %q", out)
		}
		isRunning = running == "true"
		curImage = inspectedImage
	} else if strings.TrimSpace(out) != "" || !containerInspectMissing(binary, parsed.name, stderr, err) {
		return Result{Status: StatusFailed}, fmt.Errorf("inspect failed: %w", err)
	}

	switch state {
	case "absent":
		if !exists {
			return Result{Status: StatusOk, Msg: "container already absent"}, nil
		}
		rmCmd := fmt.Sprintf("%s rm -f -- %s", binary, eName)
		if _, _, err := runGenericCommand(conn, rmCmd); err != nil {
			return Result{Status: StatusFailed}, fmt.Errorf("failed to remove: %w", err)
		}
		return Result{Status: StatusChanged, Msg: "container removed"}, nil

	case "stopped":
		if !exists {
			return Result{Status: StatusOk, Msg: "not found"}, nil
		}
		if !isRunning {
			return Result{Status: StatusOk, Msg: "already stopped"}, nil
		}
		stopCmd := fmt.Sprintf("%s stop -- %s", binary, eName)
		if _, _, err := runGenericCommand(conn, stopCmd); err != nil {
			return Result{Status: StatusFailed}, fmt.Errorf("stop failed: %w", err)
		}
		return Result{Status: StatusChanged, Msg: "container stopped"}, nil

	case "started":
		recreate := exists && curImage != image
		if !exists || recreate {
			if recreate {
				if _, _, err := runGenericCommand(conn, fmt.Sprintf("%s rm -f -- %s", binary, eName)); err != nil {
					return Result{Status: StatusFailed}, fmt.Errorf("failed to remove before recreating: %w", err)
				}
			}
			runCmd := fmt.Sprintf("%s run -d --name %s", binary, eName)
			for _, p := range parsed.ports {
				runCmd += fmt.Sprintf(" -p %s", util.ShellEscape(p))
			}
			for k, v := range parsed.env {
				runCmd += fmt.Sprintf(" -e %s=%s", util.ShellEscape(k), util.ShellEscape(fmt.Sprint(v)))
			}
			runCmd += " -- " + eImage
			if _, _, err := runGenericCommand(conn, runCmd); err != nil {
				return Result{Status: StatusFailed}, fmt.Errorf("run failed: %w", err)
			}
			if recreate {
				return Result{Status: StatusChanged, Msg: fmt.Sprintf("container recreated with image %s", image)}, nil
			}
			return Result{Status: StatusChanged, Msg: fmt.Sprintf("container started with image %s", image)}, nil
		}
		if !isRunning {
			startCmd := fmt.Sprintf("%s start -- %s", binary, eName)
			if _, _, err := runGenericCommand(conn, startCmd); err != nil {
				return Result{Status: StatusFailed}, fmt.Errorf("start failed: %w", err)
			}
			return Result{Status: StatusChanged, Msg: "container started"}, nil
		}
		return Result{Status: StatusOk, Msg: "already running"}, nil
	}
	return Result{Status: StatusFailed}, fmt.Errorf("invalid state: %s", state)
}

func containerInspectMissing(binary, name, stderr string, err error) bool {
	var exitErr *ssh.ExitError
	if !errors.As(err, &exitErr) || exitErr.Signal() != "" {
		return false
	}
	message := strings.TrimSpace(stderr)
	switch binary {
	case "docker":
		return exitErr.ExitStatus() == 1 && (message == "Error: No such container: "+name ||
			message == "Error response from daemon: No such container: "+name ||
			message == "Error: No such object: "+name ||
			message == "Error response from daemon: No such object: "+name)
	case "podman":
		detail := fmt.Sprintf("no container with name or ID %q found: no such container", name)
		return (exitErr.ExitStatus() == 125 || exitErr.ExitStatus() == 1) &&
			(message == "Error: no such container "+name || message == "Error: "+detail ||
				message == "Error: no such container "+name+": "+detail)
	}
	return false
}

func runGenericCommand(conn ServerConnection, cmd string) (string, string, error) {
	session, err := conn.NewSession()
	if err != nil {
		return "", "", err
	}
	defer session.Close()
	var stderr bytes.Buffer
	session.Stderr = &stderr
	out, err := session.Output(cmd)
	if err != nil && stderr.Len() != 0 {
		err = fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return string(out), stderr.String(), err
}

// Helper methods that were in config but are needed here for independence
func GetStringArg(args map[string]interface{}, key string, defaultVal string) (string, error) {
	if val, ok := args[key]; ok {
		if s, ok := val.(string); ok {
			return s, nil
		}
		return "", fmt.Errorf("argument %s must be a string", key)
	}
	return defaultVal, nil
}

func GetStringSliceArg(args map[string]interface{}, key string) ([]string, error) {
	if val, ok := args[key]; ok {
		if slice, ok := val.([]interface{}); ok {
			var result []string
			for index, item := range slice {
				s, ok := item.(string)
				if !ok {
					return nil, fmt.Errorf("argument %s must contain a string at index %d", key, index)
				}
				result = append(result, s)
			}
			return result, nil
		}
		if slice, ok := val.([]string); ok {
			return slice, nil
		}
		return nil, fmt.Errorf("argument %s must be a list of strings", key)
	}
	return nil, nil
}

func GetMapArg(args map[string]interface{}, key string) (map[string]interface{}, error) {
	if val, ok := args[key]; ok {
		if m, ok := val.(map[string]interface{}); ok {
			return m, nil
		}
		return nil, fmt.Errorf("argument %s must be a map", key)
	}
	return nil, nil
}
