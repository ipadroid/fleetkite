package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/ipadroid/fleetkite/sdk"
)

// TestOrbStackReadOnlyAssetInspection 在本机 OrbStack Linux 虚拟机上端到端验证：
// 1. 首次连接无 known_hosts 记录时，CheckReadOnlyInspectionHostKeys 识别 unknown 指纹且不自动信任；
// 2. TrustReadOnlyInspectionHostKeys 显式信任后，StartReadOnlyInspection 执行固定只读检查（主机名/系统负载/磁盘）；
// 3. 同一批次包含不可达主机时，正常主机返回巡检输出，失败主机独立报错。
// 仅在显式设置 FLEETKITE_ORBSTACK_TEST=1 时执行。
func TestOrbStackReadOnlyAssetInspection(t *testing.T) {
	if os.Getenv("FLEETKITE_ORBSTACK_TEST") != "1" {
		t.Skip("set FLEETKITE_ORBSTACK_TEST=1 to run OrbStack VM integration checks")
	}
	user := os.Getenv("USER")
	if user == "" {
		user = "ipadroid"
	}
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := ""
	for _, candidate := range []string{"id_ed25519", "id_rsa", "id_ecdsa"} {
		p := filepath.Join(realHome, ".ssh", candidate)
		if _, statErr := os.Stat(p); statErr == nil {
			keyPath = p
			break
		}
	}
	if keyPath == "" {
		t.Skip("no local SSH private key found for OrbStack test")
	}

	// 使用独立临时 HOME 隔离 known_hosts，验证真实首次连接信任流程。
	isolatedHome := t.TempDir()
	t.Setenv("HOME", isolatedHome)
	t.Setenv("USERPROFILE", isolatedHome)

	app, cleanup := setupTestApp(t)
	defer cleanup()

	// 从两种清单格式导入测试机，再通过真实 SSH 完成首次巡检。
	fixtures := map[string]string{
		"hosts.yml":  fmt.Sprintf("all:\n  hosts:\n    noble:\n      ansible_host: fleetkite-test-noble.orb.local\n      ansible_user: %q\n      ansible_ssh_private_key_file: %q\n", user, keyPath),
		"ssh_config": fmt.Sprintf("Host rocky\n HostName fleetkite-test-rocky.orb.local\n User %q\n IdentityFile %q\n", user, keyPath),
	}
	for name, content := range fixtures {
		filename := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(filename, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
		preview, err := app.PreviewInventoryImportFile(filename, "auto")
		if err != nil {
			t.Fatal(err)
		}
		if len(preview.Hosts) != 1 || preview.Hosts[0].Status != "new" {
			t.Fatalf("unexpected preview for %s: %+v", name, preview.Hosts)
		}
		result, err := app.ConfirmInventoryImport(sdk.InventoryImportConfirmRequest{
			SourcePath: preview.SourcePath, SourceHash: preview.SourceHash, Format: preview.Format,
			SelectedKeys: []string{preview.Hosts[0].EntryKey}, HasSelection: true,
		})
		if err != nil || result.AddedHosts != 1 {
			t.Fatalf("import %s: %+v, %v", name, result, err)
		}
	}
	hosts, err := app.ListHosts()
	if err != nil {
		t.Fatal(err)
	}
	ids := make(map[string]int64)
	for _, host := range hosts {
		ids[host.Name] = host.ID
	}
	nobleID, rockyID := ids["noble"], ids["rocky"]
	if nobleID == 0 || rockyID == 0 {
		t.Fatal("expected both test assets to be imported")
	}

	// 1. 首次检查两台 Linux 资产应返回 unknown 指纹
	checks, err := app.CheckReadOnlyInspectionHostKeys([]int64{nobleID, rockyID})
	if err != nil {
		t.Fatalf("CheckReadOnlyInspectionHostKeys failed: %v", err)
	}
	if len(checks) != 2 || checks[0].Status != "unknown" || checks[1].Status != "unknown" {
		t.Fatalf("expected unknown host keys on clean known_hosts, got %+v", checks)
	}

	// 2. 显式信任两台指纹
	if err := app.TrustReadOnlyInspectionHostKeys([]sdk.AssetHostKeyTrustInput{
		{HostID: checks[0].HostID, Fingerprint: checks[0].Fingerprint},
		{HostID: checks[1].HostID, Fingerprint: checks[1].Fingerprint},
	}); err != nil {
		t.Fatalf("TrustReadOnlyInspectionHostKeys failed: %v", err)
	}

	// 3. 加入一个不可达端口资产，验证正常 + 部分主机失败混合巡检
	closedLn, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, deadPortStr, _ := net.SplitHostPort(closedLn.Addr().String())
	deadPort, _ := strconv.Atoi(deadPortStr)
	_ = closedLn.Close()
	deadID, err := app.CreateHost(&sdk.Host{
		Name:     "Unreachable Node",
		IP:       "127.0.0.1",
		Port:     deadPort,
		AuthMode: "host",
		User:     user,
		KeyPath:  keyPath,
	})
	if err != nil {
		t.Fatal(err)
	}

	execID, err := app.StartReadOnlyInspection([]int64{nobleID, rockyID, deadID})
	if err != nil {
		t.Fatalf("StartReadOnlyInspection failed: %v", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	var rec *sdk.Execution
	for time.Now().Before(deadline) {
		rec, err = app.GetExecution(execID)
		if err != nil {
			t.Fatal(err)
		}
		if rec.Status != "running" && rec.Status != "queued" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if rec == nil || rec.Status != "failed" {
		t.Fatalf("expected failed overall status due to unreachable host, got %+v", rec)
	}

	report, err := app.sdk.Executions().Report(context.Background(), execID)
	if err != nil {
		t.Fatal(err)
	}
	if report.TotalServers != 3 || report.SuccessServers != 2 || report.FailedServers != 1 || report.Unreachable != 1 {
		t.Fatalf("unexpected OrbStack mixed inspection report: %+v", report)
	}

	details, err := app.GetExecutionDetails(execID)
	if err != nil || details == nil {
		t.Fatalf("missing execution details: %v", err)
	}
	var nobleDisk, rockyDisk bool
	for _, ev := range details.Events {
		if ev.Type == "task_end" && ev.Task == "Disk" && ev.Status == "ok" && strings.Contains(ev.Line, "Mounted on") {
			if ev.AssetID == nobleID {
				nobleDisk = true
			}
			if ev.AssetID == rockyID {
				rockyDisk = true
			}
		}
	}
	if !nobleDisk || !rockyDisk {
		t.Fatalf("expected Disk outputs from both OrbStack VMs, noble=%v rocky=%v", nobleDisk, rockyDisk)
	}
	t.Logf("OrbStack read-only inspection verified: success=%d failed=%d unreachable=%d",
		report.SuccessServers, report.FailedServers, report.Unreachable)
}
