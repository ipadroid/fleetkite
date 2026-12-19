package sdk

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/executor"
	"github.com/ipadroid/fleetkite/logger"
	"github.com/ipadroid/fleetkite/pkg/extension"
	_ "github.com/ipadroid/fleetkite/plugins"
	"github.com/ipadroid/fleetkite/sdk/store"
	"gopkg.in/yaml.v3"
)

// ExecutionRunner wraps the task execution engine
type ExecutionRunner struct {
	sdk      *FleetKite
	mu       sync.RWMutex
	running  map[int64]context.CancelFunc // executionID -> cancel
	queue    []*queuedExecution
	draining bool
}

// NewExecutionRunner creates a new ExecutionRunner
func NewExecutionRunner(sdk *FleetKite) *ExecutionRunner {
	return &ExecutionRunner{
		sdk:     sdk,
		running: make(map[int64]context.CancelFunc),
	}
}

// Start initiates execution asynchronously and returns execution ID immediately
func (r *ExecutionRunner) Start(ctx context.Context, projectID int64, onProgress func(Progress)) (int64, error) {
	return r.StartWithOptions(ctx, projectID, ExecutionOptions{}, onProgress)
}

// StartWithOptions initiates execution asynchronously with options and returns execution ID immediately
func (r *ExecutionRunner) StartWithOptions(ctx context.Context, projectID int64, opts ExecutionOptions, onProgress func(Progress)) (int64, error) {
	cfg, timeout, err := r.prepareExecution(projectID, opts)
	if err != nil {
		return 0, err
	}
	if _, err := cfg.ResolvePlugins(true); err != nil {
		return 0, fmt.Errorf("check project plugins before execution: %w", err)
	}

	return r.startConfigured(ctx, projectID, cfg, opts, timeout, onProgress)
}

func (r *ExecutionRunner) startConfigured(ctx context.Context, projectID int64, cfg *config.Config, opts ExecutionOptions, timeout time.Duration, onProgress func(Progress)) (int64, error) {
	if opts.Queue {
		return r.enqueue(ctx, projectID, cfg, opts, timeout, onProgress)
	}
	execID, logPath, err := r.createExecutionRecord(projectID, "running", opts)
	if err != nil {
		return 0, err
	}

	runCtx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	r.running[execID] = cancel
	r.mu.Unlock()

	go func() {
		defer func() {
			r.mu.Lock()
			delete(r.running, execID)
			r.mu.Unlock()
			cancel()
		}()

		_ = r.runTaskRunner(runCtx, execID, cfg, opts, timeout, logPath, onProgress)
	}()

	return execID, nil
}

// Execute runs a project synchronously and reports progress via callback
func (r *ExecutionRunner) Execute(ctx context.Context, projectID int64, onProgress func(Progress)) error {
	return r.ExecuteWithOptions(ctx, projectID, ExecutionOptions{}, onProgress)
}

// ExecuteWithOptions runs a project synchronously with options and reports progress via callback
func (r *ExecutionRunner) ExecuteWithOptions(ctx context.Context, projectID int64, opts ExecutionOptions, onProgress func(Progress)) error {
	cfg, timeout, err := r.prepareExecution(projectID, opts)
	if err != nil {
		return err
	}

	execID, logPath, err := r.createExecutionRecord(projectID, "running", opts)
	if err != nil {
		return err
	}

	runCtx, cancel := context.WithCancel(ctx)
	r.mu.Lock()
	r.running[execID] = cancel
	r.mu.Unlock()

	defer func() {
		r.mu.Lock()
		delete(r.running, execID)
		r.mu.Unlock()
		cancel()
	}()

	return r.runTaskRunner(runCtx, execID, cfg, opts, timeout, logPath, onProgress)
}

