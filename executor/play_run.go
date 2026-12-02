package executor

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
)

type serverExecutionResult struct {
	target      ServerSummaryJSON
	plays       []PlaySummaryJSON
	errors      []ErrorSummaryJSON
	failed      bool
	unreachable bool
	stopped     bool
}

type serverError struct {
	host string
	err  error
}

type hostConnectionError struct {
	host string
	err  error
}

func (e *hostConnectionError) Error() string {
	return fmt.Sprintf("connection failed to %s: %v", e.host, e.err)
}
func (e *hostConnectionError) Unwrap() error { return e.err }

var errNoExecutionTargets = errors.New("no play matched an execution target")

// Run executes all plays on matching servers
func (tr *TaskRunner) Run() error {
	return tr.RunWithContext(context.Background())
}

// RunWithContext executes all plays with support for context cancellation and event progress reporting.
// Calls on the same runner must be sequential.
func (tr *TaskRunner) RunWithContext(ctx context.Context) (runErr error) {
	tr.connPool = tr.newConnectionPool()
	tr.semaphore = make(chan struct{}, tr.maxConcurrency)
	tr.summary = ExecutionSummaryJSON{}
	defer func() {
		tr.connPool.CloseAll()
		tr.connPool = nil
		tr.semaphore = nil
		tr.extensions = nil
		tr.counts = nil
		tr.facts = nil
	}()

	startTime := time.Now()
	tr.logger.Infof("Preparing %d plays with %d inventory candidates, concurrency limit: %d",
		len(tr.config.Plays), len(tr.config.Servers), cap(tr.semaphore))

	// Track execution results across all plays
	executionResults := make(map[string]*serverExecutionResult)
	tr.counts = &taskOutcomeAccumulator{}
	tr.facts = &hostFacts{values: make(map[string]map[string]any)}
	defer func() {
		status := statusSuccess
		switch {
		case ctx.Err() != nil:
			status = statusStopped
		case runErr != nil && !errors.Is(runErr, errNoExecutionTargets):
			status = plugin.StatusFailed
		case len(executionResults) == 0:
			status = statusNoTargets
		}
		tr.summary = tr.makeSummary(executionResults, startTime, time.Now(), status)
		runErr = errors.Join(runErr, tr.report(tr.summary))
	}()

	var err error
	tr.extensions, err = tr.config.NewPluginResolver(true)
	if err == nil {
		_, err = tr.config.ResolveReferencedPlugins(tr.extensions)
	}
	if err != nil {
		tr.logger.Errorf("Execution stopped before selecting or connecting to hosts: %v", err)
		return fmt.Errorf("check project plugins before execution: %w", err)
	}
	for pIdx, play := range tr.config.Plays {
		play.Tasks = identifyTasks(play.Tasks, fmt.Sprintf("play/%d/tasks", pIdx))
		play.Handlers = identifyTasks(play.Handlers, fmt.Sprintf("play/%d/handlers", pIdx))
		if err := ctx.Err(); err != nil {
			return err
		}

		tr.logger.Infof("PLAY [%d/%d]: %s (Hosts: %s)", pIdx+1, len(tr.config.Plays), play.Name, play.Hosts)
		tr.notifyProgress(eventPlayStart, "", play.Name, "", statusRunning, "", "", "")

		// Filter servers for this play
		matchedServers := tr.activePlayServers(play.Hosts, executionResults)
		if len(matchedServers) == 0 {
			tr.logger.Warnf("  No servers matched pattern '%s' for this play. Skipping.", play.Hosts)
			tr.notifyProgress(eventPlayEnd, "", play.Name, "", plugin.StatusSkipped, "No servers matched", "", "")
			continue
		}

		playCtx := context.WithValue(ctx, playFactsKey{}, tr.snapshotFacts())
		batches := config.CalculateBatches(matchedServers, play.Serial)
		var playErrors []*serverError

		for bIdx, batch := range batches {
			if err := ctx.Err(); err != nil {
				return err
			}

			if len(batches) > 1 {
				tr.logger.Infof("PLAY [%d/%d] BATCH [%d/%d]: %s (%d hosts)", pIdx+1, len(tr.config.Plays), bIdx+1, len(batches), play.Name, len(batch))
			}

			batchOutcomes := tr.runBatch(playCtx, pIdx, batch, play)
			hasBatchError := false
			for i, server := range batch {
				outcome := batchOutcomes[i]
				res := tr.recordPlayResult(pIdx, play.Name, server, executionResults, outcome)
				err := outcome.err
				if err != nil {
					hasBatchError = true
					playErrors = append(playErrors, &serverError{host: res.target.Label(), err: err})
				}
			}
			if hasBatchError && ctx.Err() == nil && bIdx < len(batches)-1 {
				tr.logger.Warnf("Batch %d/%d failed; aborting remaining batches in play '%s'", bIdx+1, len(batches), play.Name)
				for _, remaining := range batches[bIdx+1:] {
					for _, server := range remaining {
						tr.recordHaltedHost(pIdx, play.Name, server, executionResults)
					}
				}
				break
			}
		}

		if len(playErrors) > 0 {
			tr.logger.Errorf("Play '%s' completed with %d errors", play.Name, len(playErrors))
			for _, se := range playErrors {
				tr.logger.Debugf("  Server %s: %v", se.host, se.err)
			}
			tr.notifyProgress(eventPlayEnd, "", play.Name, "", plugin.StatusFailed, "", "", fmt.Sprintf("%d errors", len(playErrors)))
		} else {
			tr.notifyProgress(eventPlayEnd, "", play.Name, "", statusSuccess, "", "", "")
		}
	}

	if err := ctx.Err(); err != nil {
		return err
	}
	if len(executionResults) == 0 {
		return errNoExecutionTargets
	}
	failed := 0
	for _, result := range executionResults {
		if result.failed {
			failed++
		}
	}
	if failed > 0 {
		return fmt.Errorf("execution failed on %d host(s)", failed)
	}

	return nil
}

