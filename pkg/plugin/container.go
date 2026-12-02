package plugin

import (
	"bytes"
	"context"
	"fmt"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/util"
)

// CommonContainerExecute handles core logic for both docker and podman safely
func CommonContainerExecute(ctx context.Context, conn ServerConnection, binary string, args map[string]interface{}) (Result, error) {
	if IsCheckMode(ctx) {
		return Result{Status: StatusSkipped, Msg: "[check mode] container mutation skipped"}, nil
	}
	name, _ := GetStringArg(args, "name", "")
	image, _ := GetStringArg(args, "image", "")
	state, _ := GetStringArg(args, "state", "started")
	ports, _ := GetStringSliceArg(args, "ports")
	env, _ := GetMapArg(args, "env")

	if name == "" {
		return Result{Status: StatusFailed}, fmt.Errorf("name is required")
	}

	eName := util.ShellEscape(name)
	eImage := util.ShellEscape(image)

	// 1. Inspect
	inspectFormat := util.ShellEscape("{{.State.Running}}:{{.Config.Image}}")
	inspectCmd := fmt.Sprintf("%s inspect --format %s %s", binary, inspectFormat, eName)

	out, err := runGenericCommand(conn, inspectCmd)

	exists := err == nil
	isRunning := false
	curImage := ""
	if exists {
		out = strings.TrimSpace(out)
		parts := strings.SplitN(out, ":", 2)
		if len(parts) >= 2 {
			isRunning = (parts[0] == "true")
			curImage = parts[1]
		}
	}

	switch state {
	case "absent":
		if !exists {
			return Result{Status: StatusOk, Msg: "container already absent"}, nil
		}
		rmCmd := fmt.Sprintf("%s rm -f %s", binary, eName)
		if _, err := runGenericCommand(conn, rmCmd); err != nil {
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
		stopCmd := fmt.Sprintf("%s stop %s", binary, eName)
		if _, err := runGenericCommand(conn, stopCmd); err != nil {
			return Result{Status: StatusFailed}, fmt.Errorf("stop failed: %w", err)
		}
		return Result{Status: StatusChanged, Msg: "container stopped"}, nil

	case "started":
		recreate := exists && curImage != image
		if !exists || recreate {
			if recreate {
				runGenericCommand(conn, fmt.Sprintf("%s rm -f %s", binary, eName))
			}
			runCmd := fmt.Sprintf("%s run -d --name %s", binary, eName)
			for _, p := range ports {
				runCmd += fmt.Sprintf(" -p %s", util.ShellEscape(p))
			}
			for k, v := range env {
				runCmd += fmt.Sprintf(" -e %s=%s", util.ShellEscape(k), util.ShellEscape(fmt.Sprint(v)))
			}
			runCmd += " " + eImage
			if _, err := runGenericCommand(conn, runCmd); err != nil {
				return Result{Status: StatusFailed}, fmt.Errorf("run failed: %w", err)
			}
			if recreate {
				return Result{Status: StatusChanged, Msg: fmt.Sprintf("container recreated with image %s", image)}, nil
			}
			return Result{Status: StatusChanged, Msg: fmt.Sprintf("container started with image %s", image)}, nil
		}
		if !isRunning {
			startCmd := fmt.Sprintf("%s start %s", binary, eName)
			if _, err := runGenericCommand(conn, startCmd); err != nil {
				return Result{Status: StatusFailed}, fmt.Errorf("start failed: %w", err)
			}
			return Result{Status: StatusChanged, Msg: "container started"}, nil
		}
		return Result{Status: StatusOk, Msg: "already running"}, nil
	}
	return Result{Status: StatusFailed}, fmt.Errorf("invalid state: %s", state)
}

func runGenericCommand(conn ServerConnection, cmd string) (string, error) {
	session, err := conn.NewSession()
	if err != nil {
		return "", err
	}
	defer session.Close()
	var stderr bytes.Buffer
	session.Stderr = &stderr
	out, err := session.Output(cmd)
	if err != nil {
		return string(out), fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return string(out), nil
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
			for _, item := range slice {
				if s, ok := item.(string); ok {
					result = append(result, s)
				}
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
