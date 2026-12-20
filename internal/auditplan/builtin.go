package auditplan

import (
	"errors"
	"fmt"
	"slices"
)

// BuiltinOptions contains validated inputs. Check is a closed selector for a
// fixed collector, never a command. Zero optional values use policy defaults.
type BuiltinOptions struct {
	Production                         ProductionOptions
	Check                              string
	Health                             HealthOptions
	SSHMedium, SSHHigh, CPU, PortCount int
	AllowedPorts                       []int
}

func parseBuiltin(args map[string]any) (BuiltinOptions, error) {
	var o BuiltinOptions
	o.Check, _ = args["check"].(string)
	fields := map[string]*int{}
	switch o.Check {
	case "system_health":
		var err error
		o.Health, err = ParseHealthOptions(args)
		return o, err
	case "ssh_bruteforce":
		o.SSHMedium, o.SSHHigh = 20, 200
		fields["ssh_bruteforce_medium"], fields["ssh_bruteforce_high"] = &o.SSHMedium, &o.SSHHigh
	case "exposed_ports":
		fields["exposed_ports_medium_count"] = &o.PortCount
	case "persistence_check":
		fields["high_cpu_percent"] = &o.CPU
	case "ssh_config", "firewall_fail2ban", "privileged_accounts", "pending_updates",
		"file_permissions", "account_policy", "os_lifecycle", "time_sync", "mandatory_access", "audit_logging", "filesystem_health", "reboot_required":
	default:
		return o, errors.New("unsupported audit_check check")
	}
	for k, v := range args {
		if k == "check" {
			continue
		}
		if k == "allowed_ports" && o.Check == "exposed_ports" {
			ports, ok := v.([]any)
			if !ok {
				return o, errors.New("allowed_ports requires a list")
			}
			seen := map[int]bool{}
			for _, p := range ports {
				n, ok := p.(int)
				if !ok || n < 1 || n > 65535 {
					return o, errors.New("allowed_ports requires integers from 1 to 65535")
				}
				if !seen[n] {
					seen[n] = true
					o.AllowedPorts = append(o.AllowedPorts, n)
				}
				if len(seen) > 128 {
					return o, errors.New("allowed_ports allows at most 128 distinct ports")
				}
			}
			slices.Sort(o.AllowedPorts)
			continue
		}
		dst := fields[k]
		if dst == nil {
			return o, errors.New("unsupported argument for audit_check")
		}
		n, ok := v.(int)
		if !ok || n < 1 || int64(n) > 9007199254740991 || k == "high_cpu_percent" && n > 100 {
			return o, fmt.Errorf("invalid positive integer for %s", k)
		}
		*dst = n
	}
	if o.SSHMedium > 0 && o.SSHHigh <= o.SSHMedium {
		return o, errors.New("ssh_bruteforce_high must exceed ssh_bruteforce_medium")
	}
	return o, nil
}
