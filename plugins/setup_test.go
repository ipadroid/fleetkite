package plugins

import (
	"context"
	"testing"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

func TestSetupPlugin_NameAndValidate(t *testing.T) {
	p := &SetupPlugin{}
	if p.Name() != "setup" {
		t.Errorf("expected plugin name 'setup', got '%s'", p.Name())
	}
	if err := p.Validate(nil); err != nil {
		t.Errorf("expected validate to succeed, got error: %v", err)
	}
}

func TestSetupPublishesFleetKiteFactsAndLegacyAliases(t *testing.T) {
	conn, _ := newMockSSHServer(t, func(command string) (string, string, int) {
		switch command {
		case "cat /etc/os-release":
			return "ID=debian\nVERSION_ID=12\n", "", 0
		case "nproc":
			return "4\n", "", 0
		case "ip route get 1.1.1.1 2>/dev/null":
			return "1.1.1.1 via 192.0.2.1 dev eth0 src 192.0.2.15\n", "", 0
		default:
			return "", "", 1
		}
	})
	vars := plugin.NewVariableStore()
	ctx := context.WithValue(context.Background(), plugin.ContextKeyVars, vars)
	result, err := (&SetupPlugin{}).Execute(ctx, conn, nil)
	if err != nil {
		t.Fatal(err)
	}
	for key, expected := range map[string]interface{}{"id": "debian", "os_family": "Debian", "version_id": "12", "processor_vcpus": 4} {
		name := "fleetkite_" + key
		if result.Data[name] != expected || vars.Get(name) != expected {
			t.Fatalf("incorrect fact %q in the result or variable store", name)
		}
	}
	const expression = "{{ fleetkite_default_ipv4.address }}"
	if got := plugin.RenderString(expression, vars.GetAll()); got != "192.0.2.15" {
		t.Fatalf("network template returned %q", got)
	}
}

func TestParseCpuInfo(t *testing.T) {
	sampleCpuinfo := `processor	: 0
vendor_id	: GenuineIntel
cpu family	: 6
model		: 165
model name	: Intel(R) Core(TM) i7-10700K CPU @ 3.80GHz
stepping	: 5
processor	: 1
vendor_id	: GenuineIntel
model name	: Intel(R) Core(TM) i7-10700K CPU @ 3.80GHz
`
	// Case 1: nproc provided
	model, vcpus := parseCpuInfo(sampleCpuinfo, "8")
	if vcpus != 8 {
		t.Errorf("expected 8 vcpus, got %d", vcpus)
	}
	if model != "Intel(R) Core(TM) i7-10700K CPU @ 3.80GHz" {
		t.Errorf("unexpected cpu model: %s", model)
	}

	// Case 2: fallback to processor count in cpuinfo
	model, vcpus = parseCpuInfo(sampleCpuinfo, "")
	if vcpus != 2 {
		t.Errorf("expected 2 vcpus from fallback, got %d", vcpus)
	}
}

func TestParseMemInfo(t *testing.T) {
	sampleMeminfo := `MemTotal:       16384000 kB
MemFree:         4096000 kB
MemAvailable:    8192000 kB
Buffers:          500000 kB
Cached:          3000000 kB
SwapTotal:       2048000 kB
SwapFree:        1024000 kB
`
	memTotal, memFree, swapTotal, swapFree := parseMemInfo(sampleMeminfo)
	if memTotal != 16000 {
		t.Errorf("expected memTotal 16000 MB, got %d", memTotal)
	}
	// MemAvailable takes priority over MemFree for available memory
	if memFree != 8000 {
		t.Errorf("expected memFree 8000 MB, got %d", memFree)
	}
	if swapTotal != 2000 {
		t.Errorf("expected swapTotal 2000 MB, got %d", swapTotal)
	}
	if swapFree != 1000 {
		t.Errorf("expected swapFree 1000 MB, got %d", swapFree)
	}
}

func TestParseDfOutput(t *testing.T) {
	sampleDf := `Filesystem     1048576-blocks  Used Available Capacity Mounted on
/dev/root               50000 15000     32500      32% /
/dev/sda1                1024   200       824      20% /boot
tmpfs                    8000     0      8000       0% /dev/shm
`
	mounts := parseDfOutput(sampleDf)
	if len(mounts) != 3 {
		t.Fatalf("expected 3 mounts, got %d", len(mounts))
	}

	rootMount := mounts[0]
	if rootMount["mount"] != "/" || rootMount["device"] != "/dev/root" {
		t.Errorf("unexpected root mount: %v", rootMount)
	}
	if rootMount["size_total"] != int64(50000) || rootMount["size_available"] != int64(32500) {
		t.Errorf("unexpected root sizes: %v", rootMount)
	}
}

func TestParseDefaultIPv4(t *testing.T) {
	// Case 1: parse from ip route
	routeSample := "1.1.1.1 via 192.168.1.1 dev eth0 src 192.168.1.150 uid 1000\n    cache"
	res := parseDefaultIPv4(routeSample, "")
	if res["address"] != "192.168.1.150" {
		t.Errorf("expected address 192.168.1.150, got %v", res["address"])
	}
	if res["interface"] != "eth0" {
		t.Errorf("expected interface eth0, got %v", res["interface"])
	}
	if res["gateway"] != "192.168.1.1" {
		t.Errorf("expected gateway 192.168.1.1, got %v", res["gateway"])
	}

	// Case 2: fallback to hostname -I
	resFallback := parseDefaultIPv4("", "10.0.0.15 172.17.0.1")
	if resFallback["address"] != "10.0.0.15" {
		t.Errorf("expected address 10.0.0.15, got %v", resFallback["address"])
	}
}
