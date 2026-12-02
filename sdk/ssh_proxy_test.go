package sdk

import (
	"context"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk/store"
	"golang.org/x/crypto/ssh"
)

func TestAssetSSHViaConfiguredProxy(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	sshHost, sshPort, key, requests := sdkReviewSSH(t)
	localSSH := net.JoinHostPort(sshHost, strconv.Itoa(sshPort))
	const target = "ssh-via-proxy.invalid:22"
	const proxyPassword = "fixture-proxy-secret"
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "CONNECT" || r.Host != target || r.Header.Get("Proxy-Authorization") !=
			"Basic "+base64.StdEncoding.EncodeToString([]byte("operator:"+proxyPassword)) {
			http.Error(w, "proxy authorization required", http.StatusProxyAuthRequired)
			return
		}
		upstream, err := net.DialTimeout("tcp", localSSH, time.Second)
		if err != nil {
			http.Error(w, "upstream unavailable", 502)
			return
		}
		defer upstream.Close()
		client, buffer, err := w.(http.Hijacker).Hijack()
		if err != nil {
			return
		}
		defer client.Close()
		_, _ = buffer.WriteString("HTTP/1.1 200 Connection Established\r\n\r\n")
		_ = buffer.Flush()
		go func() { _, _ = io.Copy(upstream, buffer); _ = upstream.Close() }()
		_, _ = io.Copy(client, upstream)
	}))
	defer proxy.Close()
	proxyURL, err := url.Parse(proxy.URL)
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	credential, err := client.Inventory().CreateSSHCredential(SSHCredentialInput{Name: "operator", User: "user", Method: "password", Password: "fixture-ssh"})
	if err != nil {
		t.Fatal(err)
	}
	id, err := client.CreateHost(&Host{IP: "ssh-via-proxy.invalid", Port: 22, AuthMode: "credential", CredentialID: credential})
	if err != nil {
		t.Fatal(err)
	}
	settings := SSHProxyInput{Protocol: "http", Address: proxyURL.Host, Username: "operator", Password: proxyPassword}
	inv := client.Inventory()
	if err := inv.SaveSSHProxy(id, settings); err != nil {
		t.Fatal(err)
	}
	settings.Password, settings.KeepPassword = "", true
	if err := inv.SaveSSHProxy(id, settings); err != nil {
		t.Fatal(err)
	}
	var ciphertext string
	if err := client.Store().DB().QueryRow("SELECT password FROM host_ssh_proxies WHERE host_id=?", id).Scan(&ciphertext); err != nil || ciphertext == "" || strings.Contains(ciphertext, proxyPassword) {
		t.Fatal("proxy secret was not retained securely", err)
	}
	if _, _, err := inv.OpenHostTerminal(ctx, id); err == nil || !strings.Contains(err.Error(), "unverified SSH host key") || requests.Load() != 0 {
		t.Fatal("proxy bypassed target host identity check", err)
	}
	if err := inv.TrustHostKey(ctx, id, ssh.FingerprintSHA256(key)); err != nil {
		t.Fatal("verify target key via proxy", err)
	}
	conn, _, err := inv.OpenHostTerminal(ctx, id)
	if err != nil {
		t.Fatal("open terminal via proxy", err)
	}
	_ = conn.Close()
	if err := inv.TestConnection(ctx, id); err != nil {
		t.Fatal("probe via proxy", err)
	}
	if err := inv.TestSSHCredential(ctx, credential, id, SSHCredentialInput{Name: "operator", User: "user", Method: "password"}); err != nil {
		t.Fatal("test credential via proxy", err)
	}
	if contents, err := os.ReadFile(filepath.Join(home, ".ssh", "known_hosts")); err != nil || !strings.Contains(string(contents), "ssh-via-proxy.invalid ") {
		t.Fatal("target key was not stored under the logical host name", err)
	}
	if err := inv.SaveSSHProxy(id, SSHProxyInput{}); err != nil {
		t.Fatal(err)
	}
	if state, err := inv.GetSSHProxy(id); err != nil || state.Protocol != "" || state.HasPassword {
		t.Fatal("direct mode did not remove saved proxy state", err)
	}
}

func TestSOCKS5ProxyForwardsHostname(t *testing.T) {
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	fixture := make(chan error, 1)
	go func() {
		conn, err := listener.Accept()
		if err == nil {
			defer conn.Close()
			_ = conn.SetDeadline(time.Now().Add(3 * time.Second))
			err = socksFixture(conn)
		}
		fixture <- err
	}()
	client, err := New(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	id, err := client.CreateHost(&Host{IP: "only-proxy.invalid", User: "fixture", Port: 22})
	if err != nil {
		t.Fatal(err)
	}
	inv := client.Inventory()
	if err := inv.SaveSSHProxy(id, SSHProxyInput{Protocol: "socks5", Address: listener.Addr().String()}); err != nil {
		t.Fatal(err)
	}
	dial, err := inv.sshProxyDialer(id)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	conn, err := dial(ctx, "tcp", "only-proxy.invalid:22")
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	_ = conn.SetReadDeadline(time.Now().Add(time.Second))
	data := make([]byte, 2)
	if _, err := io.ReadFull(conn, data); err != nil || string(data) != "OK" {
		t.Fatal("proxy data was not forwarded", err)
	}
	if err := <-fixture; err != nil {
		t.Fatal(err)
	}
}

func socksFixture(conn net.Conn) error {
	greeting := make([]byte, 3)
	if _, err := io.ReadFull(conn, greeting); err != nil {
		return err
	}
	if string(greeting) != "\x05\x01\x00" {
		return fmt.Errorf("unexpected SOCKS greeting: %x", greeting)
	}
	if _, err := conn.Write([]byte{5, 0}); err != nil {
		return err
	}
	request := make([]byte, 5+len("only-proxy.invalid")+2)
	if _, err := io.ReadFull(conn, request); err != nil {
		return err
	}
	if request[3] != 3 || string(request[5:len(request)-2]) != "only-proxy.invalid" || request[len(request)-1] != 22 {
		return fmt.Errorf("unexpected SOCKS request: %x", request)
	}
	_, err := conn.Write([]byte{5, 0, 0, 1, 127, 0, 0, 1, 0, 22, 'O', 'K'})
	return err
}

func TestHTTPSProxyRejectsUntrustedCertificate(t *testing.T) {
	fixture := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
	}))
	fixture.Config.ErrorLog = log.New(io.Discard, "", 0)
	fixture.StartTLS()
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, err := dialSSHProxy(ctx, "tcp", "unresolved.invalid:22", store.SSHProxy{Protocol: "https", Address: fixture.Listener.Addr().String()})
	var authority x509.UnknownAuthorityError
	if !errors.As(err, &authority) {
		t.Fatalf("wanted certificate verification error, got %v", err)
	}
}
