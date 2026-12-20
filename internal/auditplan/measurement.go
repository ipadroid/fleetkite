package auditplan

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

// HealthScript is fixed. Plan options never flow into shell text.
const HealthScript = `echo "---DF---"
if command -v df >/dev/null 2>&1; then
  df -P -T 2>/dev/null || df -P 2>/dev/null || echo "DF_UNAVAILABLE"
else
  echo "DF_UNAVAILABLE"
fi
echo "---MEM---"
if command -v free >/dev/null 2>&1; then
  free -m 2>/dev/null || echo "MEM_UNAVAILABLE"
else
  echo "MEM_UNAVAILABLE"
fi
echo "---LOAD---"
if [ -r /proc/loadavg ]; then
  cat /proc/loadavg 2>/dev/null || uptime 2>/dev/null || echo "LOAD_UNAVAILABLE"
else
  uptime 2>/dev/null || echo "LOAD_UNAVAILABLE"
fi`

const maxAuditLoadValue = 1000000.0

// HealthSample holds local measurements. Legacy reports show per-volume detail,
// while the restricted plan sends only aggregate numbers to the report.
type HealthSample struct {
	DiskOK, MemoryOK, LoadOK bool
	DiskPercent              int
	Mount                    string
	Disks                    []string
	MemoryPercent            float64
	MemoryDescription        string
	Load                     float64
	Processors               int
}

func MeasureHealth(section string, nproc int) HealthSample {
	df, rest, _ := strings.Cut(section, "---MEM---")
	mem, load, _ := strings.Cut(rest, "---LOAD---")
	s := HealthSample{Processors: nproc}
	s.DiskOK, s.DiskPercent, s.Mount, s.Disks = parseDiskHealth(strings.TrimPrefix(df, "---DF---"))
	s.MemoryOK, s.MemoryPercent, s.MemoryDescription = parseMemoryHealth(mem)
	s.LoadOK, s.Load = parseLoadHealth(load)
	s.LoadOK = s.LoadOK && nproc > 0
	return s
}

func (s HealthSample) Complete() bool {
	return s.DiskOK && s.MemoryOK && s.LoadOK
}

func (s HealthSample) Severity(opts HealthOptions) string {
	switch {
	case s.DiskOK && s.DiskPercent >= opts.DiskHighPercent, s.MemoryOK && s.MemoryPercent >= float64(opts.MemHighPercent):
		return "high"
	case s.DiskOK && s.DiskPercent >= opts.DiskMediumPercent, s.MemoryOK && s.MemoryPercent >= float64(opts.MemMediumPercent), s.LoadOK && s.Load > float64(s.Processors)*2:
		return "medium"
	case !s.Complete():
		return "info"
	default:
		return "pass"
	}
}

func parseDiskHealth(dfSection string) (measured bool, maxPct int, maxMount string, entries []string) {
	for _, rawLine := range strings.Split(dfSection, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || line == "DF_UNAVAILABLE" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 6 || strings.EqualFold(fields[0], "Filesystem") {
			continue
		}

		var fsType, blocksField, usedField, availField, capField, mountPoint string
		if len(fields) >= 7 && strings.HasSuffix(fields[5], "%") {
			fsType = strings.ToLower(fields[1])
			blocksField, usedField, availField = fields[2], fields[3], fields[4]
			capField = fields[5]
			mountPoint = strings.Join(fields[6:], " ")
		} else if strings.HasSuffix(fields[4], "%") {
			blocksField, usedField, availField = fields[1], fields[2], fields[3]
			capField = fields[4]
			mountPoint = strings.Join(fields[5:], " ")
		} else {
			continue
		}
		if mountPoint == "" || isVirtualFilesystem(fields[0], fsType, mountPoint) {
			continue
		}
		if !isNonNegativeDigitField(blocksField) || !isNonNegativeDigitField(usedField) || !isNonNegativeDigitField(availField) {
			continue
		}
		pct, ok := parsePercentField(capField)
		if !ok {
			continue
		}
		measured = true
		entries = append(entries, fmt.Sprintf("%s (%s): %d%%", mountPoint, fields[0], pct))
		if pct >= maxPct {
			maxPct = pct
			maxMount = mountPoint
		}
	}
	return measured, maxPct, maxMount, entries
}

