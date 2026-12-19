package executor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/logger"
)

const (
	schedulingSteps = 12
	schedulingSlots = 4
	slowStepDelay   = 8 * time.Millisecond
)

func schedulingInventory(size int) []config.Server {
	servers := make([]config.Server, size)
	for i := range servers {
		servers[i] = config.Server{
			IP: fmt.Sprintf("bench-host-%02d", i), AssetID: int64(i + 1), Connection: "local",
			Vars: map[string]any{
				"region":   "test-region",
				"replicas": 2,
				"service": map[string]any{
					"name":  "fixture",
					"ports": []any{8080, 8443},
				},
			},
		}
	}
	return servers
}

// BenchmarkPlayScheduling includes runner initialization, one Play, and its
// final report. The same local debug action runs for each host in every case.
func BenchmarkPlayScheduling(b *testing.B) {
	dir := b.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "steps.yml"), []byte("- name: work\n  type: debug\n  args: {msg: fixture}\n"), 0600); err != nil {
		b.Fatal(err)
	}
	debug := config.Task{Name: "work", Type: "debug", Args: map[string]any{"msg": "fixture"}}
	include := config.Task{Name: "include work", Type: "include_tasks", Args: map[string]any{"file": "steps.yml"}}
	once := config.Task{Name: "publish", Type: "debug", RunOnce: true, Register: "marker", Args: map[string]any{"msg": "fixture"}}
	noFacts := false
	for _, size := range []int{16, 64, 256} {
		servers := schedulingInventory(size)
		b.Run(fmt.Sprintf("hosts=%d", size), func(b *testing.B) {
			for _, mode := range []struct {
				name  string
				tasks []config.Task
				extra int
			}{
				{"plain", slices.Repeat([]config.Task{debug}, schedulingSteps), 0},
				{"single_include", slices.Insert(slices.Repeat([]config.Task{debug}, schedulingSteps-1), schedulingSteps/2, include), 0},
				{"include", slices.Repeat([]config.Task{include}, schedulingSteps), 0},
				{"run_once", slices.Insert(slices.Repeat([]config.Task{debug}, schedulingSteps), schedulingSteps/2, once), 1},
			} {
				cfg := &config.Config{BaseDir: dir, Servers: servers, Plays: []config.Play{{
					Name: "scheduling benchmark", Hosts: "all", GatherFacts: &noFacts, Tasks: mode.tasks,
				}}}
				for _, delay := range []struct {
					name string
					step time.Duration
				}{{"balanced", 0}, {"skewed", slowStepDelay}} {
					b.Run(mode.name+"/"+delay.name, func(b *testing.B) {
						benchmarkPlayScheduling(b, cfg, size*schedulingSteps+mode.extra, delay.step)
					})
				}
			}
		})
	}
}

func benchmarkPlayScheduling(b *testing.B, cfg *config.Config, expectedOK int, slowStep time.Duration) {
	b.ReportAllocs()
	finished := make([]time.Duration, len(cfg.Servers))
	var fastTail, fastPrefix time.Duration
	prefix := make([]time.Duration, len(cfg.Servers))
	steps := make([]int, len(cfg.Servers))
	for b.Loop() {
		clear(steps)
		start := time.Now()
		tr := NewTaskRunner(cfg, time.Minute, logger.NewDiscardLogger(), schedulingSlots, nil)
		tr.SetProgressEventCallback(func(event ProgressEvent) {
			if event.Type == eventTaskStart && event.AssetID == 1 && event.Task == "work" && slowStep != 0 {
				time.Sleep(slowStep)
			}
			if event.Type == eventTaskStart && event.Task == "work" {
				index := event.AssetID - 1
				steps[index]++
				if steps[index] == schedulingSteps/2 {
					prefix[index] = time.Since(start)
				}
			}
			if event.Type == eventHostEnd {
				// Each host writes its own position. RunWithContext joins the batch.
				finished[event.AssetID-1] = time.Since(start)
			}
		})
		if err := tr.RunWithContext(b.Context()); err != nil {
			b.Fatal(err)
		}
		if report := tr.Summary(); report.SuccessServers != len(cfg.Servers) || report.Tasks.OK != expectedOK {
			b.Fatalf("unexpected work completed: %+v", report.Tasks)
		}
		fastTail += slices.Max(finished[1:])
		fastPrefix += slices.Max(prefix[1:])
	}
	if slowStep != 0 {
		b.ReportMetric(float64(fastPrefix)/float64(b.N)/float64(time.Millisecond), "ms/last-fast-prefix")
		b.ReportMetric(float64(fastTail)/float64(b.N)/float64(time.Millisecond), "ms/last-fast-host")
	}
}

