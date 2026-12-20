package auditplan

import (
	"errors"
	"path"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Production checks are host-owned, explicitly scoped reads, never plugin
// capabilities. Neither the target nor the baseline belongs in report text.
type ProductionOptions struct {
	Target, Expected string
	Limit            int
}

func IsProductionCheck(id string) bool {
	switch id {
	case "certificate_expiry", "container_policy", "critical_services", "backup_freshness",
		"kernel_policy", "startup_drift", "log_anomalies", "ssh_authorization_drift":
		return true
	}
	return false
}

var (
	serviceUnit    = regexp.MustCompile(`^[A-Za-z0-9][a-zA-Z0-9_.@:-]*\.service$`)
	containerName  = regexp.MustCompile(`^(docker|podman):[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	baselineDigest = regexp.MustCompile(`^[a-f0-9]{64}$`)
)

func ValidProductionTarget(id, s string) bool {
	if utf8.RuneCountInString(s) > 512 || s == "" || strings.TrimSpace(s) != s || strings.IndexFunc(s, unicode.IsControl) >= 0 {
		return false
	}
	switch id {
	case "critical_services", "log_anomalies":
		if len(s) > 255 || !serviceUnit.MatchString(s) || strings.Contains(s, "..") || strings.HasSuffix(s, "@.service") {
			return false
		}
		name, _, _ := strings.Cut(strings.ToLower(strings.TrimSuffix(s, ".service")), "@")
		return id != "log_anomalies" || (name != "ssh" && name != "sshd" && name != "openssh-server")
	case "container_policy":
		return len(s) <= 255 && containerName.MatchString(s)
	case "kernel_policy":
		switch s {
		case "kernel.randomize_va_space", "kernel.kptr_restrict", "net.ipv4.ip_forward", "fs.protected_symlinks", "fs.protected_hardlinks":
			return true
		}
	case "certificate_expiry", "backup_freshness", "ssh_authorization_drift":
		if !path.IsAbs(s) || path.Clean(s) != s || s == "/" {
			return false
		}
		switch strings.Split(s, "/")[1] {
		case "proc", "dev", "sys":
			return false
		}
		if id == "certificate_expiry" {
			ext := strings.ToLower(path.Ext(s))
			return ext == ".pem" || ext == ".crt"
		}
		return id != "ssh_authorization_drift" || path.Base(s) == "authorized_keys"
	}
	return false
}

func parseProduction(id string, args map[string]any, enabled bool) (ProductionOptions, error) {
	var p ProductionOptions
	maxLimit := 0
	switch id {
	case "certificate_expiry":
		p.Limit, maxLimit = 30, 3650
	case "backup_freshness":
		p.Limit, maxLimit = 24, 87600
	case "log_anomalies":
		p.Limit, maxLimit = 60, 1440
	}
	for k := range args {
		switch k {
		case "check", "target", "expected", "limit":
		default:
			return p, errors.New("unsupported production check argument")
		}
	}
	if v, ok := args["limit"]; ok {
		n, ok := v.(int)
		if !ok || n < 1 || n > maxLimit {
			return p, errors.New("invalid production check limit")
		}
		p.Limit = n
	}
	if v, ok := args["target"]; ok {
		p.Target, _ = v.(string)
		if !ValidProductionTarget(id, p.Target) {
			return p, errors.New("invalid production check target")
		}
	} else if enabled && id != "startup_drift" {
		return p, errors.New("enabled production check requires target")
	}
	if v, ok := args["expected"]; ok {
		p.Expected, _ = v.(string)
		valid := false
		switch id {
		case "startup_drift", "ssh_authorization_drift":
			valid = baselineDigest.MatchString(p.Expected)
		case "critical_services":
			valid = p.Expected == "active" || p.Expected == "inactive"
		case "kernel_policy":
			valid = p.Expected == "0" || p.Expected == "1" || p.Expected == "2" && (p.Target == "kernel.randomize_va_space" || p.Target == "kernel.kptr_restrict")
		}
		if !valid {
			return p, errors.New("invalid production check expected value")
		}
	} else if enabled && (id == "critical_services" || id == "kernel_policy") {
		return p, errors.New("enabled production check requires expected")
	}
	return p, nil
}