func isNonNegativeDigitField(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	_, err := strconv.ParseUint(s, 10, 64)
	return err == nil
}

func parsePercentField(s string) (int, bool) {
	if !strings.HasSuffix(s, "%") {
		return 0, false
	}
	digits := strings.TrimSuffix(s, "%")
	if digits == "" {
		return 0, false
	}
	for _, r := range digits {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	pct, err := strconv.Atoi(digits)
	if err != nil || pct < 0 || pct > 100 {
		return 0, false
	}
	return pct, true
}

func parseFiniteFloatField(s string) (float64, bool) {
	v, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func parseMemoryHealth(memSection string) (measured bool, pct float64, desc string) {
	for _, rawLine := range strings.Split(memSection, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || line == "MEM_UNAVAILABLE" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 3 || !strings.HasPrefix(fields[0], "Mem:") {
			continue
		}
		total, okTotal := parseFiniteFloatField(fields[1])
		used, okUsed := parseFiniteFloatField(fields[2])
		if !okTotal || !okUsed || total <= 0 || used < 0 || used > total {
			continue
		}

		var value float64
		var lineDesc string
		if len(fields) >= 7 {
			avail, okAvail := parseFiniteFloatField(fields[6])
			if !okAvail || avail < 0 || avail > total {
				continue
			}
			value = ((total - avail) / total) * 100
			lineDesc = fmt.Sprintf("内存已用 %.1f%% (可用 %.0f/%.0f MiB)", value, avail, total)
		} else {
			value = (used / total) * 100
			lineDesc = fmt.Sprintf("内存已用 %.1f%% (%.0f/%.0f MiB)", value, used, total)
		}
		if math.IsNaN(value) || math.IsInf(value, 0) || value < 0 || value > 100 {
			continue
		}
		return true, value, lineDesc
	}
	return false, 0, ""
}

func parseLoadHealth(loadSection string) (measured bool, load1m float64) {
	for _, rawLine := range strings.Split(loadSection, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || line == "LOAD_UNAVAILABLE" {
			continue
		}
		lower := strings.ToLower(line)
		if idx := strings.Index(lower, "load average"); idx >= 0 {
			rest := line[idx:]
			if colon := strings.Index(rest, ":"); colon >= 0 {
				rest = strings.TrimSpace(rest[colon+1:])
				token := rest
				if comma := strings.IndexAny(rest, ", "); comma >= 0 {
					token = rest[:comma]
				}
				if v, ok := parseLoadValue(token); ok {
					return true, v
				}
			}
			continue
		}
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		if v, ok := parseLoadValue(fields[0]); ok {
			return true, v
		}
	}
	return false, 0
}

func parseLoadValue(token string) (float64, bool) {
	token = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(token), ","))
	if token == "" {
		return 0, false
	}
	v, ok := parseFiniteFloatField(token)
	if !ok || v < 0 || v > maxAuditLoadValue {
		return 0, false
	}
	return v, true
}

func isVirtualFilesystem(source, fsType, mountPoint string) bool {
	virtualTypes := map[string]bool{
		"tmpfs": true, "devtmpfs": true, "overlay": true, "squashfs": true,
		"udev": true, "efivarfs": true, "proc": true, "sysfs": true,
		"cgroup": true, "cgroup2": true, "9p": true, "fuse.lxcfs": true,
	}
	if virtualTypes[fsType] || virtualTypes[strings.ToLower(source)] {
		return true
	}
	for _, prefix := range []string{"/snap/", "/run/", "/dev", "/sys", "/proc"} {
		if mountPoint == strings.TrimSuffix(prefix, "/") || strings.HasPrefix(mountPoint, prefix) {
			return true
		}
	}
	return false
}