// BenchmarkHostvarsPreparation separates building one Play snapshot from
// seeding every host's variable store from that snapshot.
func BenchmarkHostvarsPreparation(b *testing.B) {
	for _, size := range []int{16, 64, 256} {
		cfg := &config.Config{Servers: schedulingInventory(size)}
		tr := &TaskRunner{config: cfg, logger: logger.NewDiscardLogger(), runState: runState{facts: &hostFacts{}}}
		for i, server := range cfg.Servers {
			cfg.Servers[i] = cfg.GetEffectiveServer(server)
		}
		play := config.Play{Name: "hostvars benchmark"}
		b.Run(fmt.Sprintf("hosts=%d", size), func(b *testing.B) {
			b.Run("snapshot", func(b *testing.B) {
				b.ReportAllocs()
				for b.Loop() {
					tr.snapshotFacts()
				}
			})
			for _, mode := range []string{"seed-all-hosts", "read-single-field", "read-single-template", "read-multi-template", "read-all-hosts"} {
				b.Run(mode, func(b *testing.B) {
					ctx := context.WithValue(b.Context(), playFactsKey{}, tr.snapshotFacts())
					b.ReportAllocs()
					for b.Loop() {
						for _, server := range cfg.Servers {
							run, err := tr.startHostPlay(ctx, server, play, false)
							if err != nil {
								b.Fatal(err)
							}
							switch mode {
							case "read-single-field":
								if got := run.vars.Get("hostvars.bench-host-00.service.name"); got != "fixture" {
									b.Fatalf("unexpected single field value: %v", got)
								}
							case "read-single-template":
								vars := run.vars.VariablesFor("{{ hostvars.bench-host-00.service.name }}")
								if got := vars["hostvars"].(map[string]any)["bench-host-00"].(map[string]any)["service"].(map[string]any)["name"]; got != "fixture" {
									b.Fatalf("unexpected single template value: %v", got)
								}
							case "read-multi-template":
								vars := run.vars.VariablesFor("{{ hostvars.bench-host-00.service.name }}-{{ hostvars.bench-host-01.service.name }}-{{ hostvars.bench-host-00.region }}")
								hv := vars["hostvars"].(map[string]any)
								if len(hv) != 2 || hv["bench-host-00"].(map[string]any)["service"].(map[string]any)["name"] != "fixture" || hv["bench-host-01"].(map[string]any)["service"].(map[string]any)["name"] != "fixture" {
									b.Fatalf("unexpected multi template value: %#v", hv)
								}
							case "read-all-hosts":
								if len(run.vars.Get("hostvars").(map[string]any)) != 2*size {
									b.Fatal("missing inventory or aliases")
								}
							}
						}
					}
				})
			}
		})
	}
}

// BenchmarkActionInputHostvars256 衡量 256 主机规模下 prepareBuiltinArgs 的按需 hostvars 加载开销。
func BenchmarkActionInputHostvars256(b *testing.B) {
	const size = 256
	cfg := &config.Config{Servers: schedulingInventory(size)}
	for i, server := range cfg.Servers {
		cfg.Servers[i] = cfg.GetEffectiveServer(server)
	}
	tr := &TaskRunner{
		config:   cfg,
		logger:   logger.NewDiscardLogger(),
		policy:   nil,
		runState: runState{facts: &hostFacts{}},
	}
	play := config.Play{Name: "action-input benchmark"}
	ctx := context.WithValue(b.Context(), playFactsKey{}, tr.snapshotFacts())

	runs := make([]*hostPlayRun, size)
	for i, server := range cfg.Servers {
		run, err := tr.startHostPlay(ctx, server, play, false)
		if err != nil {
			b.Fatal(err)
		}
		runs[i] = run
	}

	cases := []struct {
		name string
		task config.Task
	}{
		{
			name: "plain",
			task: config.Task{Name: "plain", Type: "debug", Args: map[string]any{"msg": "fixture"}},
		},
		{
			name: "literal-single",
			task: config.Task{Name: "single", Type: "debug", Args: map[string]any{"msg": "{{ hostvars.bench-host-00.service.name }}"}},
		},
		{
			name: "literal-multi-dedup",
			task: config.Task{Name: "multi", Type: "debug", Args: map[string]any{
				"msg": "{{ hostvars.bench-host-00.service.name }}-{{ hostvars.bench-host-01.service.name }}-{{ hostvars.bench-host-00.region }}",
			}},
		},
		{
			name: "dynamic-fallback",
			task: config.Task{Name: "dynamic", Type: "debug", Args: map[string]any{"msg": "{{ hostvars['bench-host-00'].service.name }}"}},
		},
	}

	for _, tc := range cases {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				for _, run := range runs {
					_, rendered := tr.prepareBuiltinArgs(ctx, tc.task, run.vars)
					if rendered["msg"] == nil {
						b.Fatal("unexpected nil msg")
					}
				}
			}
		})
	}
}
