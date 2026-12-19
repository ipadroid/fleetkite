package plugins

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/plugin"
)

type SetupPlugin struct{}

func init() {
	plugin.Register(&SetupPlugin{})
}

func (p *SetupPlugin) Name() string {
	return "setup"
}

// validateSetupArgs 拒绝用户传入的额外参数，同时保留执行器注入的 become 内部字段。
// 错误信息仅报告参数名，不回显参数值。
func validateSetupArgs(args map[string]any) error {
	for _, key := range slices.Sorted(maps.Keys(args)) {
		switch key {
		case "_become_enabled", "_become_method", "_become_user", "_become_password":
			continue
		default:
			return fmt.Errorf("setup does not accept argument '%s'", key)
		}
	}
	return nil
}

func (p *SetupPlugin) Validate(args map[string]interface{}) error {
	return validateSetupArgs(args)
}

// ValidateRendered 与 Validate 共用无参数校验，拒绝额外用户参数并保留执行器内部 become 参数。
func (p *SetupPlugin) ValidateRendered(args map[string]any) error {
	return validateSetupArgs(args)
}

func (p *SetupPlugin) Execute(ctx context.Context, conn plugin.ServerConnection, args map[string]interface{}) (plugin.Result, error) {
	if err := validateSetupArgs(args); err != nil {
		return plugin.Result{Status: plugin.StatusFailed}, err
	}
	vs, ok := ctx.Value(plugin.ContextKeyVars).(*plugin.VariableStore)
	if !ok || vs == nil {
		return plugin.Result{Status: plugin.StatusFailed}, fmt.Errorf("variable store not found in context")
	}

	facts := collectSetupFacts(func(command string) (string, error) {
		return p.runCmd(ctx, conn, command)
	})

	result := make(map[string]interface{}, len(facts))
	for key, value := range facts {
		name := "fleetkite_" + key
		vs.Set(name, value)
		result[name] = value
	}

	return plugin.Result{
		Status: plugin.StatusOk,
		Msg:    fmt.Sprintf("Gathered %d facts", len(facts)),
		Data:   result,
	}, nil
}

func collectSetupFacts(run func(string) (string, error)) map[string]interface{} {
	facts := make(map[string]interface{})

	// 1. Collect OS information from /etc/os-release
	if output, err := run("cat /etc/os-release"); err == nil {
		for _, line := range strings.Split(output, "\n") {
			if strings.Contains(line, "=") {
				parts := strings.SplitN(line, "=", 2)
				key := strings.ToLower(parts[0])
				val := strings.Trim(parts[1], "\"")
				facts[key] = val
			}
		}
		// Derive os_family
		if id, ok := facts["id"].(string); ok {
			switch strings.ToLower(id) {
			case "ubuntu", "debian", "linuxmint":
				facts["os_family"] = "Debian"
			case "centos", "fedora", "rhel", "almalinux", "rocky":
				facts["os_family"] = "RedHat"
			case "arch", "manjaro":
				facts["os_family"] = "Archlinux"
			case "alpine":
				facts["os_family"] = "Alpine"
			}
		}
		if family, ok := facts["id_like"].(string); ok && facts["os_family"] == nil {
			if strings.Contains(strings.ToLower(family), "debian") {
				facts["os_family"] = "Debian"
			} else if strings.Contains(strings.ToLower(family), "rhel") || strings.Contains(strings.ToLower(family), "fedora") {
				facts["os_family"] = "RedHat"
			}
		}
	}

	// 若未能从 /etc/os-release 获取系统家族（例如 macOS 本地连接），回退到 uname -s
	if facts["os_family"] == nil {
		if output, err := run("uname -s"); err == nil {
			switch strings.TrimSpace(output) {
			case "Darwin":
				facts["os_family"] = "Darwin"
			case "FreeBSD":
				facts["os_family"] = "FreeBSD"
			}
		}
	}

	// 2. Collect architecture info
	if output, err := run("uname -m"); err == nil {
		facts["architecture"] = strings.TrimSpace(output)
	}

	// 3. Collect kernel version
	if output, err := run("uname -r"); err == nil {
		facts["kernel"] = strings.TrimSpace(output)
	}

	// 4. Collect hostname
	if output, err := run("hostname"); err == nil {
		facts["hostname"] = strings.TrimSpace(output)
	}

	// 5. Collect current time
	if output, err := run("date +%Y-%m-%dT%H:%M:%S%z"); err == nil {
		iso8601 := strings.TrimSpace(output)
		facts["date_time"] = map[string]interface{}{
			"iso8601": iso8601,
		}
	}

	// 6. Collect CPU information
	nprocOut, _ := run("nproc")
	cpuinfoOut, _ := run("cat /proc/cpuinfo")
	cpuModel, vcpus := parseCpuInfo(cpuinfoOut, nprocOut)
	if vcpus > 0 {
		facts["processor_vcpus"] = vcpus
		facts["processor_count"] = vcpus
	}
	if cpuModel != "" {
		facts["processor"] = []string{cpuModel}
	}

	// 7. Collect Memory information
	if meminfoOut, err := run("cat /proc/meminfo"); err == nil {
		memTotal, memFree, swapTotal, swapFree := parseMemInfo(meminfoOut)
		if memTotal > 0 {
			facts["memtotal_mb"] = memTotal
			facts["memfree_mb"] = memFree
			facts["swaptotal_mb"] = swapTotal
			facts["swapfree_mb"] = swapFree
		}
	}

	// 8. Collect Mounts/Disks
	if dfOut, err := run("df -mP"); err == nil {
		mounts := parseDfOutput(dfOut)
		if len(mounts) > 0 {
			facts["mounts"] = mounts
		}
	}

	// 9. Collect Default IPv4 Network info
	routeOut, _ := run("ip route get 1.1.1.1 2>/dev/null")
	hostIOut, _ := run("hostname -I 2>/dev/null")
	defaultIPv4 := parseDefaultIPv4(routeOut, hostIOut)
	if len(defaultIPv4) > 0 {
		facts["default_ipv4"] = defaultIPv4
	}

	return facts
}

