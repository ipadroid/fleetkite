package sdk

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/pkg/util"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

type mockInspectionServer struct {
	ip           string
	port         int
	publicKey    ssh.PublicKey
	authAttempts *atomic.Int32
	mu           sync.Mutex
	commands     []string
}

func (m *mockInspectionServer) recordedCommands() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]string, len(m.commands))
	copy(out, m.commands)
	return out
}

func startMockInspectionSSH(t *testing.T, handler func(cmd string) (stdout string, exitCode uint32)) *mockInspectionServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	attempts := &atomic.Int32{}
	serverCfg := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			attempts.Add(1)
			if conn.User() != "ops" || string(password) != "inspect-secret-password" {
				return nil, ssh.ErrNoAuth
			}
			return nil, nil
		},
	}
	serverCfg.AddHostKey(signer)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)
	mock := &mockInspectionServer{
		ip:           host,
		port:         port,
		publicKey:    signer.PublicKey(),
		authAttempts: attempts,
	}

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
				sc, chans, reqs, err := ssh.NewServerConn(conn, serverCfg)
				if err != nil {
					return
				}
				defer sc.Close()
				go ssh.DiscardRequests(reqs)
				for newChan := range chans {
					if newChan.ChannelType() != "session" {
						_ = newChan.Reject(ssh.UnknownChannelType, "expected session")
						continue
					}
					ch, requests, err := newChan.Accept()
					if err != nil {
						return
					}
					go func() {
						defer ch.Close()
						for req := range requests {
							if req.Type != "exec" {
								_ = req.Reply(false, nil)
								continue
							}
							var payload struct{ Command string }
							if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
								_ = req.Reply(false, nil)
								continue
							}
							mock.mu.Lock()
							mock.commands = append(mock.commands, payload.Command)
							mock.mu.Unlock()
							_ = req.Reply(true, nil)
							stdout, code := handler(payload.Command)
							_, _ = io.WriteString(ch, stdout)
							_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: code}))
							return
						}
					}()
				}
			}()
		}
	}()

	return mock
}

func waitInspectionDone(t *testing.T, ch <-chan Progress) Progress {
	t.Helper()
	select {
	case p := <-ch:
		return p
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for read-only inspection completion")
		return Progress{}
	}
}

