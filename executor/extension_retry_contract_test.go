package executor

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// newExtensionScriptError 通过真实 Goja 外置插件运行一次抛出异常的脚本，
// 返回未导出字段构成的 *extension.ScriptError。调用方需在 synctest.Test 之外执行。
func newExtensionScriptError(t *testing.T, msg string) error {
	t.Helper()

	dir := t.TempDir()
	const manifest = `apiVersion: fleetkite.io/v1
kind: Plugin
id: demo/retry-err
version: 1.0.0
title: Retry Error Fixture
description: Produce a real extension.ScriptError for retry contract tests
runtime: {type: goja, entry: index.js}
permissions: []
argsSchema: {type: object, additionalProperties: false, properties: {msg: {type: string}}}
examples: [{name: Example, args: {}}]
`
	const script = `module.exports = (h, a) => {
	throw new Error(a.msg);
};`
	for name, data := range map[string]string{"manifest.yaml": manifest, "index.js": script} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}

	store := extension.Store(t.TempDir())
	bundle, err := store.Install(extension.Directory(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Approve(bundle, nil); err != nil {
		t.Fatal(err)
	}
	resolver := store.NewResolver(extension.ProjectLock{
		Version: 1,
		Plugins: map[string]extension.Pin{
			"demo/retry-err": {Version: bundle.Manifest.Version, Digest: bundle.Digest},
		},
	}, true)
	selected, err := resolver.Resolve("demo/retry-err")
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := selected.Prepare(extension.Invocation{Args: map[string]any{"msg": msg}})
	if err != nil {
		t.Fatal(err)
	}

	_, execErr := prepared.Execute(t.Context(), &extensionHost{})
	var scriptErr *extension.ScriptError
	if !errors.As(execErr, &scriptErr) {
		t.Fatalf("expected *extension.ScriptError, got %T: %v", execErr, execErr)
	}
	return execErr
}

// TestExtensionRetryContract 锁定外置插件在重试循环（until/retries）中的契约：
//   - 一旦发生 host.operation(OperationApplied) 写入，后续无论 worker 丢回执、
//     子 context deadline 超时还是无条件覆盖的脚本报错，都必须只尝试一次并保留写入警告/失败；
//   - 未发生写入的普通错误、仅 check mode 下的 OperationWouldChange 错误，
//     以及正常成功但 until 尚未满足的情况，仍须按配置继续重试。
func TestExtensionRetryContract(t *testing.T) {
	scriptErr := newExtensionScriptError(t, "script failed after apply")

	t.Run("applied_then_worker_lost_receipt", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
			vs := plugin.NewVariableStore()
			task := config.Task{
				Name:    "ext-write-lost-receipt",
				Type:    "demo/write",
				Until:   "false",
				Retries: 3,
				Delay:   1,
			}

			calls := 0
			result, err := runAttempts(t.Context(), task, vs, tr.logger, func() (*plugin.Result, error) {
				calls++
				host := &extensionHost{}
				host.operation("fs.write", extension.OperationApplied, "")
				action := tr.extensionResult(task.Type, extension.APIVersion, host, extension.Output{}, errors.New("worker exited without response"))
				return tr.evaluateAttempt(task, vs, action, true)
			})

			if calls != 1 {
				t.Fatalf("expected 1 attempt after OperationApplied + lost receipt, got %d (err=%v)", calls, err)
			}
			if err == nil || !strings.Contains(err.Error(), "changes were applied before the error") {
				t.Fatalf("expected applied-state warning in error, got %v", err)
			}
			if result == nil || result.Status != plugin.StatusFailed || !strings.Contains(result.Msg, "changes were applied before the error") {
				t.Fatalf("expected failed result preserving applied-state warning, got %+v", result)
			}
		})
	})

	t.Run("applied_then_subcontext_deadline", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
			vs := plugin.NewVariableStore()
			task := config.Task{
				Name:    "ext-write-subcontext-deadline",
				Type:    "demo/write",
				Until:   "false",
				Retries: 3,
				Delay:   1,
			}

			calls := 0
			// 父 context 未取消，模拟单次调用的子 context 超时返回 DeadlineExceeded。
			result, err := runAttempts(t.Context(), task, vs, tr.logger, func() (*plugin.Result, error) {
				calls++
				host := &extensionHost{}
				host.operation("fs.write", extension.OperationApplied, "")
				subErr := fmt.Errorf("plugin invocation timed out: %w", context.DeadlineExceeded)
				action := tr.extensionResult(task.Type, extension.APIVersion, host, extension.Output{}, subErr)
				return tr.evaluateAttempt(task, vs, action, true)
			})

			if calls != 1 {
				t.Fatalf("expected 1 attempt after OperationApplied + sub-context deadline, got %d (err=%v)", calls, err)
			}
			if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "changes were applied before the error") {
				t.Fatalf("expected DeadlineExceeded with applied-state warning, got %v", err)
			}
			if result == nil || result.Status != plugin.StatusFailed || !strings.Contains(result.Msg, "changes were applied before the error") {
				t.Fatalf("expected failed result preserving applied-state warning, got %+v", result)
			}
		})
	})

	t.Run("applied_then_script_error", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
			vs := plugin.NewVariableStore()
			task := config.Task{
				Name:    "ext-write-script-error",
				Type:    "demo/write",
				Until:   "false",
				Retries: 3,
				Delay:   1,
			}

			calls := 0
			result, err := runAttempts(t.Context(), task, vs, tr.logger, func() (*plugin.Result, error) {
				calls++
				host := &extensionHost{}
				host.operation("fs.write", extension.OperationApplied, "")
				action := tr.extensionResult(task.Type, extension.APIVersion, host, extension.Output{}, scriptErr)
				return tr.evaluateAttempt(task, vs, action, true)
			})

			if calls != 1 {
				t.Fatalf("expected 1 attempt after OperationApplied + script error, got %d (err=%v)", calls, err)
			}
			if err == nil {
				t.Fatalf("expected failure after applied script error, got nil")
			}
			if result == nil || result.Status != plugin.StatusFailed || !strings.Contains(result.Msg, "changes were applied before the error") || !strings.Contains(result.Msg, "script failed after apply") {
				t.Fatalf("expected failed result preserving script error and applied-state warning, got %+v", result)
			}
		})
	})

	t.Run("no_write_plain_error_retries", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
			vs := plugin.NewVariableStore()
			task := config.Task{
				Name:    "ext-probe-plain-error",
				Type:    "demo/probe",
				Until:   "false",
				Retries: 3,
				Delay:   1,
			}

			start := time.Now()
			calls := 0
			result, err := runAttempts(t.Context(), task, vs, tr.logger, func() (*plugin.Result, error) {
				calls++
				host := &extensionHost{}
				action := tr.extensionResult(task.Type, extension.APIVersion, host, extension.Output{}, errors.New("temporary transport failure"))
				return tr.evaluateAttempt(task, vs, action, true)
			})

			if calls != 3 || time.Since(start) != 2*time.Second {
				t.Fatalf("expected 3 attempts over 2s for plain error without writes, got calls=%d elapsed=%s err=%v", calls, time.Since(start), err)
			}
			if err == nil || result == nil || result.Status != plugin.StatusFailed || strings.Contains(result.Msg, "changes were applied") {
				t.Fatalf("expected failed result without applied-state warning, got result=%+v err=%v", result, err)
			}
		})
	})

	t.Run("check_mode_would_change_error_retries", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
			tr.checkMode = true
			vs := plugin.NewVariableStore()
			task := config.Task{
				Name:    "ext-check-would-change",
				Type:    "demo/check",
				Until:   "false",
				Retries: 3,
				Delay:   1,
			}

			start := time.Now()
			calls := 0
			result, err := runAttempts(t.Context(), task, vs, tr.logger, func() (*plugin.Result, error) {
				calls++
				host := &extensionHost{check: true}
				host.operation("fs.write", extension.OperationWouldChange, "")
				action := tr.extensionResult(task.Type, extension.APIVersion, host, extension.Output{}, errors.New("temporary check failure"))
				return tr.evaluateAttempt(task, vs, action, true)
			})

			if calls != 3 || time.Since(start) != 2*time.Second {
				t.Fatalf("expected 3 attempts over 2s for check mode WouldChange error, got calls=%d elapsed=%s err=%v", calls, time.Since(start), err)
			}
			if err == nil || result == nil || result.Status != plugin.StatusFailed || strings.Contains(result.Msg, "changes were applied") {
				t.Fatalf("expected failed result without applied-state warning, got result=%+v err=%v", result, err)
			}
		})
	})

	t.Run("success_until_not_met_retries", func(t *testing.T) {
		synctest.Test(t, func(t *testing.T) {
			tr := NewTaskRunner(&config.Config{}, time.Second, logger.NewDiscardLogger(), 1, nil)
			vs := plugin.NewVariableStore()
			task := config.Task{
				Name:    "ext-wait-until-not-met",
				Type:    "demo/wait",
				Until:   "result.ready == true",
				Retries: 3,
				Delay:   1,
			}

			start := time.Now()
			calls := 0
			result, err := runAttempts(t.Context(), task, vs, tr.logger, func() (*plugin.Result, error) {
				calls++
				host := &extensionHost{}
				host.operation("service.status", extension.OperationUnchanged, "")
				out := extension.Output{Message: "pending", Data: map[string]any{"ready": false}}
				action := tr.extensionResult(task.Type, extension.APIVersion, host, out, nil)
				return tr.evaluateAttempt(task, vs, action, true)
			})

			if calls != 3 || time.Since(start) != 2*time.Second {
				t.Fatalf("expected 3 attempts over 2s when until is not met, got calls=%d elapsed=%s err=%v", calls, time.Since(start), err)
			}
			if err == nil || result == nil || result.Status != plugin.StatusFailed || !strings.Contains(result.Msg, "until condition not met") {
				t.Fatalf("expected until exhaustion failure, got result=%+v err=%v", result, err)
			}
		})
	})
}
