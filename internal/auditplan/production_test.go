package auditplan

import (
	"strings"
	"testing"
)

const prodDoc = "plays:\n- hosts: all\n  gather_facts: false\n  tasks:\n"

func productionTask(args, meta string) string {
	return "  - name: Scoped\n    type: audit_check\n    args: {check: " + args + "}\n    audit: {id: " + meta + "}\n"
}

func TestProductionScope(t *testing.T) {
	for _, args := range []string{
		"certificate_expiry, target: /etc/ssl/app.pem, limit: 3650",
		"container_policy, target: 'podman:worker'",
		"critical_services, target: db@prod.service, expected: active",
		"backup_freshness, target: '/srv/daily backup', limit: 87600",
		"kernel_policy, target: kernel.kptr_restrict, expected: '2'",
		"startup_drift", "log_anomalies, target: app.service, limit: 1440",
		"ssh_authorization_drift, target: /home/ops/.ssh/authorized_keys, expected: '" + strings.Repeat("a", 64) + "'",
	} {
		id, _, _ := strings.Cut(args, ",")
		if _, err := Parse(prodDoc + productionTask(id, "empty, enabled: false")); err != nil {
			t.Fatal(id, err)
		}
		single := prodDoc + productionTask(args, "one, enabled: true")
		if _, err := Parse(single); err != nil {
			t.Fatal(args, err)
		}
		if _, err := Parse(single + productionTask(args, "two, enabled: true")); err == nil {
			t.Fatal("duplicate accepted", args)
		}
		if _, err := Parse(prodDoc + productionTask(args, "implicit")); err == nil {
			t.Fatal("implicit read", args)
		}
	}
	for _, args := range []string{
		"certificate_expiry, target: /proc/secret.pem", "certificate_expiry, target: /etc/secret.key",
		"container_policy, target: 'docker:-secret'", "backup_freshness, target: /", "backup_freshness, target: /var/../secret",
		"critical_services, target: secret.service", "critical_services, target: '*.service', expected: active",
		"startup_drift, target: secret", "startup_drift, expected: secret",
		"kernel_policy, target: net.ipv4.ip_forward, expected: '2'", "kernel_policy, target: kernel.secret, expected: '0'",
		"kernel_policy, target: fs.protected_symlinks, expected: 1",
		"log_anomalies, target: app.service, limit: 1441", "log_anomalies, target: sshd@1.service", "log_anomalies, target: openssh-server.service",
		"ssh_authorization_drift, target: /etc/secret", "backup_freshness, target: /tmp, limit: '1'", "startup_drift, command: secret",
	} {
		if _, err := Parse(prodDoc + productionTask(args, "x, enabled: true")); err == nil || strings.Contains(err.Error(), "secret") {
			t.Fatal(args, err)
		}
	}
}