func (r *ExecutionRunner) createExecutionRecord(projectID int64, status string, opts ExecutionOptions) (int64, string, error) {
	logDir := filepath.Join(r.sdk.store.DataDir(), "executions")
	if err := os.MkdirAll(logDir, 0700); err != nil {
		return 0, "", fmt.Errorf("create execution log directory: %w", err)
	}
	file, err := os.CreateTemp(logDir, fmt.Sprintf("%d_*.log", projectID))
	if err != nil {
		return 0, "", fmt.Errorf("create execution log file: %w", err)
	}
	logPath := file.Name()
	if err := file.Close(); err != nil {
		_ = os.Remove(logPath)
		return 0, "", fmt.Errorf("close execution log file: %w", err)
	}
	triggerSource := strings.TrimSpace(opts.TriggerSource)
	if triggerSource == "" {
		if opts.adHoc {
			triggerSource = "adhoc"
		} else {
			triggerSource = "manual"
		}
	}
	now := time.Now()
	id, err := r.sdk.store.CreateExecution(&store.Execution{
		ProjectID:         projectID,
		Status:            status,
		Summary:           "{}",
		LogPath:           logPath,
		StartedAt:         now,
		HeartbeatNS:       now.UnixNano(),
		TriggerSource:     triggerSource,
		ScheduledTaskID:   opts.ScheduledTaskID,
		ScheduledTaskName: opts.ScheduledTaskName,
	})
	if err != nil {
		_ = os.Remove(logPath)
		return 0, "", err
	}
	return id, logPath, nil
}

func (r *ExecutionRunner) prepareExecution(projectID int64, opts ExecutionOptions) (*config.Config, time.Duration, error) {
	project, err := r.sdk.store.GetProject(projectID)
	if err != nil {
		return nil, 0, err
	}
	defaults, err := r.sdk.store.GetGlobalConfig()
	if err != nil {
		return nil, 0, err
	}
	cfg, err := r.buildConfig(project, defaults)
	if err != nil {
		return nil, 0, err
	}
	if err := applyOptionsToConfig(cfg, opts); err != nil {
		return nil, 0, err
	}
	if err := validateExecutionConfig(cfg); err != nil {
		return nil, 0, err
	}
	return cfg, time.Duration(defaults.TimeoutSeconds) * time.Second, nil
}

func validateExecutionConfig(cfg *config.Config) error {
	if err := cfg.Validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	if !executor.HasExecutionTargets(cfg) {
		return fmt.Errorf("%w: no play matches the selected hosts", ErrInvalidConfig)
	}
	return nil
}

func applyOptionsToConfig(cfg *config.Config, opts ExecutionOptions) error {
	cfg.ExtraVars = opts.ExtraVars
	if opts.Concurrency > 0 {
		cfg.Concurrency = opts.Concurrency
	}
	if opts.TaskTimeout < 0 {
		return fmt.Errorf("%w: task timeout must be positive", ErrInvalidConfig)
	}
	// Also accept the space separated selectors used by existing desktop runs.
	cfg.ExecutionLimit = strings.Join(strings.Fields(opts.Limit), ",")
	if cfg.ExecutionLimit != "" {
		matched := executor.MatchTargets(cfg, cfg.ExecutionLimit)
		if len(matched) == 0 {
			return fmt.Errorf("%w: host limit matched no servers", ErrInvalidConfig)
		}
		if opts.restrictInventory {
			// A security audit's selected asset list is its entire authorized scope.
			cfg.Servers = matched
			cfg.ExecutionLimit = ""
		}
	}
	return nil
}