func (p *SetupPlugin) runCmd(ctx context.Context, conn plugin.ServerConnection, cmd string) (string, error) {
	if local, ok := plugin.LocalFromContext(ctx); ok {
		out, err := local.CommandOutput(ctx, cmd)
		return string(out), err
	}
	return runRemote(conn, cmd)
}

// parseCpuInfo parses vcpu count and processor model name
func parseCpuInfo(cpuinfoOut, nprocOut string) (string, int) {
	vcpus := 0
	if n := strings.TrimSpace(nprocOut); n != "" {
		if val, err := strconv.Atoi(n); err == nil && val > 0 {
			vcpus = val
		}
	}

	processorCount := 0
	var model string
	for _, line := range strings.Split(cpuinfoOut, "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "processor") {
			processorCount++
		}
		if model == "" && strings.HasPrefix(line, "model name") {
			parts := strings.SplitN(line, ":", 2)
			if len(parts) == 2 {
				model = strings.TrimSpace(parts[1])
			}
		}
	}
	if vcpus == 0 {
		vcpus = processorCount
	}
	return model, vcpus
}

// parseMemInfo parses memory metrics in MB from /proc/meminfo
func parseMemInfo(meminfoOut string) (memTotal, memFree, swapTotal, swapFree int64) {
	re := regexp.MustCompile(`^([A-Za-z]+):\s+(\d+)\s+kB`)
	for _, line := range strings.Split(meminfoOut, "\n") {
		match := re.FindStringSubmatch(strings.TrimSpace(line))
		if len(match) == 3 {
			key := match[1]
			kb, err := strconv.ParseInt(match[2], 10, 64)
			if err != nil {
				continue
			}
			mb := kb / 1024
			switch key {
			case "MemTotal":
				memTotal = mb
			case "MemFree", "MemAvailable":
				if memFree == 0 || key == "MemAvailable" {
					memFree = mb
				}
			case "SwapTotal":
				swapTotal = mb
			case "SwapFree":
				swapFree = mb
			}
		}
	}
	return
}

// parseDfOutput parses POSIX df -mP output
func parseDfOutput(dfOut string) []map[string]interface{} {
	var mounts []map[string]interface{}
	lines := strings.Split(strings.TrimSpace(dfOut), "\n")
	if len(lines) <= 1 {
		return mounts
	}

	for _, line := range lines[1:] {
		fields := strings.Fields(line)
		if len(fields) >= 6 {
			total, _ := strconv.ParseInt(fields[1], 10, 64)
			avail, _ := strconv.ParseInt(fields[3], 10, 64)
			mounts = append(mounts, map[string]interface{}{
				"device":         fields[0],
				"size_total":     total,
				"size_available": avail,
				"mount":          fields[5],
			})
		}
	}
	return mounts
}

// parseDefaultIPv4 extracts default IPv4 address, interface, and gateway
func parseDefaultIPv4(routeOut, hostIOut string) map[string]interface{} {
	res := make(map[string]interface{})
	// Sample ip route: "1.1.1.1 via 192.168.1.1 dev eth0 src 192.168.1.50 uid 1000"
	fields := strings.Fields(routeOut)
	for i := 0; i < len(fields)-1; i++ {
		if fields[i] == "dev" {
			res["interface"] = fields[i+1]
		}
		if fields[i] == "via" {
			res["gateway"] = fields[i+1]
		}
		if fields[i] == "src" {
			res["address"] = fields[i+1]
		}
	}

	// Fallback to hostname -I if address wasn't resolved
	if _, ok := res["address"]; !ok {
		for _, ip := range strings.Fields(hostIOut) {
			if !strings.HasPrefix(ip, "127.") && !strings.Contains(ip, ":") {
				res["address"] = ip
				break
			}
		}
	}

	return res
}

func (p *SetupPlugin) SupportsCheckMode() bool { return true }
func (p *SetupPlugin) SupportsLocalMode() bool { return true }
