package securityaudit

import (
	"regexp"
	"strconv"
	"strings"
)

const maxAuditUpdateCount = 1000000

var updateNotifSecurityPattern = regexp.MustCompile(`(?i)(\d+)\s+(?:of\s+these\s+updates\s+(?:are|is)|updates?\s+(?:are|is))\s+(?:(?:a|the)\s+)?(?:standard\s+)?security(?:\s+updates?)?`)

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
