package executor

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/internal/auditplan"
	"github.com/ipadroid/fleetkite/internal/auditruntime"
	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/plugin"
	"github.com/ipadroid/fleetkite/pkg/util"
	"golang.org/x/crypto/ssh"
)

func auditMockHost(t *testing.T, handle func(command string, ch ssh.Channel)) plugin.ServerConnection {
	t.Helper()
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(key)
	if err != nil {
		t.Fatal(err)
	}
	cfg := &ssh.ServerConfig{PasswordCallback: func(ssh.ConnMetadata, []byte) (*ssh.Permissions, error) { return nil, nil }}
	cfg.AddHostKey(signer)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var sockets []net.Conn
	t.Cleanup(func() {
		listener.Close()
		mu.Lock()
		defer mu.Unlock()
		for _, c := range sockets {
			c.Close()
		}
	})
	go func() {
		for {
			raw, err := listener.Accept()
			if err != nil {
				return
			}
			mu.Lock()
			sockets = append(sockets, raw)
			mu.Unlock()
			go func(raw net.Conn) {
				conn, chans, reqs, err := ssh.NewServerConn(raw, cfg)
				if err != nil {
					return
				}
				defer conn.Close()
				go ssh.DiscardRequests(reqs)
				for incoming := range chans {
					ch, chReqs, err := incoming.Accept()
					if err != nil {
						continue
					}
					go func() {
						defer ch.Close()
						for req := range chReqs {
							if req.Type != "exec" {
								req.Reply(false, nil)
								continue
							}
							var payload struct{ Command string }
							if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
								req.Reply(false, nil)
								return
							}
							req.Reply(true, nil)
							handle(payload.Command, ch)
							return
						}
					}()
				}
			}(raw)
		}
	}()
	host, portText, err := net.SplitHostPort(listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	port, err := strconv.Atoi(portText)
	if err != nil {
		t.Fatal(err)
	}
	client, err := util.NewSSHClientWithContext(t.Context(), util.SSHConfig{Host: host, Port: port, User: "test", Password: "test", Timeout: 5 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { client.Close() })
	return plugin.NewSSHAdapter(client)
}

type auditCommandLog struct {
	mu       sync.Mutex
	commands []string
}

func (l *auditCommandLog) record(command string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.commands = append(l.commands, command)
}

func (l *auditCommandLog) snapshot() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.commands...)
}

func auditSendExit(ch ssh.Channel, status int) {
	_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{uint32(status)}))
}

func auditReplyHost(t *testing.T, reply func(string) (string, int)) (plugin.ServerConnection, *auditCommandLog) {
	t.Helper()
	log := &auditCommandLog{}
	conn := auditMockHost(t, func(command string, ch ssh.Channel) {
		log.record(command)
		out, status := reply(command)
		if out != "" {
			if _, err := io.WriteString(ch, out); err != nil {
				return
			}
		}
		if status >= 0 {
			auditSendExit(ch, status)
		}
	})
	return conn, log
}

func auditHealthSection(diskPct int) string {
	used := diskPct * 100
	return fmt.Sprintf("---DF---\n/dev/vda ext4 10000 %d %d %d%% /\n---MEM---\nMem: 4096 1200 1500 10 1396 2800\n---LOAD---\n0.25 0.20 0.18\n", used, 10000-used, diskPct)
}

func auditPartialHealthSection(diskPct int) string {
	return fmt.Sprintf("---DF---\n/dev/vda ext4 10000 %d 100 %d%% /\n---MEM---\nMEM_UNAVAILABLE\n---LOAD---\nLOAD_UNAVAILABLE\n", diskPct*100, diskPct)
}

func auditHealthOutput(section, nproc string) string {
	return section + auditHealthNprocMarker + "\n" + nproc + "\n" + auditHealthEndMarker + "\n"
}

