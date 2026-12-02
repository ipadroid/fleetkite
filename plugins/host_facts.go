package plugins

import (
	"encoding/json"
	"errors"
	"strconv"
	"strings"
)

// HostFacts contains the configuration visible to the Linux SSH account.
type HostFacts struct {
	OS           string        `json:"os"`
	Hostname     string        `json:"hostname"`
	Architecture string        `json:"architecture"`
	Kernel       string        `json:"kernel"`
	CPUModel     string        `json:"cpu_model"`
	LogicalCPUs  int           `json:"logical_cpus"`
	MemoryMiB    int64         `json:"memory_mib"`
	Disks        []HostDisk    `json:"disks"`
	Mounts       []HostMount   `json:"mounts"`
	Interfaces   []HostNetwork `json:"interfaces"`
}

type HostDisk struct {
	Name      string `json:"name"`
	SizeBytes int64  `json:"size_bytes"`
	Type      string `json:"type"`
}

type HostMount struct {
	Device  string `json:"device"`
	Path    string `json:"path"`
	SizeMiB int64  `json:"size_mib"`
	FreeMiB int64  `json:"free_mib"`
}

type HostNetwork struct {
	Name  string `json:"name"`
	MAC   string `json:"mac"`
	State string `json:"state"`
}

const hostNetworksCommand = `for d in /sys/class/net/*; do
  [ -r "$d/address" ] || continue
  IFS= read -r mac < "$d/address"
  state=
  if [ -r "$d/operstate" ]; then IFS= read -r state < "$d/operstate"; fi
  printf '%s\t%s\t%s\n' "${d##*/}" "$mac" "$state"
done`

// CollectHostFacts reuses setup's parsers and augments them with disks and interfaces.
func CollectHostFacts(run func(string) (string, error)) (HostFacts, error) {
	values := collectSetupFacts(run)
	facts := HostFacts{}
	facts.OS, _ = values["pretty_name"].(string)
	if facts.OS == "" {
		facts.OS, _ = values["name"].(string)
		if facts.OS == "" {
			facts.OS, _ = values["id"].(string)
		}
		if version, ok := values["version_id"].(string); ok {
			facts.OS = strings.TrimSpace(facts.OS + " " + version)
		}
	}
	facts.Hostname, _ = values["hostname"].(string)
	facts.Architecture, _ = values["architecture"].(string)
	facts.Kernel, _ = values["kernel"].(string)
	facts.LogicalCPUs, _ = values["processor_vcpus"].(int)
	facts.MemoryMiB, _ = values["memtotal_mb"].(int64)
	if processors, ok := values["processor"].([]string); ok && len(processors) > 0 {
		facts.CPUModel = processors[0]
	}
	if facts.OS == "" && facts.Kernel == "" && facts.Architecture == "" {
		return HostFacts{}, errors.New("SSH connected but no operating system facts were collected")
	}
	if mounts, ok := values["mounts"].([]map[string]interface{}); ok {
		for _, mount := range mounts {
			device, _ := mount["device"].(string)
			path, _ := mount["mount"].(string)
			size, _ := mount["size_total"].(int64)
			free, _ := mount["size_available"].(int64)
			facts.Mounts = append(facts.Mounts, HostMount{Device: device, Path: path, SizeMiB: size, FreeMiB: free})
		}
	}
	if output, err := run("lsblk --json --bytes --nodeps --output NAME,SIZE,TYPE"); err == nil {
		facts.Disks = parseHostDisks(output)
	}
	if output, err := run(hostNetworksCommand); err == nil {
		for _, line := range strings.Split(output, "\n") {
			name, rest, ok := strings.Cut(line, "\t")
			mac, state, hasState := strings.Cut(rest, "\t")
			if ok && hasState && name != "" {
				facts.Interfaces = append(facts.Interfaces, HostNetwork{Name: name, MAC: mac, State: state})
			}
		}
	}
	return facts, nil
}

func parseHostDisks(output string) []HostDisk {
	var data struct {
		Devices []struct {
			Name string      `json:"name"`
			Size json.Number `json:"size"`
			Type string      `json:"type"`
		} `json:"blockdevices"`
	}
	if json.Unmarshal([]byte(output), &data) != nil {
		return nil
	}
	var disks []HostDisk
	for _, device := range data.Devices {
		size, _ := strconv.ParseInt(string(device.Size), 10, 64)
		if device.Name != "" && size > 0 && device.Type != "loop" && device.Type != "rom" {
			disks = append(disks, HostDisk{Name: device.Name, SizeBytes: size, Type: device.Type})
		}
	}
	return disks
}