// runTaskRunner configures and executes TaskRunner, updating execution status in store
func (r *ExecutionRunner) runTaskRunner(ctx context.Context, execID int64, cfg *config.Config, opts ExecutionOptions, timeout time.Duration, logPath string, onProgress func(Progress)) error {
	logConfig := &logger.LogConfig{
		Level:      cfg.Global.LogLevel,
		OutputPath: logPath,
		Console:    false,
	}
	runnerLogger := logger.NewLogger(logConfig)
	defer runnerLogger.Close()

	concurrency := cfg.Concurrency
	if concurrency <= 0 {
		concurrency = 5
	}

	taskRunner := executor.NewTaskRunner(cfg, timeout, runnerLogger, min(concurrency, len(cfg.Servers)), config.ParseTags(opts.Tags))
	defer taskRunner.ReleaseSecretScope()
	taskRunner.SetTaskTimeout(opts.TaskTimeout)
	taskRunner.SetSkipTags(config.ParseTags(opts.SkipTags))
	taskRunner.SetCheckMode(opts.CheckMode)
	taskRunner.SetDiffMode(opts.DiffMode)

	replay := executionReplay{keepOutput: opts.adHoc}

	taskRunner.SetProgressEventCallback(func(e executor.ProgressEvent) {
		progress := Progress{ExecutionID: execID, TaskID: e.TaskID, Timestamp: time.Now().UTC().Format(time.RFC3339Nano),
			Type: e.Type, Phase: e.Phase, Play: e.Play, Task: e.Task, Host: e.Host, AssetID: e.AssetID, HostName: e.HostName,
			HostPort: e.HostPort, HostUser: e.HostUser, Status: e.Status, Line: e.Line, Err: e.Err, Diff: e.Diff}
		replay.record(progress)
		if onProgress != nil {
			onProgress(progress)
		}
	})

	checkpointCtx, stopCheckpoints := context.WithCancel(context.Background())
	checkpointsDone := make(chan struct{})
	go func() {
		defer close(checkpointsDone)
		ticker := time.NewTicker(3 * time.Second)
		defer ticker.Stop()
		offset, wasTruncated := 0, false
		for {
			select {
			case <-checkpointCtx.Done():
				return
			case at := <-ticker.C:
				batch, changed := replay.checkpoint(offset, wasTruncated, at)
				var payload []byte
				var err error
				if changed {
					payload, err = json.Marshal(batch)
				}
				if err == nil {
					err = r.sdk.store.SaveExecutionCheckpoint(execID, at, string(payload))
				}
				if err != nil {
					runnerLogger.Warnf("save execution checkpoint: %v", err)
					continue
				}
				offset += len(batch.Events)
				wasTruncated = batch.Truncated
			}
		}
	}()
	runErr := taskRunner.RunWithContext(ctx)
	stopCheckpoints()
	<-checkpointsDone

	now := time.Now()
	result := taskRunner.Summary()
	replay.details.Report = &result
	publicResult := result
	publicResult.Servers = nil
	status := "success"
	errMessage := ""
	if ctx.Err() != nil || errors.Is(runErr, context.Canceled) {
		status, runErr = "stopped", ErrExecutionStopped
	} else if runErr != nil {
		status, errMessage = "failed", taskRunner.Redact(runErr.Error())
	}
	summaryBytes, _ := json.Marshal(ExecutionSummary{
		OK: result.Tasks.OK, Changed: result.Tasks.Changed, Failed: result.Tasks.Failed,
		Result: &publicResult, FailureReason: errMessage,
	})
	summaryStr := string(summaryBytes)
	details, err := json.Marshal(replay.details)
	if err == nil {
		err = r.sdk.store.FinishExecution(execID, status, summaryStr, now, string(details))
	}
	if err != nil {
		runnerLogger.Errorf("save execution details: %v", err)
		if fallbackErr := r.sdk.store.UpdateExecution(execID, status, summaryStr, &now); fallbackErr != nil {
			runnerLogger.Errorf("save execution status: %v", fallbackErr)
		}
	}
	if onProgress != nil {
		onProgress(Progress{ExecutionID: execID, Type: "execution_" + status, Status: status, Err: errMessage})
	}
	return runErr
}

