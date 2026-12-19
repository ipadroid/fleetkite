package executor

import (
	"encoding/json"
	"sync/atomic"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// runState is reset as a unit, including when preflight or a callback fails.
// A no_log child copies the handles and can disable counts independently.
type runState struct {
	extensions *extension.PluginResolver
	builtins   map[string]plugin.Plugin
	semaphore  chan struct{}
	facts      *hostFacts
	connPool   *SSHConnectionPool
	counts     *taskOutcomeAccumulator
}

// TaskRunner executes tasks on servers. Configure it between runs.
type TaskRunner struct {
	runState
	policy          *plugin.SensitivePolicy
	monitor         *runMonitor
	running         *atomic.Bool // shared by shallow copies, including no_log children
	config          *config.Config
	timeout         time.Duration
	taskTimeout     time.Duration
	logger          *logger.Logger
	maxConcurrency  int
	taskTags        config.TaskTags
	jsonSummaryPath string // Path to save JSON summary
	htmlReportPath  string
	summary         ExecutionSummaryJSON
	historyFile     string                // Path to save execution history
	progressEventCb ProgressEventCallback // Rich event callback
	checkMode       bool                  // Dry-run check mode
	diffMode        bool                  // Output unified diff
}

// SetTaskTimeout overrides the default action timeout independently of SSH setup.
func (tr *TaskRunner) SetTaskTimeout(timeout time.Duration) {
	tr.taskTimeout = timeout
}

func (tr *TaskRunner) configuredTaskTimeout(task config.Task) time.Duration {
	if timeout := task.ActionTimeout(); timeout > 0 {
		return timeout
	}
	return tr.taskTimeout
}

func (tr *TaskRunner) actionTimeout(task config.Task) time.Duration {
	if timeout := tr.configuredTaskTimeout(task); timeout > 0 {
		return timeout
	}
	return tr.timeout
}

// NewTaskRunner creates a new task runner. When sharing the parent logger,
// defer ReleaseSecretScope until all runs and their diagnostics are finished.
func NewTaskRunner(cfg *config.Config, timeout time.Duration, logger *logger.Logger, maxConcurrency int, tags []string) *TaskRunner {
	if maxConcurrency <= 0 {
		maxConcurrency = 5
	}
	if timeout <= 0 {
		timeout = 30 * time.Second
	}

	var sensitive config.SensitiveConfig
	if cfg.Global.Sensitive != nil {
		sensitive = *cfg.Global.Sensitive
	}
	tr := &TaskRunner{
		policy:         plugin.NewSensitivePolicy(sensitive.Keywords, sensitive.Patterns),
		monitor:        new(runMonitor),
		running:        new(atomic.Bool),
		config:         cfg,
		timeout:        timeout,
		logger:         logger.WithSecretScope(),
		maxConcurrency: maxConcurrency,
		taskTags:       config.TaskTags{Include: tags},
	}
	tr.logger.AddSecrets(cfg.Global.DefaultPassword, cfg.Global.DefaultRootPassword, cfg.Global.BecomePassword, cfg.Global.DefaultKeyPassphrase)
	for _, server := range cfg.Servers {
		tr.logger.AddSecrets(server.Password, server.RootPassword, server.KeyPassphrase)
		tr.logger.AddSecrets(tr.policy.SensitiveValues(cfg.TargetVars(server))...)
	}
	raw, _ := json.Marshal(cfg)
	var values interface{}
	_ = json.Unmarshal(raw, &values)
	tr.logger.AddSecrets(tr.policy.SensitiveValues(values)...)
	tr.logger.AddSecrets(tr.policy.SensitiveValues(cfg.ExtraVars)...)
	return tr
}

// Redact applies this runner's private redaction registry to an error or message.
func (tr *TaskRunner) Redact(text string) string { return tr.logger.Redact(text) }

// ReleaseSecretScope removes this runner's contribution to parent log masking.
// Call only after the last run and after reporting errors to the parent.
// The runner still redacts its own diagnostics after release.
func (tr *TaskRunner) ReleaseSecretScope() {
	if tr != nil {
		tr.logger.ReleaseSecretScope()
	}
}

func (tr *TaskRunner) newConnectionPool() *SSHConnectionPool {
	// Build pool config from global config
	poolConfig := DefaultPoolConfig
	poolConfig.Timeout = tr.timeout

	// Override with global config if available
	if tr.config.Global.ConnectionPool != nil {
		if tr.config.Global.ConnectionPool.MaxIdleTime != "" {
			if dur, err := time.ParseDuration(tr.config.Global.ConnectionPool.MaxIdleTime); err == nil {
				poolConfig.MaxIdleTime = dur
			}
		}
		if tr.config.Global.ConnectionPool.MaxPoolSize > 0 {
			poolConfig.MaxPoolSize = tr.config.Global.ConnectionPool.MaxPoolSize
		}
		if tr.config.Global.ConnectionPool.CleanupInterval != "" {
			if dur, err := time.ParseDuration(tr.config.Global.ConnectionPool.CleanupInterval); err == nil {
				poolConfig.CleanupInterval = dur
			}
		}
	}

	return NewSSHConnectionPool(poolConfig)
}

// SetJSONSummaryPath sets the path for saving JSON execution summary
func (tr *TaskRunner) SetJSONSummaryPath(path string) {
	tr.jsonSummaryPath = path
}

func (tr *TaskRunner) SetHTMLReportPath(path string) {
	tr.htmlReportPath = path
}

// SetHistoryFile sets the path for saving execution history
func (tr *TaskRunner) SetHistoryFile(path string) {
	tr.historyFile = path
}

// SetCheckMode enables or disables dry-run check mode
func (tr *TaskRunner) SetCheckMode(check bool) {
	tr.checkMode = check
}

// SetDiffMode enables or disables unified diff output
func (tr *TaskRunner) SetDiffMode(diff bool) {
	tr.diffMode = diff
}

// SetProgressEventCallback sets a callback function to receive structured real-time execution events with diff
func (tr *TaskRunner) SetProgressEventCallback(cb ProgressEventCallback) {
	tr.progressEventCb = cb
}

func (tr *TaskRunner) SetSkipTags(tags []string) {
	tr.taskTags.Skip = tags
}
