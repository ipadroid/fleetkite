package securityaudit

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	maxAuditUpdateCount = 1000000
	maxAuditLoadValue   = 1000000.0
)

var updateNotifSecurityPattern = regexp.MustCompile(`(?i)(\d+)\s+(?:of\s+these\s+updates\s+(?:are|is)|updates?\s+(?:are|is))\s+(?:(?:a|the)\s+)?(?:standard\s+)?security(?:\s+updates?)?`)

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

func parseUpdateCount(raw string) (int, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0, false
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 || n > maxAuditUpdateCount {
		return 0, false
	}
	return n, true
}

func updateNotifierSource(section string) bool {
	for _, rawLine := range strings.Split(section, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "SOURCE=update-notifier" {
			return true
		}
	}
	return false
}

func containsUnavailableLine(section string) bool {
	for _, rawLine := range strings.Split(section, "\n") {
		if strings.TrimSpace(rawLine) == "UNAVAILABLE" {
			return true
		}
	}
	return false
}

func hasUnrecognizedSecurityLine(text string) bool {
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.ToLower(strings.TrimSpace(rawLine))
		if strings.Contains(line, "security") {
			return true
		}
	}
	return false
}
