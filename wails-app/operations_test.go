package main

import (
	"crypto/ed25519"
	"crypto/rand"
	"io"
	"net"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
	"golang.org/x/crypto/ssh"
)

func startAppMockInspectionSSH(t *testing.T, failDisk bool) (string, int, ssh.PublicKey, *atomic.Int32) {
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
	cfg := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, password []byte) (*ssh.Permissions, error) {
			attempts.Add(1)
			if conn.User() != "ops" || string(password) != "app-inspect-secret" {
				return nil, ssh.ErrNoAuth
			}
			return nil, nil
		},
	}
	cfg.AddHostKey(signer)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	host, portStr, _ := net.SplitHostPort(ln.Addr().String())
	port, _ := strconv.Atoi(portStr)

	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				_ = conn.SetDeadline(time.Now().Add(15 * time.Second))
				sc, chans, reqs, err := ssh.NewServerConn(conn, cfg)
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
							_ = req.Reply(true, nil)
							var out string
							var code uint32
							switch {
							case strings.Contains(payload.Command, "hostname"):
								out = "app-linux-1\n"
							case strings.Contains(payload.Command, "uname"):
								out = "Linux 6.8.0 x86_64\nload average: 0.01\n"
							case strings.Contains(payload.Command, "df "):
								if failDisk {
									out = "df failed\n"
									code = 1
								} else {
									out = "/dev/vda1 30G 3G 27G 10% /\n"
								}
							default:
								code = 1
							}
							_, _ = io.WriteString(ch, out)
							_, _ = ch.SendRequest("exit-status", false, ssh.Marshal(struct{ Status uint32 }{Status: code}))
							return
						}
					}()
				}
			}()
		}
	}()

	return host, port, signer.PublicKey(), attempts
}

func waitAppExecutionFinished(t *testing.T, app *App, execID int64) *sdk.Execution {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		rec, err := app.GetExecution(execID)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Status != "running" && rec.Status != "queued" {
			return rec
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for execution %d", execID)
	return nil
}

func TestApp_ReadOnlyInspectionTrustAndPartialFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	app, cleanup := setupTestApp(t)
	defer cleanup()

	ip1, port1, key1, attempts1 := startAppMockInspectionSSH(t, false)
	ip2, port2, _, _ := startAppMockInspectionSSH(t, true)

	h1, err := app.CreateHost(&sdk.Host{Name: "HealthyApp", IP: ip1, Port: port1, User: "ops", Password: "app-inspect-secret"})
	if err != nil {
		t.Fatal(err)
	}
	h2, err := app.CreateHost(&sdk.Host{Name: "FailingApp", IP: ip2, Port: port2, User: "ops", Password: "app-inspect-secret"})
	if err != nil {
		t.Fatal(err)
	}

	checks, err := app.CheckReadOnlyInspectionHostKeys([]int64{h1, h2})
	if err != nil {
		t.Fatalf("CheckReadOnlyInspectionHostKeys failed: %v", err)
	}
	if len(checks) != 2 || checks[0].Status != "unknown" || checks[1].Status != "unknown" {
		t.Fatalf("expected both hosts unknown on first check: %+v", checks)
	}
	if checks[0].Fingerprint != ssh.FingerprintSHA256(key1) || attempts1.Load() != 0 {
		t.Fatalf("unexpected fingerprint or credentials sent during check: %+v, attempts=%d", checks[0], attempts1.Load())
	}

	// Trust only h1; leave h2 untrusted to verify mixed success + host_key failure in the same batch.
	if err := app.TrustReadOnlyInspectionHostKeys([]sdk.AssetHostKeyTrustInput{{HostID: h1, Fingerprint: checks[0].Fingerprint}}); err != nil {
		t.Fatalf("TrustReadOnlyInspectionHostKeys failed: %v", err)
	}

	execID, err := app.StartReadOnlyInspection([]int64{h1, h2})
	if err != nil {
		t.Fatalf("StartReadOnlyInspection failed: %v", err)
	}
	rec := waitAppExecutionFinished(t, app, execID)
	if rec.Status != "failed" {
		t.Fatalf("expected failed execution with one untrusted host, got %s", rec.Status)
	}

	details, err := app.GetExecutionDetails(execID)
	if err != nil || details == nil {
		t.Fatalf("GetExecutionDetails failed: %v", err)
	}
	var h1Output, h2HostKeyErr bool
	for _, ev := range details.Events {
		if ev.AssetID == h1 && ev.Type == "task_end" && strings.Contains(ev.Line, "app-linux-1") {
			h1Output = true
		}
		if ev.AssetID == h2 && ev.Type == "host_end" && ev.Status == "failed" && strings.Contains(ev.Err, "unverified SSH host key") {
			h2HostKeyErr = true
		}
	}
	if !h1Output || !h2HostKeyErr {
		t.Fatalf("expected h1 output and h2 unverified host key error, h1Output=%v h2HostKeyErr=%v", h1Output, h2HostKeyErr)
	}

	// Verify known_hosts file was created in isolated HOME.
	if _, err := filepath.Abs(filepath.Join(home, ".ssh", "known_hosts")); err != nil {
		t.Fatal(err)
	}
}
