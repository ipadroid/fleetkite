package sdk

import (
	"context"
	"net"
	"testing"
)

func TestDiscoverAndImportSelectedLocalEndpoint(t *testing.T) {
	service, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer service.Close()
	client, stop := setupTestSDK(t)
	defer stop()
	ctx := context.Background()
	port := service.Addr().(*net.TCPAddr).Port
	if _, err := client.Inventory().DiscoverPorts(ctx, "127.0.0.0/8", port); err == nil {
		t.Fatal("oversized scope accepted")
	}
	result, err := client.Inventory().DiscoverPorts(ctx, "127.0.0.1/32", port)
	if err != nil || result.Checked != 1 || len(result.Candidates) != 1 {
		t.Fatalf("unexpected discovery result: %+v, %v", result, err)
	}
	if hosts, err := client.ListHosts(); err != nil || len(hosts) != 0 {
		t.Fatal("discovery should not create assets")
	}
	imported, err := client.Inventory().ImportDiscoveredAssets(ctx, result.Candidates, "ops")
	if err != nil || imported.Added != 1 {
		t.Fatalf("unexpected import result: %+v, %v", imported, err)
	}
	imported, err = client.Inventory().ImportDiscoveredAssets(ctx, result.Candidates, "other")
	if err != nil || imported.Added != 0 || imported.Skipped != 1 {
		t.Fatalf("repeat import failed: %+v, %v", imported, err)
	}
	hosts, err := client.ListHosts()
	if err != nil || len(hosts) != 1 || hosts[0].User != "ops" || hosts[0].Port != port {
		t.Fatalf("existing asset changed: %v", err)
	}
}