func TestAuditHostExposesOnlyReadOnlyMethods(t *testing.T) {
	typ := reflect.TypeOf(&AuditHost{})
	var names []string
	for i := 0; i < typ.NumMethod(); i++ {
		names = append(names, typ.Method(i).Name)
	}
	sort.Strings(names)
	if want := []string{"Facts", "ServiceStatus", "SystemHealth"}; !reflect.DeepEqual(names, want) {
		t.Fatalf("unexpected methods: %v", names)
	}
	if typ.Implements(reflect.TypeOf((*extension.HostAPI)(nil)).Elem()) {
		t.Fatal("audit host must not implement the full plugin host API")
	}
	elem := typ.Elem()
	if elem.NumField() != 1 {
		t.Fatalf("unexpected fields: %d", elem.NumField())
	}
	field := elem.Field(0)
	if field.Anonymous || field.PkgPath == "" || field.Type != reflect.TypeOf((*extensionHost)(nil)) {
		t.Fatalf("unexpected host field: %+v", field)
	}
	for _, name := range []string{"EnsureText", "ManageFile", "PluginLog", "runRemote", "query"} {
		if _, ok := typ.MethodByName(name); ok {
			t.Fatalf("unexpected method %s", name)
		}
	}
	host := NewAuditHost(nil)
	if host == nil || host.read == nil || host.read.become.Enabled || len(host.read.grants) != 0 || len(host.read.roots) != 0 {
		t.Fatalf("unexpected constructor state: %+v", host)
	}
	if _, err := host.Facts(t.Context()); !errors.Is(err, errAuditHostUnavailable) {
		t.Fatalf("nil connection facts: %v", err)
	}
	if _, err := host.ServiceStatus(t.Context(), "nginx.service"); !errors.Is(err, errAuditHostUnavailable) {
		t.Fatalf("nil connection status: %v", err)
	}
	if _, err := host.SystemHealth(t.Context()); !errors.Is(err, errAuditHostUnavailable) {
		t.Fatalf("nil connection health: %v", err)
	}
	var nilHost *AuditHost
	if _, err := nilHost.Facts(t.Context()); !errors.Is(err, errAuditHostUnavailable) {
		t.Fatalf("nil receiver: %v", err)
	}
}

func TestAuditHostFactsAndServiceStatus(t *testing.T) {
	const factsOut = "ID=\"ubuntu\"\nVERSION_ID=\"24.04\"\nFK_ARCH=x86_64\nFK_MANAGER=systemd\n"
	activeOut := "Id=nginx.service\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\n"
	inactiveOut := "Id=nginx.service\nLoadState=loaded\nActiveState=inactive\nSubState=dead\nUnitFileState=disabled\n"
	notFoundOut := "Id=nginx.service\nLoadState=not-found\n"

	conn, log := auditReplyHost(t, func(command string) (string, int) {
		switch {
		case strings.Contains(command, "FK_ARCH"):
			return factsOut, 0
		case strings.Contains(command, "systemctl show"):
			switch {
			case strings.Contains(command, "audit-missing.service"):
				return strings.ReplaceAll(notFoundOut, "nginx.service", "audit-missing.service"), 1
			case strings.Contains(command, "audit-inactive.service"):
				return strings.ReplaceAll(inactiveOut, "nginx.service", "audit-inactive.service"), 0
			case strings.Contains(command, "audit-incomplete.service"):
				return "Id=audit-incomplete.service\nLoadState=loaded\n", 0
			case strings.Contains(command, "audit-nosystemd.service"):
				return "", 44
			default:
				return activeOut, 0
			}
		default:
			return "", 1
		}
	})
	host := NewAuditHost(conn)
	facts, err := host.Facts(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	wantFacts := extension.HostFacts{OSID: "ubuntu", OSVersionID: "24.04", Architecture: "x86_64", ServiceManager: "systemd"}
	if facts != wantFacts {
		t.Fatalf("facts = %+v, want %+v", facts, wantFacts)
	}
	status, err := host.ServiceStatus(t.Context(), "nginx.service")
	if err != nil {
		t.Fatal(err)
	}
	wantStatus := extension.ServiceStatus{Unit: "nginx.service", Exists: true, LoadState: "loaded", ActiveState: "active", SubState: "running", UnitFileState: "enabled"}
	if status != wantStatus {
		t.Fatalf("status = %+v, want %+v", status, wantStatus)
	}
	status, err = host.ServiceStatus(t.Context(), "audit-inactive.service")
	if err != nil || !status.Exists || status.ActiveState != "inactive" || status.Unit != "audit-inactive.service" {
		t.Fatalf("inactive status = %+v, %v", status, err)
	}
	status, err = host.ServiceStatus(t.Context(), "audit-missing.service")
	if err != nil || status != (extension.ServiceStatus{Unit: "audit-missing.service", LoadState: "not-found"}) {
		t.Fatalf("not-found status = %+v, %v", status, err)
	}
	if _, err := host.ServiceStatus(t.Context(), "audit-nosystemd.service"); !errors.Is(err, extension.ErrUnsupported) {
		t.Fatalf("systemd unavailable: %v", err)
	}
	if _, err := host.ServiceStatus(t.Context(), "audit-incomplete.service"); err == nil || strings.Contains(err.Error(), "LoadState") {
		t.Fatalf("incomplete status accepted or echoed: %v", err)
	}
	commandsBefore := len(log.snapshot())
	for _, unit := range []string{"../evil.service", "nginx.service\nx", "nginx", ""} {
		if _, err := host.ServiceStatus(t.Context(), unit); err == nil {
			t.Fatalf("invalid unit %q accepted", unit)
		}
	}
	if got := len(log.snapshot()); got != commandsBefore {
		t.Fatalf("invalid units reached SSH: %d -> %d", commandsBefore, got)
	}
	for _, command := range log.snapshot() {
		if strings.Contains(command, "sudo") || strings.Contains(command, "su ") {
			t.Fatalf("read-only command requested elevation: %s", command)
		}
		if strings.Contains(command, "systemctl show") && !strings.Contains(command, "LC_ALL=C systemctl show --no-pager") {
			t.Fatalf("unexpected service command: %s", command)
		}
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	canceledHost := NewAuditHost(conn)
	before := len(log.snapshot())
	if _, err := canceledHost.Facts(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled facts: %v", err)
	}
	if _, err := canceledHost.ServiceStatus(canceled, "nginx.service"); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled status: %v", err)
	}
	if _, err := canceledHost.SystemHealth(canceled); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled health: %v", err)
	}
	if got := len(log.snapshot()); got != before {
		t.Fatalf("canceled queries reached SSH: %d -> %d", before, got)
	}
}

