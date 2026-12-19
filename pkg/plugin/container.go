package plugin

import (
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

// ValidateRenderedContainerArgs applies the same checks as container execution.
func ValidateRenderedContainerArgs(args map[string]any) error {
	_, err := parseContainerArgs(args, false)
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
			return parsed, fmt.Errorf("invalid state: expected started, stopped or absent")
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
	result, _, err := CommonContainerExecuteWithWriteOutcome(ctx, conn, binary, args)
	return result, err
}

// CommonContainerExecuteWithWriteOutcome 执行 Docker/Podman 容器操作并返回本次调用的宿主机写入证据。
func CommonContainerExecuteWithWriteOutcome(ctx context.Context, conn ServerConnection, binary string, args map[string]interface{}) (Result, WriteOutcome, error) {
	var writes WriteOutcome
	if IsCheckMode(ctx) {
		return Result{Status: StatusSkipped, Msg: "[check mode] container mutation skipped"}, writes, nil
	}
	parsed, err := parseContainerArgs(args, false)
	if err != nil {
		return Result{Status: StatusFailed}, writes, err
	}

	if conn == nil || (binary != "docker" && binary != "podman") {
		return Result{Status: StatusFailed}, writes, errors.New("invalid container connection or engine")
	}
	r := containerReplacement{ctx: ctx, conn: conn, binary: binary, name: parsed.name}
	unlock, err := r.lock(ctx)
	if err != nil {
		return Result{Status: StatusFailed}, r.writes, fmt.Errorf("container recovery lock: %w", err)
	}
	defer unlock()
	recovered, err := r.recover()
	if err != nil {
		return Result{Status: StatusFailed}, r.writes, fmt.Errorf("recover interrupted %s replacement for %s: %w", binary, parsed.name, err)
	}
	result, err := r.apply(parsed)
	if recovered && err == nil {
		result.Status = StatusChanged
		result.Msg = "reconciled interrupted replacement; " + result.Msg
	}
	return result, r.writes, err
}

func (r *containerReplacement) apply(parsed containerArgs) (Result, error) {
	binary := r.binary
	image, state := parsed.image, parsed.state
	eName := util.ShellEscape(parsed.name)

	inspectFormat := util.ShellEscape("{{.State.Running}}:{{.Config.Image}}")
	inspectCmd := fmt.Sprintf("%s container inspect --format %s -- %s", binary, inspectFormat, eName)
	out, stderr, err := runContainerCommand(r.ctx, r.conn, inspectCmd)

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
		if _, _, err := r.runMutation(rmCmd); err != nil {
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
		if _, _, err := r.runMutation(stopCmd); err != nil {
			return Result{Status: StatusFailed}, fmt.Errorf("stop failed: %w", err)
		}
		return Result{Status: StatusChanged, Msg: "container stopped"}, nil

	case "started":
		if exists && curImage != image {
			return r.recreate(parsed, curImage, isRunning)
		}
		if !exists {
			runCmd := containerCreateCommand(binary, "run -d", parsed.name, parsed)
			if _, _, err := r.runMutation(runCmd); err != nil {
				return Result{Status: StatusFailed}, fmt.Errorf("run failed: %w", err)
			}
			return Result{Status: StatusChanged, Msg: fmt.Sprintf("container started with image %s", image)}, nil
		}
		if !isRunning {
			startCmd := fmt.Sprintf("%s start -- %s", binary, eName)
			if _, _, err := r.runMutation(startCmd); err != nil {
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
			(message == "Error: no such container "+name || message == fmt.Sprintf("Error: no such container %q", name) ||
				message == "Error: "+detail ||
				message == "Error: no such container "+name+": "+detail)
	}
	return false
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