type hostPlayRun struct {
	ctx          context.Context
	server       config.Server
	client       *util.SSHClient
	vars         *plugin.VariableStore
	handlers     *runtimeHandlers
	notified     map[string]bool
	compensation compensationStack
}

func (tr *TaskRunner) startHostPlay(ctx context.Context, server config.Server, play config.Play, keepConnection bool) (*hostPlayRun, error) {
	tr.logger.Debugf("  Running tasks on %s", server.IP)
	tr.notifyHostProgress(server, ProgressEvent{Type: eventHostStart, Play: play.Name, Status: statusRunning})

	mode := config.ConnectionMode(play.Connection, server.Connection)
	ctx = context.WithValue(ctx, playProgressKey{}, play.Name)
	ctx = context.WithValue(ctx, connectionModeKey{}, mode)
	ctx = context.WithValue(ctx, managedTransportKey{}, true)
	run := &hostPlayRun{server: server}
	run.ctx = context.WithValue(ctx, compensationKey{}, &run.compensation)
	if mode != "local" && tr.playNeedsSSH(play) {
		client, err := tr.connPool.Acquire(ctx, server, tr.config.Global)
		if err != nil {
			var unknown *util.UnknownHostKeyError
			if errors.As(err, &unknown) {
				err = fmt.Errorf("unverified SSH host key (%s %s); verify it before connecting: %w", unknown.KeyType, unknown.Fingerprint, err)
			}
			tr.logger.Errorf("  Connection failed on %s: %v", server.IP, err)
			return run, &hostConnectionError{host: server.IP, err: err}
		}
		if keepConnection {
			run.client = client
		} else {
			tr.connPool.Release(client)
		}
	}

	// Initialize VariableStore for this server
	vs := plugin.NewVariableStore()
	for k, v := range tr.config.GlobalVars {
		vs.Set(k, v)
	}

	vs.MergeVars(tr.config.TargetVars(server))
	snapshot, _ := ctx.Value(playFactsKey{}).(playFacts)
	vs.MergeVars(snapshot.own[serverKey(tr.config.GetEffectiveServer(server))])

	// Merge play-level vars (these override global vars)
	if play.Vars != nil {
		vs.MergeVars(play.Vars)
	}

	vs.MergeVars(tr.config.ExtraVars)
	tr.logger.AddSecrets(plugin.SensitiveValues(vs.GetAll())...)

	// Add server credentials as sensitive data
	vs.Set("ip", server.IP)
	vs.Set("user", server.User)
	vs.Set("inventory_hostname", server.IP) // Ansible-compatible variable
	if server.Password != "" {
		vs.SetSensitive("password", server.Password)
	}
	if server.RootPassword != "" {
		vs.SetSensitive("root_password", server.RootPassword)
	}
	if server.KeyPath != "" {
		vs.Set("key_path", server.KeyPath)
	}
	vs.Set("port", server.Port)
	if snapshot.hosts != nil {
		vs.Set("hostvars", tr.copyHostVars(snapshot.hosts))
	}

	// Track notified handlers and runtime dynamic handler registrations
	notifiedHandlers := make(map[string]bool)
	handlers := &runtimeHandlers{
		list: append([]config.Task(nil), play.Handlers...),
	}
	run.ctx = context.WithValue(run.ctx, runtimeHandlersKey{}, handlers)

	run.vars, run.handlers, run.notified = vs, handlers, notifiedHandlers
	return run, nil
}