func TestAuditHostFactsFailure(t *testing.T) {
	conn, _ := auditReplyHost(t, func(string) (string, int) { return "", 1 })
	if _, err := NewAuditHost(conn).Facts(t.Context()); err == nil {
		t.Fatal("failed facts query returned no error")
	}
}

func TestAuditHostSystemHealthSuccessAndFixedCommand(t *testing.T) {
	section := auditHealthSection(84)
	raw := auditHealthOutput(section, "8")
	conn, log := auditReplyHost(t, func(command string) (string, int) {
		if !strings.HasPrefix(command, "export LC_ALL=C\n") || !strings.Contains(command, auditplan.HealthScript) {
			t.Errorf("unexpected health command: %q", command)
		}
		return raw, 0
	})
	host := NewAuditHost(conn)
	sample, err := host.SystemHealth(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := auditplan.MeasureHealth(section, 8)
	if !reflect.DeepEqual(sample, want) || !sample.Complete() || sample.Processors != 8 || sample.DiskPercent != 84 {
		t.Fatalf("sample = %+v, want %+v", sample, want)
	}
	commands := log.snapshot()
	if len(commands) != 1 {
		t.Fatalf("commands = %q", commands)
	}
	command := commands[0]
	for _, fragment := range []string{
		"export LC_ALL=C\n",
		auditplan.HealthScript,
		auditHealthNprocMarker,
		"nproc 2>/dev/null || getconf _NPROCESSORS_ONLN 2>/dev/null || exit 1",
		auditHealthEndMarker,
	} {
		if !strings.Contains(command, fragment) {
			t.Fatalf("command missing %q: %q", fragment, command)
		}
	}
	for _, forbidden := range []string{"echo 1", "sudo", "su -"} {
		if strings.Contains(command, forbidden) {
			t.Fatalf("command contains %q: %q", forbidden, command)
		}
	}
}

func TestAuditHostSystemHealthStateAndFailures(t *testing.T) {
	valid := auditHealthSection(84)
	high := auditPartialHealthSection(97)
	for _, tc := range []struct {
		name      string
		raw       string
		status    int
		wantErr   error
		checkFunc func(t *testing.T, s auditplan.HealthSample)
	}{
		{
			name: "partial metrics accepted for incomplete report", raw: auditHealthOutput(strings.Replace(valid, "Mem: 4096 1200 1500 10 1396 2800", "MEM_UNAVAILABLE", 1), "8"),
			checkFunc: func(t *testing.T, s auditplan.HealthSample) {
				if !s.DiskOK || s.DiskPercent != 84 || s.MemoryOK || !s.LoadOK || s.Processors != 8 || s.Complete() {
					t.Fatalf("partial sample = %+v", s)
				}
			},
		},
		{
			name: "genuine one core", raw: auditHealthOutput(valid, "1"),
			checkFunc: func(t *testing.T, s auditplan.HealthSample) {
				if !s.Complete() || s.Processors != 1 || !s.LoadOK {
					t.Fatalf("one-core sample = %+v", s)
				}
			},
		},
		{
			name: "missing core count marker", raw: high + auditHealthEndMarker + "\n", wantErr: errAuditHealthCoreCount,
			checkFunc: func(t *testing.T, s auditplan.HealthSample) {
				if !s.DiskOK || s.DiskPercent != 97 || s.Processors != 0 || s.LoadOK {
					t.Fatalf("missing core sample = %+v", s)
				}
			},
		},
		{
			name: "empty core count", raw: auditHealthOutput(high, ""), wantErr: errAuditHealthCoreCount,
			checkFunc: func(t *testing.T, s auditplan.HealthSample) {
				if !s.DiskOK || s.DiskPercent != 97 || s.Processors != 0 {
					t.Fatalf("empty core sample = %+v", s)
				}
			},
		},
		{
			name: "missing end marker", raw: high + auditHealthNprocMarker + "\n8\n", wantErr: errAuditHealthEndMarker,
			checkFunc: func(t *testing.T, s auditplan.HealthSample) {
				if !s.DiskOK || s.DiskPercent != 97 || s.Processors != 0 {
					t.Fatalf("missing end sample = %+v", s)
				}
			},
		},
		{
			name: "trailing output after end marker", raw: auditHealthOutput(high, "8") + "extra\n", wantErr: errAuditHealthEndMarker,
			checkFunc: func(t *testing.T, s auditplan.HealthSample) {
				if !s.DiskOK || s.DiskPercent != 97 {
					t.Fatalf("trailing output sample = %+v", s)
				}
			},
		},
		{
			name: "duplicate end marker", raw: auditHealthOutput(high, "8") + auditHealthEndMarker + "\n", wantErr: errAuditHealthEndMarker,
			checkFunc: func(t *testing.T, s auditplan.HealthSample) {
				if !s.DiskOK || s.DiskPercent != 97 {
					t.Fatalf("duplicate end sample = %+v", s)
				}
			},
		},
		{
			name: "duplicate core marker", raw: high + auditHealthNprocMarker + "\n8\n" + auditHealthNprocMarker + "\n8\n" + auditHealthEndMarker + "\n", wantErr: errAuditHealthCoreCount,
			checkFunc: func(t *testing.T, s auditplan.HealthSample) {
				if !s.DiskOK || s.DiskPercent != 97 {
					t.Fatalf("duplicate nproc sample = %+v", s)
				}
			},
		},
		{
			name: "nonzero exit preserves complete sample", raw: auditHealthOutput(auditHealthSection(97), "8"), status: 1, wantErr: errAuditHealthQueryFailed,
			checkFunc: func(t *testing.T, s auditplan.HealthSample) {
				if !s.Complete() || s.DiskPercent != 97 || s.Processors != 8 || !s.MemoryOK || !s.LoadOK {
					t.Fatalf("nonzero exit sample = %+v", s)
				}
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			conn, _ := auditReplyHost(t, func(string) (string, int) { return tc.raw, tc.status })
			sample, err := NewAuditHost(conn).SystemHealth(t.Context())
			if tc.wantErr == nil && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if tc.wantErr != nil && !errors.Is(err, tc.wantErr) {
				t.Fatalf("error = %v, want %v", err, tc.wantErr)
			}
			if err != nil {
				for _, leaked := range []string{"---DF---", auditHealthNprocMarker, "secret", "MEM_UNAVAILABLE"} {
					if strings.Contains(err.Error(), leaked) {
						t.Fatalf("error echoed raw output %q: %v", leaked, err)
					}
				}
			}
			if tc.checkFunc != nil {
				tc.checkFunc(t, sample)
			}
		})
	}
	for _, nproc := range []string{"0", "00", "-1", "4 8", " 4", "4x", "1\n2", "99999999999999999999"} {
		t.Run("invalid core "+strconv.Quote(nproc), func(t *testing.T) {
			raw := auditHealthOutput(auditPartialHealthSection(97), nproc)
			conn, _ := auditReplyHost(t, func(string) (string, int) { return raw, 0 })
			sample, err := NewAuditHost(conn).SystemHealth(t.Context())
			if !errors.Is(err, errAuditHealthCoreCount) || !sample.DiskOK || sample.DiskPercent != 97 || sample.Processors != 0 {
				t.Fatalf("invalid core %q: sample=%+v err=%v", nproc, sample, err)
			}
		})
	}
}

func TestAuditHostSystemHealthTruncationAndStreams(t *testing.T) {
	const limit = auditHealthOutputLimit
	t.Run("bounded output", func(t *testing.T) {
		prefix := auditPartialHealthSection(97)
		chunk := bytes.Repeat([]byte("x"), 64<<10)
		conn := auditMockHost(t, func(_ string, ch ssh.Channel) {
			if _, err := io.WriteString(ch, prefix); err != nil {
				return
			}
			for written := 0; written < limit+1; written += len(chunk) {
				if _, err := ch.Write(chunk); err != nil {
					return
				}
			}
			auditSendExit(ch, 0)
		})
		sample, err := NewAuditHost(conn).SystemHealth(t.Context())
		if !errors.Is(err, errAuditHealthTooLarge) {
			t.Fatalf("truncation error = %v", err)
		}
		if !sample.DiskOK || sample.DiskPercent != 97 {
			t.Fatalf("truncated sample lost confirmed risk: %+v", sample)
		}
	})
	t.Run("stderr stays separate", func(t *testing.T) {
		section := auditHealthSection(84)
		raw := auditHealthOutput(section, "8")
		conn := auditMockHost(t, func(_ string, ch ssh.Channel) {
			_, _ = io.WriteString(ch, raw)
			_, _ = io.WriteString(ch.Stderr(), "---DF---\n/dev/vdb ext4 10000 9999 1 99% /fake\nSTDERR_SECRET\n")
			auditSendExit(ch, 0)
		})
		sample, err := NewAuditHost(conn).SystemHealth(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(sample, auditplan.MeasureHealth(section, 8)) || sample.DiskPercent != 84 {
			t.Fatalf("stderr changed sample: %+v", sample)
		}
	})
	t.Run("errors never echo streams", func(t *testing.T) {
		raw := auditPartialHealthSection(97) + auditHealthNprocMarker + "\n8\nRAW_STDOUT_SECRET\n"
		conn := auditMockHost(t, func(_ string, ch ssh.Channel) {
			_, _ = io.WriteString(ch, raw)
			_, _ = io.WriteString(ch.Stderr(), "STDERR_SECRET\n")
			auditSendExit(ch, 0)
		})
		sample, err := NewAuditHost(conn).SystemHealth(t.Context())
		if !errors.Is(err, errAuditHealthEndMarker) || !sample.DiskOK || sample.DiskPercent != 97 {
			t.Fatalf("sample=%+v err=%v", sample, err)
		}
		message := err.Error()
		for _, secret := range []string{"RAW_STDOUT_SECRET", "STDERR_SECRET", "---DF---", auditHealthNprocMarker} {
			if strings.Contains(message, secret) {
				t.Fatalf("error echoed %q: %s", secret, message)
			}
		}
	})
}

func TestAuditHostSystemHealthCancellationClosesSession(t *testing.T) {
	t.Run("pre-canceled", func(t *testing.T) {
		var calls atomic.Int32
		conn := auditMockHost(t, func(string, ssh.Channel) { calls.Add(1) })
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		_, err := NewAuditHost(conn).SystemHealth(ctx)
		if !errors.Is(err, context.Canceled) || calls.Load() != 0 {
			t.Fatalf("err=%v calls=%d", err, calls.Load())
		}
	})
	for _, tc := range []struct {
		name             string
		run              func(ctx context.Context, host *AuditHost) (auditplan.HealthSample, error)
		want             error
		cancelAfterStart bool
	}{
		{name: "canceled", run: func(ctx context.Context, host *AuditHost) (auditplan.HealthSample, error) {
			return host.SystemHealth(ctx)
		}, want: context.Canceled, cancelAfterStart: true},
		{name: "deadline", run: func(ctx context.Context, host *AuditHost) (auditplan.HealthSample, error) {
			return host.SystemHealth(ctx)
		}, want: context.DeadlineExceeded},
	} {
		t.Run(tc.name, func(t *testing.T) {
			started := make(chan struct{})
			release := make(chan struct{})
			conn := auditMockHost(t, func(_ string, ch ssh.Channel) {
				_, _ = io.WriteString(ch, auditPartialHealthSection(97))
				close(started)
				<-release
			})
			ctx := t.Context()
			cancel := func() {}
			if tc.cancelAfterStart {
				ctx, cancel = context.WithCancel(ctx)
			} else {
				ctx, cancel = context.WithTimeout(ctx, 100*time.Millisecond)
			}
			defer cancel()
			type result struct {
				sample auditplan.HealthSample
				err    error
			}
			done := make(chan result, 1)
			go func() {
				sample, err := tc.run(ctx, NewAuditHost(conn))
				done <- result{sample, err}
			}()
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				close(release)
				t.Fatal("health query did not start")
			}
			if tc.cancelAfterStart {
				cancel()
			}
			select {
			case got := <-done:
				if !errors.Is(got.err, tc.want) {
					t.Fatalf("err = %v, want %v", got.err, tc.want)
				}
			case <-time.After(3 * time.Second):
				t.Fatal("canceled health query did not close its session")
			}
			close(release)
		})
	}
}

func TestAuditHostServiceStatusExample(t *testing.T) {
	healthRaw := auditHealthOutput(auditHealthSection(84), "4")
	statusRaw := "Id=nginx.service\nLoadState=loaded\nActiveState=active\nSubState=running\nUnitFileState=enabled\n"
	conn, _ := auditReplyHost(t, func(command string) (string, int) {
		switch {
		case strings.Contains(command, auditHealthEndMarker):
			return healthRaw, 0
		case strings.Contains(command, "systemctl show") && strings.Contains(command, "nginx.service"):
			return statusRaw, 0
		default:
			return "", 1
		}
	})
	store := extension.Store(t.TempDir())
	bundle, err := store.Install(extension.Directory(filepath.Join("..", "examples", "plugins", "service-status")))
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Approve(bundle, nil); err != nil {
		t.Fatal(err)
	}
	lock := extension.ProjectLock{Version: 1, Plugins: map[string]extension.Pin{
		bundle.Manifest.ID: {Version: bundle.Manifest.Version, Digest: bundle.Digest},
	}}
	source := strings.Join([]string{
		"plays:",
		"  - hosts: all",
		"    gather_facts: false",
		"    tasks:",
		"      - name: Resource use",
		"        type: audit_check",
		"        args: {check: system_health}",
		"        audit: {id: health}",
		"      - name: Nginx",
		"        type: fleetkite/service-status",
		"        args: {unit: nginx.service}",
		"        audit: {id: web, severity: medium, pass_when: \"result.exists && result.activeState == 'active'\"}",
	}, "\n")
	plan, err := auditruntime.Prepare(source, store, lock)
	if err != nil {
		t.Fatal(err)
	}
	results, err := plan.Run(t.Context(), auditruntime.Target{ID: 1, Name: "host", IP: "192.0.2.1", Port: 22, User: "ops"}, func(context.Context) (auditruntime.Host, error) {
		return NewAuditHost(conn), nil
	})
	if err != nil || len(results) != 2 {
		t.Fatalf("results=%+v err=%v", results, err)
	}
	if results[0].ID != "health" || results[0].Status != "checked" || results[0].Verdict.Severity != "medium" {
		t.Fatalf("health result = %+v", results[0])
	}
	if results[1].ID != "web" || results[1].Status != "checked" || results[1].Verdict.Severity != "pass" {
		t.Fatalf("service result = %+v", results[1])
	}
}