func TestReadOnlyInspection_NormalAndSecurityInvariants(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	client, cleanup := setupTestSDK(t)
	defer cleanup()

	srv1 := startMockInspectionSSH(t, func(cmd string) (string, uint32) {
		switch cmd {
		case inspectionHostnameCommand:
			return "linux-node-1\n", 0
		case inspectionSystemCommand:
			return "Linux 6.8.0 x86_64\n 12:00:00 up 3 days, load average: 0.10, 0.05, 0.01\nPRETTY_NAME=\"Ubuntu 24.04 LTS\"\n", 0
		case inspectionDiskCommand:
			return "Filesystem Size Used Avail Use% Mounted on\n/dev/vda1 40G 5G 35G 13% /\n", 0
		default:
			return "unexpected command: " + cmd, 1
		}
	})
	srv2 := startMockInspectionSSH(t, func(cmd string) (string, uint32) {
		switch cmd {
		case inspectionHostnameCommand:
			return "linux-node-2\n", 0
		case inspectionSystemCommand:
			return "Linux 6.12.0 x86_64\n 12:00:00 up 1 day, load average: 0.20, 0.10, 0.05\nPRETTY_NAME=\"Rocky Linux 10\"\n", 0
		case inspectionDiskCommand:
			return "Filesystem Size Used Avail Use% Mounted on\n/dev/sda1 80G 12G 68G 15% /\n", 0
		default:
			return "unexpected command: " + cmd, 1
		}
	})

	knownHosts := filepath.Join(home, ".ssh", "known_hosts")
	if err := util.AddKnownHost(srv1.ip, srv1.port, srv1.publicKey, knownHosts); err != nil {
		t.Fatal(err)
	}
	if err := util.AddKnownHost(srv2.ip, srv2.port, srv2.publicKey, knownHosts); err != nil {
		t.Fatal(err)
	}

	credID, err := client.Inventory().CreateSSHCredential(SSHCredentialInput{
		Name: "ops-cred", User: "ops", Method: "password", Password: "inspect-secret-password",
	})
	if err != nil {
		t.Fatal(err)
	}

	h1, err := client.CreateHost(&Host{Name: "Node1", IP: srv1.ip, Port: srv1.port, AuthMode: "host", User: "ops", Password: "inspect-secret-password"})
	if err != nil {
		t.Fatal(err)
	}
	h2, err := client.CreateHost(&Host{Name: "Node2", IP: srv2.ip, Port: srv2.port, AuthMode: "credential", CredentialID: credID})
	if err != nil {
		t.Fatal(err)
	}

	// Ensure default_become in global config does NOT cause privilege escalation in read-only inspection.
	cfg, err := client.GetGlobalConfig()
	if err != nil {
		t.Fatal(err)
	}
	cfg.DefaultBecome = true
	if err := client.UpdateGlobalConfig(cfg); err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	done := make(chan Progress, 1)
	execID, err := client.Runner().StartReadOnlyInspection(ctx, []int64{h1, h2}, func(p Progress) {
		if p.Type == "execution_"+p.Status {
			done <- p
		}
	})
	if err != nil {
		t.Fatalf("StartReadOnlyInspection failed: %v", err)
	}
	final := waitInspectionDone(t, done)
	if final.Status != "success" {
		t.Fatalf("expected inspection success, got %+v", final)
	}

	report, err := client.Executions().Report(ctx, execID)
	if err != nil {
		t.Fatal(err)
	}
	if report.TotalServers != 2 || report.SuccessServers != 2 || report.FailedServers != 0 {
		t.Fatalf("unexpected report counts: %+v", report)
	}
	if report.Tasks.OK != 6 || report.Tasks.Changed != 0 || report.Tasks.Failed != 0 {
		t.Fatalf("read-only inspection should mark tasks ok with 0 changed: %+v", report.Tasks)
	}

	details, err := client.Executions().ReadDetails(execID)
	if err != nil || details == nil {
		t.Fatalf("missing execution details: %v", err)
	}
	var seenNode1, seenNode2 bool
	for _, ev := range details.Events {
		if strings.Contains(ev.Line, "inspect-secret-password") || strings.Contains(ev.Err, "inspect-secret-password") {
			t.Fatal("credential plaintext leaked into execution details")
		}
		if ev.Type == "task_end" && ev.AssetID == h1 && strings.Contains(ev.Line, "linux-node-1") {
			seenNode1 = true
		}
		if ev.Type == "task_end" && ev.AssetID == h2 && strings.Contains(ev.Line, "linux-node-2") {
			seenNode2 = true
		}
	}
	if !seenNode1 || !seenNode2 {
		t.Fatalf("expected retained outputs for both hosts, seenNode1=%v seenNode2=%v", seenNode1, seenNode2)
	}

	for name, cmds := range map[string][]string{"srv1": srv1.recordedCommands(), "srv2": srv2.recordedCommands()} {
		if len(cmds) != 3 {
			t.Fatalf("%s expected 3 fixed commands, got %v", name, cmds)
		}
		for _, c := range cmds {
			if strings.Contains(c, "sudo") || strings.Contains(c, "su ") {
				t.Fatalf("%s unexpectedly attempted privilege escalation: %q", name, c)
			}
		}
		if cmds[0] != inspectionHostnameCommand || cmds[1] != inspectionSystemCommand || cmds[2] != inspectionDiskCommand {
			t.Fatalf("%s ran non-fixed commands: %v", name, cmds)
		}
	}

	logText, err := client.Executions().ReadLog(ctx, execID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(logText, "inspect-secret-password") {
		t.Fatal("credential plaintext leaked into execution log")
	}
}

func TestReadOnlyInspection_PartialHostFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	client, cleanup := setupTestSDK(t)
	defer cleanup()

	healthy := startMockInspectionSSH(t, func(cmd string) (string, uint32) {
		switch cmd {
		case inspectionHostnameCommand:
			return "healthy-host\n", 0
		case inspectionSystemCommand:
			return "Linux 6.8.0 x86_64\nload average: 0.01\n", 0
		case inspectionDiskCommand:
			return "/dev/vda1 40G 4G 36G 10% /\n", 0
		default:
			return "", 1
		}
	})
	diskFail := startMockInspectionSSH(t, func(cmd string) (string, uint32) {
		switch cmd {
		case inspectionHostnameCommand:
			return "disk-fail-host\n", 0
		case inspectionSystemCommand:
			return "Linux 6.8.0 x86_64\nload average: 0.02\n", 0
		case inspectionDiskCommand:
			return "df: cannot read table of mounted file systems\n", 1
		default:
			return "", 1
		}
	})

	knownHosts := filepath.Join(home, ".ssh", "known_hosts")
	if err := util.AddKnownHost(healthy.ip, healthy.port, healthy.publicKey, knownHosts); err != nil {
		t.Fatal(err)
	}
	if err := util.AddKnownHost(diskFail.ip, diskFail.port, diskFail.publicKey, knownHosts); err != nil {
		t.Fatal(err)
	}

	// Reserve and close a port so the third host fails to connect reliably.
	closedLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, deadPortStr, _ := net.SplitHostPort(closedLn.Addr().String())
	deadPort, _ := strconv.Atoi(deadPortStr)
	_ = closedLn.Close()

	hOK, err := client.CreateHost(&Host{Name: "Healthy", IP: healthy.ip, Port: healthy.port, User: "ops", Password: "inspect-secret-password"})
	if err != nil {
		t.Fatal(err)
	}
	hCmdFail, err := client.CreateHost(&Host{Name: "CmdFail", IP: diskFail.ip, Port: diskFail.port, User: "ops", Password: "inspect-secret-password"})
	if err != nil {
		t.Fatal(err)
	}
	hConnFail, err := client.CreateHost(&Host{Name: "ConnFail", IP: "127.0.0.1", Port: deadPort, User: "ops", Password: "inspect-secret-password"})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	done := make(chan Progress, 1)
	execID, err := client.Runner().StartReadOnlyInspection(ctx, []int64{hOK, hCmdFail, hConnFail}, func(p Progress) {
		if p.Type == "execution_"+p.Status {
			done <- p
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	final := waitInspectionDone(t, done)
	if final.Status != "failed" {
		t.Fatalf("expected failed overall status on partial host failure, got %+v", final)
	}

	report, err := client.Executions().Report(ctx, execID)
	if err != nil {
		t.Fatal(err)
	}
	if report.TotalServers != 3 || report.SuccessServers != 1 || report.FailedServers != 2 || report.Unreachable != 1 {
		t.Fatalf("unexpected partial failure report: %+v", report)
	}

	details, err := client.Executions().ReadDetails(execID)
	if err != nil || details == nil {
		t.Fatalf("missing execution details: %v", err)
	}
	hostEndStatus := make(map[int64]string)
	for _, ev := range details.Events {
		if ev.Type == "host_end" {
			hostEndStatus[ev.AssetID] = ev.Status
		}
	}
	if hostEndStatus[hOK] != "ok" || hostEndStatus[hCmdFail] != "failed" || hostEndStatus[hConnFail] != "failed" {
		t.Fatalf("unexpected per-host outcomes: %+v", hostEndStatus)
	}
}

func TestReadOnlyInspection_FirstConnectionHostKeyTrustFlow(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	client, cleanup := setupTestSDK(t)
	defer cleanup()

	srv := startMockInspectionSSH(t, func(cmd string) (string, uint32) {
		switch cmd {
		case inspectionHostnameCommand:
			return "new-linux-host\n", 0
		case inspectionSystemCommand:
			return "Linux 6.8.0 x86_64\nload average: 0.00\n", 0
		case inspectionDiskCommand:
			return "/dev/vda1 20G 2G 18G 10% /\n", 0
		default:
			return "", 1
		}
	})
	id, err := client.CreateHost(&Host{Name: "FirstConnect", IP: srv.ip, Port: srv.port, User: "ops", Password: "inspect-secret-password"})
	if err != nil {
		t.Fatal(err)
	}

	ctx := context.Background()
	// 1. Pre-check observes unknown host key without authenticating.
	checks, err := client.Runner().CheckAssetHostKeys(ctx, []int64{id, id})
	if err != nil {
		t.Fatalf("CheckAssetHostKeys failed: %v", err)
	}
	if len(checks) != 1 || checks[0].Status != "unknown" || checks[0].Fingerprint != ssh.FingerprintSHA256(srv.publicKey) {
		t.Fatalf("unexpected host key check result: %+v", checks)
	}
	if srv.authAttempts.Load() != 0 {
		t.Fatal("host key check must not send credentials")
	}

	// 2. Running inspection before trusting must reject the unknown host without sending credentials.
	done1 := make(chan Progress, 1)
	exec1, err := client.Runner().StartReadOnlyInspection(ctx, []int64{id}, func(p Progress) {
		if p.Type == "execution_"+p.Status {
			done1 <- p
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if final1 := waitInspectionDone(t, done1); final1.Status != "failed" {
		t.Fatalf("expected untrusted host inspection to fail, got %+v", final1)
	}
	if srv.authAttempts.Load() != 0 {
		t.Fatal("untrusted host received credentials during inspection")
	}
	details1, err := client.Executions().ReadDetails(exec1)
	if err != nil || details1 == nil {
		t.Fatal(err)
	}
	var sawFingerprintErr bool
	for _, ev := range details1.Events {
		if ev.Type == "host_end" && strings.Contains(ev.Err, checks[0].Fingerprint) && strings.Contains(ev.Err, "unverified SSH host key") {
			sawFingerprintErr = true
		}
	}
	if !sawFingerprintErr {
		t.Fatalf("expected unverified SSH host key error with fingerprint, got events: %+v", details1.Events)
	}

	// 3. Reject wrong fingerprint, accept observed fingerprint without authenticating.
	if err := client.Runner().TrustAssetHostKeys(ctx, []AssetHostKeyTrustInput{{HostID: id, Fingerprint: "SHA256:wrong"}}); err == nil {
		t.Fatal("expected wrong fingerprint to be rejected")
	}
	if err := client.Runner().TrustAssetHostKeys(ctx, []AssetHostKeyTrustInput{{HostID: id, Fingerprint: checks[0].Fingerprint}}); err != nil {
		t.Fatalf("TrustAssetHostKeys failed: %v", err)
	}
	if srv.authAttempts.Load() != 0 {
		t.Fatal("TrustAssetHostKeys must not send credentials")
	}

	// 4. Re-check shows trusted, and inspection now succeeds.
	checks2, err := client.Runner().CheckAssetHostKeys(ctx, []int64{id})
	if err != nil || len(checks2) != 1 || checks2[0].Status != "trusted" {
		t.Fatalf("expected trusted after TrustAssetHostKeys, got %+v (%v)", checks2, err)
	}
	done2 := make(chan Progress, 1)
	exec2, err := client.Runner().StartReadOnlyInspection(ctx, []int64{id}, func(p Progress) {
		if p.Type == "execution_"+p.Status {
			done2 <- p
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if final2 := waitInspectionDone(t, done2); final2.Status != "success" {
		t.Fatalf("expected trusted host inspection to succeed, got %+v", final2)
	}
	report2, err := client.Executions().Report(ctx, exec2)
	if err != nil || report2.SuccessServers != 1 {
		t.Fatalf("unexpected report after trust: %+v (%v)", report2, err)
	}

	// 5. Changed host key must be flagged as mismatch and must never be overwritten.
	_, otherPriv, _ := ed25519.GenerateKey(rand.Reader)
	otherSigner, _ := ssh.NewSignerFromKey(otherPriv)
	knownPath := filepath.Join(home, ".ssh", "known_hosts")
	mismatchEntry := knownhosts.Line([]string{knownhosts.Normalize(net.JoinHostPort(srv.ip, strconv.Itoa(srv.port)))}, otherSigner.PublicKey()) + "\n"
	if err := os.WriteFile(knownPath, []byte(mismatchEntry), 0600); err != nil {
		t.Fatal(err)
	}
	checks3, err := client.Runner().CheckAssetHostKeys(ctx, []int64{id})
	if err != nil || len(checks3) != 1 || checks3[0].Status != "mismatch" {
		t.Fatalf("expected mismatch on changed host key, got %+v (%v)", checks3, err)
	}
	if err := client.Runner().TrustAssetHostKeys(ctx, []AssetHostKeyTrustInput{{HostID: id, Fingerprint: checks[0].Fingerprint}}); err == nil {
		t.Fatal("TrustAssetHostKeys must reject replacing a changed host key")
	}
}

func TestReadOnlyInspection_BoundsAndValidation(t *testing.T) {
	client, cleanup := setupTestSDK(t)
	defer cleanup()
	ctx := context.Background()

	if _, err := client.Runner().StartReadOnlyInspection(ctx, nil, nil); err == nil {
		t.Fatal("expected error for empty asset list")
	}
	if _, err := client.Runner().CheckAssetHostKeys(ctx, nil); err == nil {
		t.Fatal("expected error for empty host key check list")
	}
	tooMany := make([]int64, maxAdHocTargets+1)
	for i := range tooMany {
		tooMany[i] = int64(i + 1)
	}
	if _, err := client.Runner().StartReadOnlyInspection(ctx, tooMany, nil); err == nil {
		t.Fatal("expected error for exceeding max targets")
	}
	if _, err := client.Runner().CheckAssetHostKeys(ctx, tooMany); err == nil {
		t.Fatal("expected error for exceeding max targets in host key check")
	}
	if _, err := client.Runner().StartReadOnlyInspection(ctx, []int64{99999}, nil); err == nil {
		t.Fatal("expected error for missing asset ID")
	}
	_ = fmt.Sprintf("validated")
}
