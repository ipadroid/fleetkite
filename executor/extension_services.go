package executor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/extension"
	"github.com/ipadroid/fleetkite/pkg/util"
	"golang.org/x/crypto/ssh"
)

func (h *extensionHost) EnsureService(ctx context.Context, req extension.ServiceRequest) (extension.OperationOutcome, error) {
	var empty extension.OperationOutcome
	if !systemdUnit.MatchString(req.Unit) || !slices.Contains(h.resources.ServiceUnits[req.Unit], req.Action) {
		return empty, fmt.Errorf("service unit and action are not approved")
	}
	if err := h.countCapabilityCall(); err != nil {
		return empty, err
	}
	current, err := h.ServiceStatus(ctx, req.Unit)
	if err != nil {
		return empty, err
	}
	if !current.Exists {
		return empty, fmt.Errorf("approved systemd unit was not found")
	}
	var changed bool
	switch req.Action {
	case "start":
		changed = current.ActiveState != "active"
	case "stop":
		changed = current.ActiveState != "inactive" && current.ActiveState != "failed"
	case "enable":
		changed = current.UnitFileState != "enabled"
	case "disable":
		changed = current.UnitFileState == "enabled" || current.UnitFileState == "enabled-runtime"
	case "restart", "reload":
		changed = true
	default:
		return empty, fmt.Errorf("unsupported service action")
	}
	if changed && !h.check {
		command := "/usr/bin/systemctl --no-ask-password " + req.Action + " -- " + util.ShellEscape(req.Unit)
		if _, err := h.runRemote(ctx, command, true, true); err != nil {
			return empty, err
		}
	}
	return h.recordChange("service.ensure", changed), nil
}

func (h *extensionHost) QueryPackage(ctx context.Context, name string) (extension.PackageStatus, error) {
	if !slices.Contains(h.resources.Packages, name) {
		return extension.PackageStatus{}, fmt.Errorf("repository package is not approved")
	}
	if err := h.countCapabilityCall(); err != nil {
		return extension.PackageStatus{}, err
	}
	state, _, err := h.packageState(ctx, name)
	return state, err
}

func (h *extensionHost) EnsurePackage(ctx context.Context, name string) (extension.OperationOutcome, error) {
	var empty extension.OperationOutcome
	if !slices.Contains(h.resources.Packages, name) {
		return empty, fmt.Errorf("repository package is not approved")
	}
	if err := h.countCapabilityCall(); err != nil {
		return empty, err
	}
	current, manager, err := h.packageState(ctx, name)
	if err != nil {
		return empty, err
	}
	if !current.Installed && !h.check {
		command := "LC_ALL=C " + manager + " -y install-n -- " + util.ShellEscape(name)
		if manager == "/usr/bin/apt-get" {
			version, err := h.aptCandidate(ctx, name)
			if err != nil {
				return empty, err
			}
			command = "DEBIAN_FRONTEND=noninteractive LC_ALL=C /usr/bin/apt-get -y install -- " + util.ShellEscape(name+"="+version)
		}
		if _, err := h.runRemote(ctx, command, true, true); err != nil {
			return empty, err
		}
	}
	return h.recordChange("pkg.ensure", !current.Installed), nil
}

func (h *extensionHost) packageState(ctx context.Context, name string) (extension.PackageStatus, string, error) {
	var empty extension.PackageStatus
	facts, err := h.Facts(ctx)
	if err != nil {
		return empty, "", err
	}
	escaped := util.ShellEscape(name)
	switch facts.OSID {
	case "ubuntu", "debian":
		out, err := h.query(ctx, "LC_ALL=C /usr/bin/dpkg-query -W -f='${Status}\t${Version}\n' -- "+escaped, false)
		var exit *ssh.ExitError
		if errors.As(err, &exit) && exit.ExitStatus() == 1 && strings.Contains(err.Error(), "no packages found matching") {
			return empty, "/usr/bin/apt-get", nil
		}
		if err != nil {
			return empty, "", err
		}
		state, version, ok := strings.Cut(strings.TrimSpace(out), "\t")
		if ok && strings.HasSuffix(state, " ok installed") {
			return extension.PackageStatus{Installed: true, Version: version}, "/usr/bin/apt-get", nil
		}
		if strings.HasSuffix(state, " config-files") || strings.HasSuffix(state, " not-installed") {
			return empty, "/usr/bin/apt-get", nil
		}
		return empty, "", fmt.Errorf("package database gives an unexpected package state")
	case "rocky", "almalinux", "rhel", "fedora", "centos":
		manager, err := h.query(ctx, "if [ -x /usr/bin/dnf ]; then printf /usr/bin/dnf; elif [ -x /usr/bin/yum ]; then printf /usr/bin/yum; else exit 44; fi", false)
		if err != nil {
			return empty, "", err
		}
		if manager != "/usr/bin/dnf" && manager != "/usr/bin/yum" {
			return empty, "", fmt.Errorf("unexpected RPM package manager")
		}
		out, err := h.query(ctx, "LC_ALL=C /usr/bin/rpm -q --qf '%{VERSION}-%{RELEASE}\\n' -- "+escaped, false)
		var exit *ssh.ExitError
		if errors.As(err, &exit) && exit.ExitStatus() == 1 && strings.TrimSpace(out) == "package "+name+" is not installed" {
			return empty, manager, nil
		}
		if err != nil {
			return empty, "", err
		}
		return extension.PackageStatus{Installed: true, Version: strings.TrimSpace(out)}, manager, nil
	default:
		return empty, "", fmt.Errorf("%w: no package backend for target system", extension.ErrUnsupported)
	}
}

// Resolve the exact package and candidate before invoking apt-get. Passing a
// version-qualified operand avoids interpreting an unmatched name as a pattern.
func (h *extensionHost) aptCandidate(ctx context.Context, name string) (string, error) {
	out, err := h.query(ctx, "LC_ALL=C /usr/bin/apt-cache policy -- "+util.ShellEscape(name), false)
	if err != nil {
		return "", err
	}
	heading, policy, _ := strings.Cut(out, "\n")
	if heading != name+":" {
		return "", fmt.Errorf("no exact approved package in the APT cache")
	}
	for _, line := range strings.Split(policy, "\n") {
		version, found := strings.CutPrefix(strings.TrimSpace(line), "Candidate: ")
		if found && version != "(none)" && version != "" && !strings.ContainsAny(version, " \t\r\n") {
			return version, nil
		}
	}
	return "", fmt.Errorf("no candidate version for approved package")
}