// buildConfig constructs a config.Config from a Project model or stored plays/tasks.
func (r *ExecutionRunner) buildConfig(project *store.Project, defaults *store.GlobalConfig) (*config.Config, error) {
	r.sdk.mu.RLock()
	defer r.sdk.mu.RUnlock()
	root, err := r.projectConfigRoot(project, defaults)
	if err != nil {
		return nil, err
	}
	base, err := r.projectWorkspace(project, defaults)
	if err != nil {
		return nil, err
	}
	cfg, _, err := r.loadProjectConfig(root, base, r.sdk.privateRoleWorkspace(project))
	return cfg, err
}

func (r *ExecutionRunner) projectWorkspace(project *store.Project, defaults *store.GlobalConfig) (string, error) {
	if project.BundleDirectory != "" {
		if info, err := os.Lstat(project.BundleDirectory); err != nil || !info.IsDir() {
			return "", fmt.Errorf("project assets directory is missing: %s", project.BundleDirectory)
		}
		return project.BundleDirectory, nil
	}
	if base := strings.TrimSpace(defaults.WorkspaceDir); base != "" {
		return base, nil
	}
	return r.sdk.store.DataDir(), nil
}

func (r *ExecutionRunner) projectConfigRoot(project *store.Project, defaults *store.GlobalConfig) (map[string]interface{}, error) {
	root := make(map[string]interface{})
	if strings.TrimSpace(project.Config) != "" {
		var value interface{}
		if err := yaml.Unmarshal([]byte(project.Config), &value); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
		}
		switch v := value.(type) {
		case map[string]interface{}:
			root = v
		case []interface{}:
			root["plays"] = v
		default:
			return nil, fmt.Errorf("%w: expected playbook object or play list", ErrInvalidConfig)
		}
	} else {
		plays, err := r.sdk.store.ListPlays(project.ID)
		if err != nil {
			return nil, err
		}
		tasks, err := r.sdk.store.ListTasks(project.ID)
		if err != nil {
			return nil, err
		}
		if len(plays) == 0 && len(tasks) == 0 {
			return nil, fmt.Errorf("%w: project has no configuration, plays or tasks", ErrInvalidConfig)
		}
		convert := func(t store.Task) (config.Task, error) {
			var task config.Task
			task.Name = t.Name
			task.Type = t.ActionType
			task.Retries = t.Retries
			task.Delay = t.Delay
			task.IgnoreErrors = t.IgnoreErrors
			if t.When != "" {
				task.When = t.When
			}
			if t.ActionArgs != "" {
				if err := json.Unmarshal([]byte(t.ActionArgs), &task.Args); err != nil {
					return task, fmt.Errorf("task %q arguments: %w", t.Name, err)
				}
			}
			if t.Tags != "" {
				if err := json.Unmarshal([]byte(t.Tags), &task.Tags); err != nil {
					for _, tag := range strings.Split(t.Tags, ",") {
						if tag = strings.TrimSpace(tag); tag != "" {
							task.Tags = append(task.Tags, tag)
						}
					}
				}
			}
			if t.Loop != "" {
				if err := yaml.Unmarshal([]byte(t.Loop), &task.Loop); err != nil {
					return task, err
				}
			}
			return task, nil
		}
		var configPlays []config.Play
		if len(plays) == 0 {
			plays = []store.Play{{Name: "Default Play", Hosts: "all"}}
		}
		for _, p := range plays {
			play := config.Play{Name: p.Name, Hosts: p.Hosts}
			if p.Vars != "" {
				if err := json.Unmarshal([]byte(p.Vars), &play.Vars); err != nil {
					return nil, err
				}
			}
			for _, t := range tasks {
				if (p.ID == 0 && t.PlayID == nil) || (t.PlayID != nil && *t.PlayID == p.ID) {
					task, err := convert(t)
					if err != nil {
						return nil, err
					}
					play.Tasks = append(play.Tasks, task)
				}
			}
			configPlays = append(configPlays, play)
		}
		bytes, err := yaml.Marshal(configPlays)
		if err != nil {
			return nil, err
		}
		var values interface{}
		if err = yaml.Unmarshal(bytes, &values); err != nil {
			return nil, err
		}
		root["plays"] = values
	}
	global, ok := root["global"].(map[string]interface{})
	if !ok {
		if _, exists := root["global"]; exists {
			return nil, fmt.Errorf("%w: global must be an object", ErrInvalidConfig)
		}
		global = make(map[string]interface{})
	}
	fallback := map[string]interface{}{"default_user": defaults.DefaultUser, "default_password": defaults.DefaultPassword, "default_key_path": defaults.DefaultKeyPath, "become": defaults.DefaultBecome, "become_method": defaults.DefaultBecomeMethod, "become_user": defaults.DefaultBecomeUser, "log_level": defaults.LogLevel, "log_file": defaults.LogFile}
	if defaults.DefaultPort != 0 {
		fallback["default_port"] = defaults.DefaultPort
	}
	for key, value := range fallback {
		if _, exists := global[key]; !exists {
			global[key] = value
		}
	}
	root["global"] = global
	if _, ok := root["concurrency"]; !ok && defaults.Concurrency > 0 {
		root["concurrency"] = defaults.Concurrency
	}
	return root, nil
}