func (tr *TaskRunner) gatherPlayFacts(run *hostPlayRun, pIdx int, play config.Play) error {
	// 默认自动采集目标主机事实（除非 gather_facts: false 或显式 --skip-tags always）
	if play.ShouldGatherFacts() {
		gatherTask := config.Task{
			ExecutionID: fmt.Sprintf("play/%d/gather_facts", pIdx),
			Name:        "Gathering Facts",
			Type:        "setup",
			Tags:        []string{"always"},
		}
		if !tr.taskTags.Skipped(gatherTask) {
			tr.logger.Infof("  Gathering facts on %s", run.server.IP)
			if err := tr.executeTaskWithProgress(run.ctx, run.client, run.server, gatherTask, run.vars, run.notified); err != nil {
				return err
			}
		}
	}

	return run.ctx.Err()
}

func (tr *TaskRunner) runPlayTask(ctx context.Context, run *hostPlayRun, task config.Task) error {
	tr.logger.Infof("  Executing task '%s' on %s", task.Name, run.server.IP)
	return tr.executeTaskWithProgress(ctx, run.client, run.server, task, run.vars, run.notified)
}

func (tr *TaskRunner) runPlayHandlers(ctx context.Context, run *hostPlayRun) error {
	for i := 0; i < len(run.handlers.list); i++ {
		handler := run.handlers.list[i]
		if run.notified[handler.Name] && !tr.taskTags.Skipped(handler) {
			tr.logger.Infof("  Executing handler '%s' on %s", handler.Name, run.server.IP)
			if err := tr.executeTaskWithProgress(ctx, run.client, run.server, handler, run.vars, run.notified); err != nil {
				tr.logger.Errorf("  Handler '%s' failed on %s: %v", handler.Name, run.server.IP, err)
				return fmt.Errorf("handler '%s' failed: %w", handler.Name, err)
			}
		}
	}

	return ctx.Err()
}

type hostPlayOutcome struct {
	err     error
	stopped bool
}

func (tr *TaskRunner) finishHostPlay(run *hostPlayRun, play string, runErr error) hostPlayOutcome {
	if run.client != nil {
		defer tr.connPool.Release(run.client)
	}
	event := ProgressEvent{Type: eventHostEnd, Play: play, Status: plugin.StatusOk}
	if runErr != nil {
		event.Status = plugin.StatusFailed
		if run.ctx.Err() == nil && !tr.checkMode {
			runErr = errors.Join(runErr, tr.compensate(run.ctx, run.client, run.server, run.compensation))
		}
		if run.ctx.Err() != nil {
			event.Status = statusStopped
		}
		event.Err = runErr.Error()
	}
	tr.notifyHostProgress(run.server, event)
	return hostPlayOutcome{err: runErr, stopped: event.Status == statusStopped}
}

