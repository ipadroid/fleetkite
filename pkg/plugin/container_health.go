package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
)

const (
	containerHealthTimeout       = 60 * time.Second
	containerHealthInterval      = time.Second
	containerHealthInspectFormat = "{{println (json .Name)}}{{json .State}}"

	containerHealthNone      = "none"
	containerHealthStarting  = "starting"
	containerHealthHealthy   = "healthy"
	containerHealthUnhealthy = "unhealthy"
)

func containerHealthInspectCommand(binary, id string) string {
	return fmt.Sprintf("%s container inspect --format %s -- %s",
		binary,
		util.ShellEscape(containerHealthInspectFormat),
		util.ShellEscape(id),
	)
}

// runContainerCommand 执行容器相关命令，支持通过 context 取消关闭当前 SSH session，
// 同时保留 stderr 输出与原始 *ssh.ExitError 错误类型。
// 取消时仅关闭当前 session 而不关闭底层 SSH 连接，以便调用方继续执行回滚操作。
func runContainerCommand(ctx context.Context, conn ServerConnection, cmd string) (string, string, error) {
	out, stderr, _, err := runContainerCommandAttempt(ctx, conn, cmd)
	return out, stderr, err
}

// runContainerCommandAttempt 与 runContainerCommand 行为一致，额外返回本次调用
// 是否已实际进入 session.Run（用于区分写前失败与已尝试写入）。
func runContainerCommandAttempt(ctx context.Context, conn ServerConnection, cmd string) (string, string, bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if conn == nil {
		return "", "", false, errors.New("container command connection is nil")
	}
	if err := ctx.Err(); err != nil {
		return "", "", false, err
	}

	// A stalled channel open or a peer ignoring SSH Close must not defeat
	// the health deadline. Give the session a chance to close cleanly first.
	done := make(chan struct{})
	stopped := make(chan struct{})
	abort := context.AfterFunc(ctx, func() {
		defer close(stopped)
		select {
		case <-done:
		case <-time.After(250 * time.Millisecond):
			if client := conn.GetClient(); client != nil {
				_ = client.Close()
			}
		}
	})
	defer func() {
		close(done)
		if !abort() {
			<-stopped
		}
	}()
	session, err := conn.NewSession()
	if err != nil {
		return "", "", false, errors.Join(ctx.Err(), err)
	}
	defer session.Close()

	var stdout, stderr bytes.Buffer
	session.Stdout = &stdout
	session.Stderr = &stderr

	closed := make(chan struct{})
	stop := context.AfterFunc(ctx, func() {
		defer close(closed)
		_ = session.Close()
	})
	defer func() {
		if !stop() {
			<-closed
		}
	}()

	if err := ctx.Err(); err != nil {
		return "", "", false, err
	}
	err = session.Run(cmd)
	if ctxErr := ctx.Err(); ctxErr != nil {
		if msg := strings.TrimSpace(stderr.String()); msg != "" {
			return stdout.String(), stderr.String(), true, fmt.Errorf("%w: %s", ctxErr, msg)
		}
		return stdout.String(), stderr.String(), true, ctxErr
	}
	if err != nil && stderr.Len() != 0 {
		err = fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), stderr.String(), true, err
}

// waitHealthy 按完整容器 ID 轮询检查容器运行态与健康状态。
// 仅在容器名称匹配、处于运行态且健康状态为 healthy 或无健康检查时返回 nil。
// 当健康状态为 starting 时最多等待 60 秒（每 1 秒轮询一次）；
// unhealthy、未知/异常格式、超时或取消均返回错误，且不回显完整 State。
func (r *containerReplacement) waitHealthy(ctx context.Context, id string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	if r == nil || r.conn == nil {
		return errors.New("container health check connection is nil")
	}
	if r.binary != "docker" && r.binary != "podman" {
		return fmt.Errorf("unsupported container binary: %q", r.binary)
	}
	if !fullContainerID.MatchString(id) {
		return errors.New("invalid container id for health check")
	}
	if r.name == "" {
		return errors.New("container name is required for health check")
	}

	healthCtx, cancel := context.WithTimeout(ctx, containerHealthTimeout)
	defer cancel()

	cmd := containerHealthInspectCommand(r.binary, id)

	for {
		if err := healthCtx.Err(); err != nil {
			return fmt.Errorf("wait healthy for %s: %w", r.name, err)
		}

		out, _, err := runContainerCommand(healthCtx, r.conn, cmd)
		if err != nil {
			return fmt.Errorf("inspect health for %s: %w", r.name, err)
		}

		status, err := parseContainerHealthInspect(out, r.name)
		if err != nil {
			return err
		}

		switch status {
		case containerHealthHealthy, containerHealthNone:
			return nil
		case containerHealthStarting:
			select {
			case <-healthCtx.Done():
				return fmt.Errorf("wait healthy for %s: %w", r.name, healthCtx.Err())
			case <-time.After(containerHealthInterval):
			}
		case containerHealthUnhealthy:
			return fmt.Errorf("container %s is unhealthy", r.name)
		default:
			return fmt.Errorf("container %s reported unknown health status", r.name)
		}
	}
}