// loadProjectConfig reports whether the project uses the desktop asset inventory.
func (r *ExecutionRunner) loadProjectConfig(root map[string]interface{}, base, roleWorkspace string) (*config.Config, bool, error) {
	// Re-encoding through YAML would silently turn a value like 22.0 into an integer.
	cfg, err := config.LoadConfigFromMap(root, base, roleWorkspace)
	if err != nil {
		return nil, false, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	cfg.PluginStore = extension.Store(r.sdk.store.DataDir())
	cfg.PluginLockDir = roleWorkspace
	usesAssets := len(cfg.Servers) == 0
	if usesAssets {
		cfg.Servers, err = r.assetServers()
		if err != nil {
			return nil, false, err
		}
	}
	if len(cfg.Plays) == 0 {
		return nil, false, fmt.Errorf("%w: no plays or tasks defined", ErrInvalidConfig)
	}
	return cfg, usesAssets, nil
}

func (r *ExecutionRunner) assetServers() ([]config.Server, error) {
	hosts, err := r.sdk.store.ListHosts()
	if err != nil {
		return nil, err
	}
	groups, err := r.sdk.store.ListGroups()
	if err != nil {
		return nil, err
	}
	servers := make([]config.Server, 0, len(hosts))
	credentials := make(map[int64]store.SSHCredential)
	for _, h := range hosts {
		groupVars := make(map[string]map[string]any)
		var names []string
		groupIDs := h.Groups()
		for _, g := range groups {
			if !slices.Contains(groupIDs, g.ID) {
				continue
			}
			names = append(names, g.Name)
			var values map[string]any
			if g.Vars != "" {
				if err := json.Unmarshal([]byte(g.Vars), &values); err != nil {
					return nil, err
				}
			}
			groupVars[g.Name] = values
		}
		var hostVars map[string]any
		if h.Vars != "" {
			if err := json.Unmarshal([]byte(h.Vars), &hostVars); err != nil {
				return nil, err
			}
		}
		delete(hostVars, "groups")
		server, err := r.sdk.Inventory().resolveAssetSSH(h, credentials)
		if err != nil {
			return nil, err
		}
		server.Groups, server.Vars, server.AssetGroupVars = names, hostVars, groupVars
		servers = append(servers, server)
	}
	return servers, nil
}

// Stop stops a running execution
func (r *ExecutionRunner) Stop(ctx context.Context, executionID int64) error {
	r.mu.RLock()
	cancel, ok := r.running[executionID]
	r.mu.RUnlock()

	if !ok {
		return ErrExecutionNotFound
	}

	cancel()
	return nil
}