func (tr *TaskRunner) runPlayOnServerWithContext(ctx context.Context, pIdx int, server config.Server, play config.Play) hostPlayOutcome {
	run, err := tr.startHostPlay(ctx, server, play, true)
	if err == nil {
		err = tr.runHostPlayTasks(run, pIdx, play)
	}
	return tr.finishHostPlay(run, play.Name, err)
}

func (tr *TaskRunner) runHostPlayTasks(run *hostPlayRun, pIdx int, play config.Play) error {
	if err := tr.gatherPlayFacts(run, pIdx, play); err != nil {
		return err
	}
	for _, task := range play.Tasks {
		if err := run.ctx.Err(); err != nil {
			return err
		}
		if tr.taskTags.Visit(task) {
			if err := tr.runPlayTask(run.ctx, run, task); err != nil {
				return err
			}
		}
	}
	return tr.runPlayHandlers(run.ctx, run)
}

func (tr *TaskRunner) playNeedsSSH(play config.Play) bool {
	if play.ShouldGatherFacts() {
		gatherTask := config.Task{Name: "Gathering Facts", Type: "setup", Tags: []string{"always"}}
		if !tr.taskTags.Skipped(gatherTask) {
			return true
		}
	}
	for _, task := range play.Tasks {
		if task.Connection != "local" && tr.taskTags.Visit(task) {
			return true
		}
	}
	return false
}

// Keep the full inventory for delegation and hostvars while progressing only
// targets which are still part of this rollout.
func (tr *TaskRunner) activePlayServers(pattern string, results map[string]*serverExecutionResult) []config.Server {
	var active []config.Server
	seen := make(map[string]bool)
	for _, server := range MatchExecutionTargets(tr.config, pattern) {
		server = tr.config.GetEffectiveServer(server)
		key := serverKey(server)
		if seen[key] {
			continue
		}
		seen[key] = true
		if res := results[key]; res == nil || (!res.failed && !res.stopped) {
			active = append(active, server)
		}
	}
	return active
}

func getServerResult(server config.Server, results map[string]*serverExecutionResult) *serverExecutionResult {
	key := serverKey(server)
	result := results[key]
	if result == nil {
		result = &serverExecutionResult{target: ServerSummaryJSON{
			IP: server.IP, User: server.User, Port: server.Port, AssetID: server.AssetID, Name: server.AssetName,
		}}
		results[key] = result
	}
	return result
}

func (tr *TaskRunner) recordPlayResult(index int, play string, server config.Server, results map[string]*serverExecutionResult, result hostPlayOutcome) *serverExecutionResult {
	res := getServerResult(server, results)
	outcome := PlaySummaryJSON{Index: index + 1, Name: play, Status: statusSuccess}
	if err := result.err; err != nil {
		if result.stopped {
			res.stopped = true
			outcome.Status = statusStopped
		} else {
			res.failed = true
			outcome.Status = plugin.StatusFailed
			var connect *hostConnectionError
			res.unreachable = errors.As(err, &connect)
		}
		res.errors = append(res.errors, ErrorSummaryJSON{PlayIndex: index + 1, Play: play, Error: tr.logger.Redact(err.Error())})
	}
	res.plays = append(res.plays, outcome)
	return res
}

func (tr *TaskRunner) recordHaltedHost(index int, play string, server config.Server, results map[string]*serverExecutionResult) {
	res := getServerResult(server, results)
	res.stopped = true
	res.plays = append(res.plays, PlaySummaryJSON{Index: index + 1, Name: play, Status: statusStopped})
	tr.notifyHostProgress(server, ProgressEvent{
		Type: eventHostEnd, Play: play, Status: statusStopped, Line: "Not run after an earlier batch failed",
	})
}