type containerInspectState struct {
	Status      *string         `json:"Status"`
	Running     *bool           `json:"Running"`
	Paused      bool            `json:"Paused"`
	Restarting  bool            `json:"Restarting"`
	Dead        bool            `json:"Dead"`
	Health      json.RawMessage `json:"Health"`
	Healthcheck json.RawMessage `json:"Healthcheck"`
}

type containerHealthPayload struct {
	Status *string `json:"Status"`
}

// parseContainerHealthInspect 解析 "{{println (json .Name)}}{{json .State}}" 的输出。
// 兼容 Docker State.Health 与 Podman State.Health / State.Healthcheck 差异，
// 拒绝缺失字段、异常类型、名称不匹配及未知状态，且错误消息不包含原始 State 内容。
func parseContainerHealthInspect(out, expectedName string) (string, error) {
	trimmed := strings.TrimRight(out, "\r\n")
	lines := strings.Split(trimmed, "\n")
	if len(lines) != 2 {
		return "", errors.New("unexpected container health inspect output format")
	}

	var rawName string
	if err := json.Unmarshal([]byte(lines[0]), &rawName); err != nil {
		return "", errors.New("invalid container name in health inspect output")
	}
	actualName := strings.TrimPrefix(rawName, "/")
	if actualName != expectedName {
		return "", fmt.Errorf("container name mismatch: expected %q, got %q", expectedName, actualName)
	}

	stateBytes := bytes.TrimSpace([]byte(lines[1]))
	if len(stateBytes) == 0 || stateBytes[0] != '{' {
		return "", errors.New("invalid container state in health inspect output")
	}

	var state containerInspectState
	if err := json.Unmarshal(stateBytes, &state); err != nil {
		return "", errors.New("invalid container state JSON in health inspect output")
	}

	if state.Status == nil {
		return "", fmt.Errorf("container %s missing running status", expectedName)
	}
	if *state.Status != "running" {
		return "", fmt.Errorf("container %s is not running", expectedName)
	}
	if state.Running != nil && !*state.Running {
		return "", fmt.Errorf("container %s is not running", expectedName)
	}
	if state.Paused || state.Restarting || state.Dead {
		return "", fmt.Errorf("container %s is in abnormal state", expectedName)
	}

	healthStatus, hasHealth, err := parseHealthField(state.Health)
	if err != nil {
		return "", fmt.Errorf("container %s invalid Health field: %w", expectedName, err)
	}
	healthcheckStatus, hasHealthcheck, err := parseHealthField(state.Healthcheck)
	if err != nil {
		return "", fmt.Errorf("container %s invalid Healthcheck field: %w", expectedName, err)
	}

	switch {
	case hasHealth && hasHealthcheck:
		if healthStatus != containerHealthNone && healthcheckStatus != containerHealthNone && healthStatus != healthcheckStatus {
			return "", fmt.Errorf("container %s reported conflicting health statuses", expectedName)
		}
		if healthStatus != containerHealthNone {
			return healthStatus, nil
		}
		return healthcheckStatus, nil
	case hasHealth:
		return healthStatus, nil
	case hasHealthcheck:
		return healthcheckStatus, nil
	default:
		return containerHealthNone, nil
	}
}

func parseHealthField(raw json.RawMessage) (string, bool, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return containerHealthNone, false, nil
	}
	if trimmed[0] != '{' {
		return "", false, errors.New("expected JSON object")
	}

	var payload containerHealthPayload
	if err := json.Unmarshal(trimmed, &payload); err != nil {
		return "", false, errors.New("invalid JSON object")
	}
	if payload.Status == nil {
		return "", false, errors.New("missing status field")
	}

	switch *payload.Status {
	case "", containerHealthNone:
		return containerHealthNone, true, nil
	case containerHealthStarting:
		return containerHealthStarting, true, nil
	case containerHealthHealthy:
		return containerHealthHealthy, true, nil
	case containerHealthUnhealthy:
		return containerHealthUnhealthy, true, nil
	default:
		return "", false, errors.New("unknown status value")
	}
}
