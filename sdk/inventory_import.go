package sdk

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/ipadroid/fleetkite/sdk/store"
	"gopkg.in/yaml.v3"
)

const maxInventoryImportBytes = 2 << 20 // 2 MiB 离线清单大小上限

// InventoryImportFormat 标识离线主机清单文件格式。
type InventoryImportFormat string

const (
	InventoryFormatAuto        InventoryImportFormat = "auto"
	InventoryFormatAnsibleYAML InventoryImportFormat = "ansible_yaml"
	InventoryFormatAnsibleINI  InventoryImportFormat = "ansible_ini"
	InventoryFormatSSHConfig   InventoryImportFormat = "ssh_config"
)

// InventoryImportIssue 描述解析过程中识别的受影响条目、安全提示或警告。
type InventoryImportIssue struct {
	Severity string `json:"severity"` // "error" | "warning"
	Scope    string `json:"scope"`    // "file" | "group" | "host"
	Target   string `json:"target"`
	Line     int    `json:"line,omitempty"`
	Code     string `json:"code"`
	Message  string `json:"message"`
}

// InventoryImportGroupPreview 描述预览阶段的分组及 children 继承展开结果。
type InventoryImportGroupPreview struct {
	Name           string   `json:"name"`
	HostCount      int      `json:"host_count"`
	DirectHosts    []string `json:"direct_hosts"`
	InheritedHosts []string `json:"inherited_hosts"`
	Children       []string `json:"children"`
	Parents        []string `json:"parents"`
	AlreadyExists  bool     `json:"already_exists"`
	HasVars        bool     `json:"has_vars"`
	Vars           string   `json:"vars,omitempty"`
}

// InventoryImportHostPreview 描述预览阶段的单条主机及其处理状态。
type InventoryImportHostPreview struct {
	EntryKey        string   `json:"entry_key"`
	Alias           string   `json:"alias"`
	IP              string   `json:"ip"`
	Port            int      `json:"port"`
	EffectivePort   int      `json:"effective_port"`
	User            string   `json:"user"`
	KeyPath         string   `json:"key_path"`
	AuthMode        string   `json:"auth_mode"`
	Groups          []string `json:"groups"`
	Status          string   `json:"status"` // "new" | "duplicate" | "blocked"
	Reason          string   `json:"reason,omitempty"`
	IssueCode       string   `json:"issue_code,omitempty"`
	Line            int      `json:"line,omitempty"`
	PasswordIgnored bool     `json:"password_ignored,omitempty"`
}

// InventoryImportSummary 汇总预览计数。
type InventoryImportSummary struct {
	TotalEntries   int `json:"total_entries"`
	Importable     int `json:"importable"`
	Duplicates     int `json:"duplicates"`
	Blocked        int `json:"blocked"`
	GroupsTotal    int `json:"groups_total"`
	GroupsNew      int `json:"groups_new"`
	GroupsExisting int `json:"groups_existing"`
	Warnings       int `json:"warnings"`
}

// InventoryImportPreview 表示一次只读文件解析后的预览快照。
type InventoryImportPreview struct {
	SourcePath string                        `json:"source_path"`
	SourceName string                        `json:"source_name"`
	SourceHash string                        `json:"source_hash"`
	Format     InventoryImportFormat         `json:"format"`
	Summary    InventoryImportSummary        `json:"summary"`
	Groups     []InventoryImportGroupPreview `json:"groups"`
	Hosts      []InventoryImportHostPreview  `json:"hosts"`
	Issues     []InventoryImportIssue        `json:"issues"`
}

// InventoryImportConfirmRequest 表示用户明确确认后发起的导入提交请求。
type InventoryImportConfirmRequest struct {
	SourcePath   string                `json:"source_path"`
	SourceHash   string                `json:"source_hash"`
	Format       InventoryImportFormat `json:"format,omitempty"`
	SelectedKeys []string              `json:"selected_keys,omitempty"`
	HasSelection bool                  `json:"has_selection,omitempty"`
}

// InventoryImportResult 返回确认导入持久化后的统计与提示。
type InventoryImportResult struct {
	AddedHosts        int                    `json:"added_hosts"`
	SkippedDuplicates int                    `json:"skipped_duplicates"`
	BlockedEntries    int                    `json:"blocked_entries"`
	CreatedGroups     int                    `json:"created_groups"`
	ReusedGroups      int                    `json:"reused_groups"`
	CreatedGroupNames []string               `json:"created_group_names,omitempty"`
	Issues            []InventoryImportIssue `json:"issues,omitempty"`
}

var ansiblePasswordKeys = map[string]bool{
	"ansible_password":        true,
	"ansible_ssh_pass":        true,
	"ansible_become_pass":     true,
	"ansible_become_password": true,
	"password":                true,
	"root_password":           true,
	"become_password":         true,
}

var ansibleBlockingConnKeys = map[string]bool{
	"ansible_ssh_common_args": true,
	"ansible_ssh_extra_args":  true,
	"ansible_ssh_args":        true,
	"ansible_sftp_extra_args": true,
	"ansible_scp_extra_args":  true,
	"ansible_proxy_command":   true,
	"proxy_command":           true,
	"proxy_jump":              true,
	"ansible_ssh_jump":        true,
}

// PreviewInventoryImportFile 只读加载并解析指定清单文件，绝不写入数据库、执行脚本或连接主机。
func (m *InventoryManager) PreviewInventoryImportFile(ctx context.Context, filename string, format InventoryImportFormat) (*InventoryImportPreview, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, sourceHash, err := readStaticInventoryFile(filename)
	if err != nil {
		return nil, err
	}
	snapshot, err := m.store.SnapshotInventoryImportState(ctx)
	if err != nil {
		return nil, err
	}
	return buildInventoryImportPreview(filename, data, sourceHash, format, snapshot)
}

// ConfirmInventoryImport 校验源文件未被篡改后，在单事务中按最新库状态去重并持久化选定条目。
func (m *InventoryManager) ConfirmInventoryImport(ctx context.Context, req InventoryImportConfirmRequest) (InventoryImportResult, error) {
	var result InventoryImportResult
	if strings.TrimSpace(req.SourcePath) == "" || strings.TrimSpace(req.SourceHash) == "" {
		return result, fmt.Errorf("missing inventory source file or verification hash")
	}
	data, currentHash, err := readStaticInventoryFile(req.SourcePath)
	if err != nil {
		return result, err
	}
	if !strings.EqualFold(currentHash, strings.TrimSpace(req.SourceHash)) {
		return result, fmt.Errorf("inventory file changed after preview; reload preview before importing")
	}

	snapshot, err := m.store.SnapshotInventoryImportState(ctx)
	if err != nil {
		return result, err
	}
	preview, err := buildInventoryImportPreview(req.SourcePath, data, currentHash, req.Format, snapshot)
	if err != nil {
		return result, err
	}

	var selectedSet map[string]bool
	if req.HasSelection || len(req.SelectedKeys) > 0 {
		selectedSet = make(map[string]bool, len(req.SelectedKeys))
		for _, k := range req.SelectedKeys {
			selectedSet[k] = true
		}
		if len(selectedSet) == 0 {
			return result, fmt.Errorf("select at least one importable host")
		}
	}

	var hostSpecs []store.InventoryImportHostSpec
	usedGroups := make(map[string]bool)
	for _, h := range preview.Hosts {
		selected := selectedSet == nil || selectedSet[h.EntryKey]
		delete(selectedSet, h.EntryKey)
		if selectedSet != nil && selected && h.Status == "blocked" {
			return result, fmt.Errorf("cannot import blocked entry %q: %s", h.Alias, h.Reason)
		}
		if h.Status != "new" {
			if h.Status == "blocked" {
				result.BlockedEntries++
			}
			continue
		}
		if !selected {
			continue
		}
		hostSpecs = append(hostSpecs, store.InventoryImportHostSpec{
			Name:       h.Alias,
			IP:         h.IP,
			Port:       h.Port,
			User:       h.User,
			KeyPath:    h.KeyPath,
			AuthMode:   h.AuthMode,
			GroupNames: slices.Clone(h.Groups),
		})
		for _, g := range h.Groups {
			usedGroups[g] = true
		}
	}
	if len(selectedSet) != 0 {
		return result, fmt.Errorf("inventory selection no longer matches the preview; reload it before importing")
	}

	if len(hostSpecs) == 0 {
		result.SkippedDuplicates = preview.Summary.Duplicates
		result.Issues = preview.Issues
		return result, nil
	}

	var groupSpecs []store.InventoryImportGroupSpec
	for _, g := range preview.Groups {
		if !usedGroups[g.Name] {
			continue
		}
		groupSpecs = append(groupSpecs, store.InventoryImportGroupSpec{
			Name: g.Name,
			Vars: g.Vars,
		})
	}

	commitRes, err := m.store.ImportInventoryAssets(ctx, groupSpecs, hostSpecs)
	if err != nil {
		return result, err
	}
	result.AddedHosts = commitRes.AddedHosts
	// 汇总预览期已识别的重复项与提交期并发新增导致的重复项
	result.SkippedDuplicates = preview.Summary.Duplicates + commitRes.SkippedDuplicates
	result.BlockedEntries = preview.Summary.Blocked
	result.CreatedGroups = commitRes.CreatedGroups
	result.ReusedGroups = commitRes.ReusedGroups
	result.CreatedGroupNames = commitRes.CreatedGroupNames
	result.Issues = preview.Issues
	return result, nil
}

func readStaticInventoryFile(filename string) ([]byte, string, error) {
	filename = strings.TrimSpace(filename)
	if filename == "" {
		return nil, "", fmt.Errorf("select an inventory file")
	}
	info, err := os.Stat(filename)
	if err != nil {
		return nil, "", fmt.Errorf("read inventory file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, "", fmt.Errorf("inventory path must be a regular file")
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, "", fmt.Errorf("open inventory file: %w", err)
	}
	defer file.Close()

	raw, err := io.ReadAll(io.LimitReader(file, maxInventoryImportBytes+1))
	if err != nil {
		return nil, "", fmt.Errorf("read inventory file: %w", err)
	}
	if len(raw) > maxInventoryImportBytes {
		return nil, "", fmt.Errorf("inventory file exceeds the 2 MiB import limit")
	}
	sum := sha256.Sum256(raw)
	hash := hex.EncodeToString(sum[:])

	cleaned := bytes.TrimPrefix(raw, []byte("\xef\xbb\xbf"))
	if bytes.IndexByte(cleaned, 0) >= 0 {
		return nil, "", fmt.Errorf("binary file is not a valid text inventory")
	}
	trimmed := bytes.TrimLeftFunc(cleaned, unicode.IsSpace)
	if bytes.HasPrefix(trimmed, []byte("#!")) {
		return nil, "", fmt.Errorf("executable dynamic inventory scripts (#!) are not supported")
	}
	return cleaned, hash, nil
}

func buildInventoryImportPreview(
	filename string,
	data []byte,
	sourceHash string,
	requestedFormat InventoryImportFormat,
	snapshot store.InventoryImportSnapshot,
) (*InventoryImportPreview, error) {
	format, err := resolveInventoryFormat(filename, data, requestedFormat)
	if err != nil {
		return nil, err
	}

	preview := &InventoryImportPreview{
		SourcePath: filename,
		SourceName: filepath.Base(filename),
		SourceHash: sourceHash,
		Format:     format,
		Groups:     []InventoryImportGroupPreview{},
		Hosts:      []InventoryImportHostPreview{},
		Issues:     []InventoryImportIssue{},
	}

	var parsedHosts []parsedInventoryHost
	var parsedGroups []InventoryImportGroupPreview
	var issues []InventoryImportIssue

	switch format {
	case InventoryFormatAnsibleYAML:
		parsedHosts, parsedGroups, issues, err = parseAnsibleYAMLInventory(data, snapshot)
	case InventoryFormatAnsibleINI:
		parsedHosts, parsedGroups, issues, err = parseAnsibleINIInventory(data, snapshot)
	case InventoryFormatSSHConfig:
		parsedHosts, issues, err = parseSSHConfigInventory(data)
	default:
		return nil, fmt.Errorf("unsupported inventory format %q", format)
	}
	if err != nil {
		return nil, err
	}

	preview.Groups = parsedGroups
	preview.Issues = issues

	seenInFile := make(map[string]string) // endpointKey -> first alias
	preview.Hosts = make([]InventoryImportHostPreview, 0, len(parsedHosts))
	for idx, h := range parsedHosts {
		effPort := store.EffectiveImportPort(h.Port, snapshot.DefaultPort)
		entry := InventoryImportHostPreview{
			EntryKey:        fmt.Sprintf("%d:%s", idx, h.Alias),
			Alias:           h.Alias,
			IP:              h.IP,
			Port:            h.Port,
			EffectivePort:   effPort,
			User:            h.User,
			KeyPath:         h.KeyPath,
			AuthMode:        h.AuthMode,
			Groups:          slices.Clone(h.Groups),
			Line:            h.Line,
			PasswordIgnored: h.PasswordIgnored,
		}
		if entry.Groups == nil {
			entry.Groups = []string{}
		}

		if h.BlockedReason != "" {
			entry.Status = "blocked"
			entry.Reason = h.BlockedReason
			entry.IssueCode = h.BlockedCode
			preview.Hosts = append(preview.Hosts, entry)
			preview.Summary.Blocked++
			continue
		}

		epKey := store.NormalizeEndpointKey(h.IP, h.Port, snapshot.DefaultPort)
		if _, exists := snapshot.ExistingEndpoints[epKey]; exists {
			entry.Status = "duplicate"
			entry.IssueCode = "duplicate_existing"
			entry.Reason = fmt.Sprintf("address %s:%d already exists in inventory", h.IP, effPort)
			preview.Hosts = append(preview.Hosts, entry)
			preview.Summary.Duplicates++
			continue
		}
		if firstAlias, dupInFile := seenInFile[epKey]; dupInFile {
			entry.Status = "duplicate"
			entry.IssueCode = "duplicate_in_file"
			entry.Reason = fmt.Sprintf("duplicate endpoint %s:%d (already defined by %q)", h.IP, effPort, firstAlias)
			preview.Issues = append(preview.Issues, InventoryImportIssue{
				Severity: "warning",
				Scope:    "host",
				Target:   h.Alias,
				Line:     h.Line,
				Code:     "duplicate_in_file",
				Message:  entry.Reason,
			})
			preview.Hosts = append(preview.Hosts, entry)
			preview.Summary.Duplicates++
			continue
		}

		seenInFile[epKey] = h.Alias
		entry.Status = "new"
		preview.Hosts = append(preview.Hosts, entry)
		preview.Summary.Importable++
	}

	preview.Summary.TotalEntries = len(preview.Hosts)
	preview.Summary.GroupsTotal = len(preview.Groups)
	for _, g := range preview.Groups {
		if g.AlreadyExists {
			preview.Summary.GroupsExisting++
		} else {
			preview.Summary.GroupsNew++
		}
	}
	for _, issue := range preview.Issues {
		if issue.Severity == "warning" {
			preview.Summary.Warnings++
		}
	}
	return preview, nil
}

func resolveInventoryFormat(filename string, data []byte, requested InventoryImportFormat) (InventoryImportFormat, error) {
	switch requested {
	case "", InventoryFormatAuto:
	case InventoryFormatAnsibleYAML, InventoryFormatAnsibleINI, InventoryFormatSSHConfig:
		return requested, nil
	default:
		return "", fmt.Errorf("unsupported inventory format %q", requested)
	}

	ext := strings.ToLower(filepath.Ext(filename))
	switch ext {
	case ".yml", ".yaml":
		return InventoryFormatAnsibleYAML, nil
	case ".ini", ".hosts":
		return InventoryFormatAnsibleINI, nil
	case ".json":
		return "", fmt.Errorf("JSON dynamic inventory output is not supported; use static YAML, INI, or OpenSSH config")
	}

	base := strings.ToLower(filepath.Base(filename))
	trimmed := strings.TrimSpace(string(data))
	if strings.HasPrefix(trimmed, "{") || strings.HasPrefix(trimmed, "[") {
		// 仅允许判断是否是动态 JSON 输出，避免把动态脚本输出当作 INI
		var obj map[string]any
		if json.Unmarshal(data, &obj) == nil {
			if _, hasMeta := obj["_meta"]; hasMeta {
				return "", fmt.Errorf("dynamic inventory JSON (_meta) is not supported")
			}
		}
	}

	hasINISection := false
	hasSSHDirective := false
	hasYAMLKey := false

	for _, rawLine := range strings.Split(string(data), "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" || strings.HasPrefix(line, "#") || strings.HasPrefix(line, ";") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			hasINISection = true
			break
		}
		lower := strings.ToLower(line)
		for _, kw := range []string{"host ", "host\t", "match ", "match\t", "include ", "include\t", "hostname ", "identityfile ", "proxycommand ", "proxyjump "} {
			if strings.HasPrefix(lower, kw) {
				hasSSHDirective = true
				break
			}
		}
		if !hasSSHDirective && strings.Contains(line, ":") && !strings.Contains(line, "=") {
			if key, _, ok := strings.Cut(line, ":"); ok && !strings.ContainsAny(strings.TrimSpace(key), " \t") {
				hasYAMLKey = true
			}
		}
	}

	if hasINISection {
		return InventoryFormatAnsibleINI, nil
	}
	if hasSSHDirective || base == "config" || base == "ssh_config" || strings.HasSuffix(base, ".sshconfig") {
		return InventoryFormatSSHConfig, nil
	}
	if hasYAMLKey {
		return InventoryFormatAnsibleYAML, nil
	}
	return InventoryFormatAnsibleINI, nil
}

type parsedInventoryHost struct {
	Alias           string
	IP              string
	Port            int
	User            string
	KeyPath         string
	AuthMode        string
	Groups          []string
	Line            int
	BlockedReason   string
	BlockedCode     string
	PasswordIgnored bool
}

type ansibleGroupModel struct {
	name        string
	children    []string
	directHosts []string
	vars        map[string]any
	blocked     string
	blockedCode string
	line        int
}

type ansibleHostModel struct {
	alias         string
	line          int
	directGroups  []string
	vars          map[string]any
	inlinePort    int
	inlineHost    string
	blockedReason string
	blockedCode   string
}

type ansibleParsedDoc struct {
	groups    map[string]*ansibleGroupModel
	hosts     map[string]*ansibleHostModel
	hostOrder []string
	issues    []InventoryImportIssue
}

func newAnsibleParsedDoc() *ansibleParsedDoc {
	return &ansibleParsedDoc{
		groups: make(map[string]*ansibleGroupModel),
		hosts:  make(map[string]*ansibleHostModel),
	}
}

func (d *ansibleParsedDoc) ensureGroup(name string, line int) *ansibleGroupModel {
	if g, ok := d.groups[name]; ok {
		if g.line == 0 && line > 0 {
			g.line = line
		}
		return g
	}
	g := &ansibleGroupModel{
		name: name,
		vars: make(map[string]any),
		line: line,
	}
	d.groups[name] = g
	return g
}

func (d *ansibleParsedDoc) addHost(alias, groupName string, vars map[string]any, line int, inlineHost string, inlinePort int, blockedReason, blockedCode string) {
	h, exists := d.hosts[alias]
	if !exists {
		h = &ansibleHostModel{
			alias:         alias,
			line:          line,
			vars:          make(map[string]any),
			inlineHost:    inlineHost,
			inlinePort:    inlinePort,
			blockedReason: blockedReason,
			blockedCode:   blockedCode,
		}
		d.hosts[alias] = h
		d.hostOrder = append(d.hostOrder, alias)
	}
	if groupName != "" && !slices.Contains(h.directGroups, groupName) {
		h.directGroups = append(h.directGroups, groupName)
	}
	if groupName != "" && groupName != "all" && groupName != "ungrouped" {
		g := d.ensureGroup(groupName, line)
		if !slices.Contains(g.directHosts, alias) {
			g.directHosts = append(g.directHosts, alias)
		}
	}
	if blockedReason != "" && h.blockedReason == "" {
		h.blockedReason = blockedReason
		h.blockedCode = blockedCode
	}
	if inlineHost != "" {
		if h.inlineHost != "" && h.inlineHost != inlineHost && h.blockedReason == "" {
			h.blockedReason = fmt.Sprintf("conflicting host address definitions for alias %q", alias)
			h.blockedCode = "host_conflict"
		} else if h.inlineHost == "" {
			h.inlineHost = inlineHost
		}
	}
	if inlinePort > 0 {
		if h.inlinePort > 0 && h.inlinePort != inlinePort && h.blockedReason == "" {
			h.blockedReason = fmt.Sprintf("conflicting port definitions for alias %q", alias)
			h.blockedCode = "host_conflict"
		} else if h.inlinePort == 0 {
			h.inlinePort = inlinePort
		}
	}
	for k, v := range vars {
		if prev, hasPrev := h.vars[k]; hasPrev && isConnectionIdentityKey(k) && fmt.Sprint(prev) != fmt.Sprint(v) {
			if h.blockedReason == "" {
				h.blockedReason = fmt.Sprintf("conflicting %s values across groups for alias %q", k, alias)
				h.blockedCode = "host_conflict"
			}
		} else {
			h.vars[k] = v
		}
	}
}

func isConnectionIdentityKey(key string) bool {
	switch key {
	case "ansible_host", "ansible_ssh_host", "ansible_port", "ansible_ssh_port",
		"ansible_user", "ansible_ssh_user", "ansible_ssh_private_key_file", "ansible_private_key_file":
		return true
	}
	return false
}

func parseAnsibleYAMLInventory(data []byte, snapshot store.InventoryImportSnapshot) ([]parsedInventoryHost, []InventoryImportGroupPreview, []InventoryImportIssue, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	var raw any
	err := dec.Decode(&raw)
	if errors.Is(err, io.EOF) {
		return nil, nil, nil, nil
	}
	if err != nil {
		return nil, nil, nil, fmt.Errorf("invalid Ansible YAML inventory: %w", err)
	}
	var extra any
	if err := dec.Decode(&extra); err == nil {
		return nil, nil, nil, fmt.Errorf("expected a single YAML document for Ansible inventory")
	} else if !errors.Is(err, io.EOF) {
		return nil, nil, nil, fmt.Errorf("invalid Ansible YAML inventory: %w", err)
	}

	if raw == nil {
		return nil, nil, nil, nil
	}
	topMap, ok := raw.(map[string]any)
	if !ok {
		return nil, nil, nil, fmt.Errorf("Ansible YAML inventory root must be a group mapping")
	}
	if _, hasMeta := topMap["_meta"]; hasMeta {
		return nil, nil, nil, fmt.Errorf("dynamic inventory JSON (_meta) is not supported")
	}
	if pluginVal, hasPlugin := topMap["plugin"]; hasPlugin && pluginVal != nil {
		return nil, nil, nil, fmt.Errorf("dynamic inventory plugin (%v) is not supported", pluginVal)
	}

	doc := newAnsibleParsedDoc()
	var walkGroup func(name string, node any) error
	walkGroup = func(name string, node any) error {
		g := doc.ensureGroup(name, 0)
		if node == nil {
			return nil
		}
		gMap, ok := node.(map[string]any)
		if !ok {
			reason := fmt.Sprintf("group %q must be a mapping", name)
			g.blocked, g.blockedCode = reason, "invalid_group"
			doc.issues = append(doc.issues, InventoryImportIssue{
				Severity: "error", Scope: "group", Target: name, Code: "invalid_group", Message: reason,
			})
			return nil
		}
		if pluginVal, hasPlugin := gMap["plugin"]; hasPlugin && pluginVal != nil {
			reason := fmt.Sprintf("group %q uses dynamic inventory plugin %v", name, pluginVal)
			g.blocked, g.blockedCode = reason, "dynamic_inventory"
			doc.issues = append(doc.issues, InventoryImportIssue{
				Severity: "error", Scope: "group", Target: name, Code: "dynamic_inventory", Message: reason,
			})
			return nil
		}

		for k := range gMap {
			switch k {
			case "hosts", "children", "vars":
			default:
				doc.issues = append(doc.issues, InventoryImportIssue{
					Severity: "warning", Scope: "group", Target: name, Code: "unsupported_group_field",
					Message: fmt.Sprintf("ignored unsupported field %q in group %q", k, name),
				})
			}
		}

		if varsRaw, ok := gMap["vars"]; ok && varsRaw != nil {
			if varsMap, ok := varsRaw.(map[string]any); ok {
				maps.Copy(g.vars, varsMap)
			} else {
				reason := fmt.Sprintf("vars in group %q must be a mapping", name)
				g.blocked, g.blockedCode = reason, "invalid_group_vars"
				doc.issues = append(doc.issues, InventoryImportIssue{
					Severity: "error", Scope: "group", Target: name, Code: "invalid_group_vars", Message: reason,
				})
			}
		}

		if hostsRaw, ok := gMap["hosts"]; ok && hostsRaw != nil {
			switch hv := hostsRaw.(type) {
			case map[string]any:
				for _, alias := range slices.Sorted(maps.Keys(hv)) {
					var hVars map[string]any
					var bReason, bCode string
					if hv[alias] != nil {
						if m, ok := hv[alias].(map[string]any); ok {
							hVars = m
						} else {
							bReason = fmt.Sprintf("host %q variables must be a mapping", alias)
							bCode = "invalid_host_vars"
						}
					}
					if bReason == "" {
						bReason, bCode = checkAnsibleAliasPattern(alias)
					}
					doc.addHost(alias, name, hVars, 0, "", 0, bReason, bCode)
				}
			case []any:
				for _, item := range hv {
					switch elem := item.(type) {
					case string:
						bReason, bCode := checkAnsibleAliasPattern(elem)
						doc.addHost(elem, name, nil, 0, "", 0, bReason, bCode)
					case map[string]any:
						for _, alias := range slices.Sorted(maps.Keys(elem)) {
							var hVars map[string]any
							if m, ok := elem[alias].(map[string]any); ok {
								hVars = m
							}
							bReason, bCode := checkAnsibleAliasPattern(alias)
							doc.addHost(alias, name, hVars, 0, "", 0, bReason, bCode)
						}
					}
				}
			default:
				reason := fmt.Sprintf("hosts in group %q must be a mapping or list", name)
				g.blocked, g.blockedCode = reason, "invalid_group_hosts"
				doc.issues = append(doc.issues, InventoryImportIssue{
					Severity: "error", Scope: "group", Target: name, Code: "invalid_group_hosts", Message: reason,
				})
			}
		}

		if childrenRaw, ok := gMap["children"]; ok && childrenRaw != nil {
			switch cv := childrenRaw.(type) {
			case map[string]any:
				for _, childName := range slices.Sorted(maps.Keys(cv)) {
					if !slices.Contains(g.children, childName) {
						g.children = append(g.children, childName)
					}
					if err := walkGroup(childName, cv[childName]); err != nil {
						return err
					}
				}
			case []any:
				for _, item := range cv {
					if childName, ok := item.(string); ok && strings.TrimSpace(childName) != "" {
						childName = strings.TrimSpace(childName)
						if !slices.Contains(g.children, childName) {
							g.children = append(g.children, childName)
						}
						_ = doc.ensureGroup(childName, 0)
					}
				}
			default:
				reason := fmt.Sprintf("children in group %q must be a mapping", name)
				g.blocked, g.blockedCode = reason, "invalid_group_children"
				doc.issues = append(doc.issues, InventoryImportIssue{
					Severity: "error", Scope: "group", Target: name, Code: "invalid_group_children", Message: reason,
				})
			}
		}
		return nil
	}

	for _, groupName := range slices.Sorted(maps.Keys(topMap)) {
		if err := walkGroup(groupName, topMap[groupName]); err != nil {
			return nil, nil, nil, err
		}
	}

	return finalizeAnsibleDoc(doc, snapshot)
}

func parseAnsibleINIInventory(data []byte, snapshot store.InventoryImportSnapshot) ([]parsedInventoryHost, []InventoryImportGroupPreview, []InventoryImportIssue, error) {
	doc := newAnsibleParsedDoc()

	sectionGroup := "ungrouped"
	sectionKind := "hosts" // "hosts" | "vars" | "children" | "unsupported"
	sectionLine := 0
	var sectionUnsupportedReason string

	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	for idx, rawLine := range lines {
		lineNum := idx + 1
		stripped := stripINIComment(rawLine)
		trimmed := strings.TrimSpace(stripped)
		if trimmed == "" {
			continue
		}

		if strings.HasPrefix(trimmed, "[") && strings.HasSuffix(trimmed, "]") {
			header := strings.TrimSpace(trimmed[1 : len(trimmed)-1])
			sectionLine = lineNum
			sectionUnsupportedReason = ""
			if gName, suffix, hasColon := strings.Cut(header, ":"); hasColon {
				gName = strings.TrimSpace(gName)
				suffix = strings.TrimSpace(strings.ToLower(suffix))
				sectionGroup = gName
				switch suffix {
				case "vars":
					sectionKind = "vars"
					doc.ensureGroup(gName, lineNum)
				case "children":
					sectionKind = "children"
					doc.ensureGroup(gName, lineNum)
				default:
					sectionKind = "unsupported"
					sectionUnsupportedReason = fmt.Sprintf("unsupported INI section modifier [%s]", header)
					g := doc.ensureGroup(gName, lineNum)
					g.blocked = sectionUnsupportedReason
					g.blockedCode = "unsupported_section"
					doc.issues = append(doc.issues, InventoryImportIssue{
						Severity: "error", Scope: "group", Target: header, Line: lineNum,
						Code: "unsupported_section", Message: sectionUnsupportedReason,
					})
				}
			} else {
				sectionGroup = header
				sectionKind = "hosts"
				if sectionGroup != "all" && sectionGroup != "ungrouped" {
					doc.ensureGroup(sectionGroup, lineNum)
				}
			}
			continue
		}

		switch sectionKind {
		case "unsupported":
			// 该节下若出现非空条目，也记为受影响而不误导入
			doc.addHost(trimmed, sectionGroup, nil, lineNum, "", 0, sectionUnsupportedReason, "unsupported_section")
		case "vars":
			k, v, ok := strings.Cut(trimmed, "=")
			if !ok {
				reason := fmt.Sprintf("invalid group variable syntax at line %d", lineNum)
				g := doc.ensureGroup(sectionGroup, sectionLine)
				g.blocked, g.blockedCode = reason, "invalid_syntax"
				doc.issues = append(doc.issues, InventoryImportIssue{
					Severity: "error", Scope: "group", Target: sectionGroup, Line: lineNum, Code: "invalid_syntax", Message: reason,
				})
				continue
			}
			k = strings.TrimSpace(k)
			v = unquoteINIValue(strings.TrimSpace(v))
			g := doc.ensureGroup(sectionGroup, sectionLine)
			g.vars[k] = v
		case "children":
			if strings.ContainsAny(trimmed, " \t*?[]!{}") {
				reason := fmt.Sprintf("invalid child group name %q at line %d", trimmed, lineNum)
				doc.issues = append(doc.issues, InventoryImportIssue{
					Severity: "error", Scope: "group", Target: sectionGroup, Line: lineNum, Code: "invalid_child_group", Message: reason,
				})
				g := doc.ensureGroup(sectionGroup, sectionLine)
				g.blocked, g.blockedCode = reason, "invalid_child_group"
				continue
			}
			parent := doc.ensureGroup(sectionGroup, sectionLine)
			if !slices.Contains(parent.children, trimmed) {
				parent.children = append(parent.children, trimmed)
			}
			doc.ensureGroup(trimmed, lineNum)
		case "hosts":
			tokens, err := splitShellLikeTokens(trimmed)
			if err != nil {
				doc.addHost(trimmed, sectionGroup, nil, lineNum, "", 0, fmt.Sprintf("unterminated quote at line %d", lineNum), "invalid_syntax")
				continue
			}
			if len(tokens) == 0 {
				continue
			}
			rawAlias := tokens[0]
			alias := rawAlias
			inlineHost := ""
			inlinePort := 0
			bReason, bCode := checkAnsibleAliasPattern(rawAlias)

			if bReason == "" {
				// 兼容 host:port 写法（仅单冒号且右侧为 1..65535 端口，避免误切 IPv6）
				if strings.Count(rawAlias, ":") == 1 {
					hPart, pPart, _ := strings.Cut(rawAlias, ":")
					if pVal, err := strconv.Atoi(pPart); err == nil && pVal >= 1 && pVal <= 65535 {
						inlineHost = hPart
						inlinePort = pVal
					}
				}
			}

			vars := make(map[string]any)
			for _, tok := range tokens[1:] {
				k, v, ok := strings.Cut(tok, "=")
				if !ok {
					if bReason == "" {
						bReason = fmt.Sprintf("invalid host variable token %q at line %d", tok, lineNum)
						bCode = "invalid_syntax"
					}
					continue
				}
				vars[strings.TrimSpace(k)] = unquoteINIValue(strings.TrimSpace(v))
			}
			doc.addHost(alias, sectionGroup, vars, lineNum, inlineHost, inlinePort, bReason, bCode)
		}
	}

	return finalizeAnsibleDoc(doc, snapshot)
}

func checkAnsibleAliasPattern(alias string) (string, string) {
	if strings.Contains(alias, "{{") || strings.Contains(alias, "}}") || strings.Contains(alias, "{%") {
		return fmt.Sprintf("host entry %q contains template syntax which cannot be resolved offline", alias), "template_not_supported"
	}
	if strings.ContainsAny(alias, "*?!") {
		return fmt.Sprintf("host pattern %q uses wildcard/negation syntax which is not imported", alias), "pattern_not_supported"
	}
	if strings.Contains(alias, "[") && strings.Contains(alias, "]") && strings.Contains(alias, ":") {
		return fmt.Sprintf("host range pattern %q is not expanded automatically", alias), "range_not_supported"
	}
	return "", ""
}

func finalizeAnsibleDoc(doc *ansibleParsedDoc, snapshot store.InventoryImportSnapshot) ([]parsedInventoryHost, []InventoryImportGroupPreview, []InventoryImportIssue, error) {
	issues := slices.Clone(doc.issues)

	// 检测 children 继承环
	cyclicGroups := make(map[string]bool)
	color := make(map[string]int) // 0=unvisited, 1=visiting, 2=visited
	var dfs func(name string, stack []string)
	dfs = func(name string, stack []string) {
		color[name] = 1
		g := doc.groups[name]
		if g != nil {
			for _, child := range g.children {
				switch color[child] {
				case 1:
					idx := slices.Index(stack, child)
					cycle := append(slices.Clone(stack[max(0, idx):]), child)
					for _, cycName := range cycle {
						cyclicGroups[cycName] = true
					}
					issues = append(issues, InventoryImportIssue{
						Severity: "error",
						Scope:    "group",
						Target:   child,
						Code:     "group_cycle",
						Message:  fmt.Sprintf("cyclic children group inheritance detected: %s", strings.Join(cycle, " -> ")),
					})
				case 0:
					dfs(child, append(stack, child))
				}
			}
		}
		color[name] = 2
	}
	for _, gName := range slices.Sorted(maps.Keys(doc.groups)) {
		if color[gName] == 0 {
			dfs(gName, []string{gName})
		}
	}

	// 计算每个组的祖先关系（children 反向）以及父子列表
	parentsMap := make(map[string][]string)
	for gName, g := range doc.groups {
		for _, child := range g.children {
			if !slices.Contains(parentsMap[child], gName) {
				parentsMap[child] = append(parentsMap[child], gName)
			}
		}
	}

	// 返回某个组及其所有祖先组，以及按继承拓扑深度排序（浅->深，同深字典序）的组列表（含 all 以便变量继承）
	resolveAncestors := func(startGroups []string) (orderedAll []string, userGroups []string, hitCycle bool, blockedGroup *ansibleGroupModel) {
		depthMap := make(map[string]int)
		queue := make([]string, 0, len(startGroups))
		for _, g := range startGroups {
			if g == "" || g == "ungrouped" {
				continue
			}
			if cyclicGroups[g] {
				hitCycle = true
			}
			if gm := doc.groups[g]; gm != nil && gm.blocked != "" && blockedGroup == nil {
				blockedGroup = gm
			}
			if _, ok := depthMap[g]; !ok {
				depthMap[g] = 0
				queue = append(queue, g)
			}
		}
		for len(queue) > 0 {
			cur := queue[0]
			queue = queue[1:]
			curDepth := depthMap[cur]
			for _, p := range parentsMap[cur] {
				if cyclicGroups[p] {
					hitCycle = true
					continue
				}
				if gm := doc.groups[p]; gm != nil && gm.blocked != "" && blockedGroup == nil {
					blockedGroup = gm
				}
				if prevDepth, seen := depthMap[p]; !seen || curDepth+1 > prevDepth {
					depthMap[p] = curDepth + 1
					queue = append(queue, p)
				}
			}
		}

		// 将 depth 反转成从根（maxDepth）到叶（0）的继承顺序
		maxDepth := 0
		for _, d := range depthMap {
			if d > maxDepth {
				maxDepth = d
			}
		}
		type rankedGroup struct {
			name string
			rank int // all 最先 (-1)，之后祖先由远到近
		}
		var ranked []rankedGroup
		if _, hasAll := doc.groups["all"]; hasAll {
			ranked = append(ranked, rankedGroup{name: "all", rank: -1})
		}
		for gName, d := range depthMap {
			if gName == "all" || gName == "ungrouped" {
				continue
			}
			ranked = append(ranked, rankedGroup{name: gName, rank: maxDepth - d})
			userGroups = append(userGroups, gName)
		}
		slices.SortFunc(ranked, func(a, b rankedGroup) int {
			if a.rank != b.rank {
				return a.rank - b.rank
			}
			return strings.Compare(a.name, b.name)
		})
		for _, item := range ranked {
			orderedAll = append(orderedAll, item.name)
		}
		slices.Sort(userGroups)
		return orderedAll, userGroups, hitCycle, blockedGroup
	}

	// 先检查组变量中的密码（仅提示一次/每组）
	for _, gName := range slices.Sorted(maps.Keys(doc.groups)) {
		g := doc.groups[gName]
		for _, pk := range findPasswordKeys(g.vars) {
			issues = append(issues, InventoryImportIssue{
				Severity: "warning",
				Scope:    "group",
				Target:   gName,
				Line:     g.line,
				Code:     "password_ignored",
				Message:  fmt.Sprintf("group %q defines %q; passwords are never imported for security", gName, pk),
			})
		}
	}

	groupInheritedHosts := make(map[string][]string)
	resultHosts := make([]parsedInventoryHost, 0, len(doc.hostOrder))

	for _, alias := range doc.hostOrder {
		hm := doc.hosts[alias]
		orderedLayers, effectiveGroups, hitCycle, blockedGroup := resolveAncestors(hm.directGroups)

		for _, gName := range effectiveGroups {
			if gm := doc.groups[gName]; gm != nil && !slices.Contains(gm.directHosts, alias) {
				if !slices.Contains(groupInheritedHosts[gName], alias) {
					groupInheritedHosts[gName] = append(groupInheritedHosts[gName], alias)
				}
			}
		}

		// 合并变量层：group vars (root -> leaf) + host vars
		merged := make(map[string]any)
		groupConnSource := make(map[string]string)
		for _, gName := range orderedLayers {
			gm := doc.groups[gName]
			if gm == nil {
				continue
			}
			for _, k := range slices.Sorted(maps.Keys(gm.vars)) {
				v := gm.vars[k]
				if isConnectionIdentityKey(k) {
					if prevG, exists := groupConnSource[k]; exists && fmt.Sprint(merged[k]) != fmt.Sprint(v) {
						issues = append(issues, InventoryImportIssue{
							Severity: "warning", Scope: "host", Target: alias, Line: hm.line,
							Code:    "group_var_conflict",
							Message: fmt.Sprintf("host %q inherits conflicting %q from groups %q and %q; %q takes precedence", alias, k, prevG, gName, gName),
						})
					}
					groupConnSource[k] = gName
				}
				merged[k] = v
			}
		}
		for k, v := range hm.vars {
			merged[k] = v
		}

		hostPasswords := findPasswordKeys(hm.vars)
		for _, pk := range hostPasswords {
			issues = append(issues, InventoryImportIssue{
				Severity: "warning", Scope: "host", Target: alias, Line: hm.line,
				Code:    "password_ignored",
				Message: fmt.Sprintf("host %q defines %q; passwords are never imported for security", alias, pk),
			})
		}
		passwordIgnored := len(hostPasswords) > 0 || len(findPasswordKeys(merged)) > 0

		parsed := parsedInventoryHost{
			Alias:           alias,
			Groups:          effectiveGroups,
			Line:            hm.line,
			PasswordIgnored: passwordIgnored,
		}

		switch {
		case hm.blockedReason != "":
			parsed.BlockedReason, parsed.BlockedCode = hm.blockedReason, hm.blockedCode
		case hitCycle:
			parsed.BlockedReason = fmt.Sprintf("host %q belongs to a cyclic children group", alias)
			parsed.BlockedCode = "group_cycle"
		case blockedGroup != nil:
			parsed.BlockedReason = blockedGroup.blocked
			parsed.BlockedCode = blockedGroup.blockedCode
		default:
			populateHostFromAnsibleVars(&parsed, hm, merged)
		}

		if parsed.BlockedReason != "" {
			issues = append(issues, InventoryImportIssue{
				Severity: "error",
				Scope:    "host",
				Target:   alias,
				Line:     hm.line,
				Code:     parsed.BlockedCode,
				Message:  parsed.BlockedReason,
			})
		}
		resultHosts = append(resultHosts, parsed)
	}

	// 构建分组预览列表（排除 all 与 ungrouped）
	var resultGroups []InventoryImportGroupPreview
	for _, gName := range slices.Sorted(maps.Keys(doc.groups)) {
		if gName == "all" || gName == "ungrouped" {
			continue
		}
		g := doc.groups[gName]
		direct := slices.Clone(g.directHosts)
		slices.Sort(direct)
		inherited := slices.Clone(groupInheritedHosts[gName])
		slices.Sort(inherited)
		children := slices.Clone(g.children)
		slices.Sort(children)
		var parents []string
		for _, p := range parentsMap[gName] {
			if p != "all" && p != "ungrouped" {
				parents = append(parents, p)
			}
		}
		slices.Sort(parents)

		safeVarsJSON := sanitizeGroupVarsJSON(g.vars)
		_, exists := snapshot.ExistingGroups[gName]
		resultGroups = append(resultGroups, InventoryImportGroupPreview{
			Name:           gName,
			HostCount:      len(direct) + len(inherited),
			DirectHosts:    nonNilStrings(direct),
			InheritedHosts: nonNilStrings(inherited),
			Children:       nonNilStrings(children),
			Parents:        nonNilStrings(parents),
			AlreadyExists:  exists,
			HasVars:        safeVarsJSON != "" && safeVarsJSON != "{}",
			Vars:           safeVarsJSON,
		})
	}

	return resultHosts, resultGroups, issues, nil
}

func populateHostFromAnsibleVars(dst *parsedInventoryHost, hm *ansibleHostModel, vars map[string]any) {
	// 检查影响连接的语义（绝不猜测）
	if rawConn := stringVar(vars, "ansible_connection", "connection"); rawConn != "" {
		if !strings.EqualFold(rawConn, "ssh") {
			dst.BlockedReason = fmt.Sprintf("host %q uses unsupported connection type %q (only static SSH is imported)", hm.alias, rawConn)
			dst.BlockedCode = "unsupported_connection"
			return
		}
	}
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		if ansibleBlockingConnKeys[k] && strings.TrimSpace(fmt.Sprint(vars[k])) != "" && vars[k] != nil {
			dst.BlockedReason = fmt.Sprintf("host %q specifies %q which alters SSH routing/options and cannot be imported safely", hm.alias, k)
			dst.BlockedCode = "unsupported_connection_option"
			return
		}
	}

	rawHost := stringVar(vars, "ansible_host", "ansible_ssh_host")
	if rawHost == "" {
		rawHost = hm.inlineHost
	}
	if rawHost == "" {
		rawHost = hm.alias
	}
	if hasTemplateSyntax(rawHost) {
		dst.BlockedReason = fmt.Sprintf("host %q address %q contains template syntax", hm.alias, rawHost)
		dst.BlockedCode = "template_not_supported"
		return
	}
	if !store.ValidHostAddress(rawHost) {
		dst.BlockedReason = fmt.Sprintf("host %q has invalid address %q", hm.alias, rawHost)
		dst.BlockedCode = "invalid_address"
		return
	}
	dst.IP = strings.TrimSpace(rawHost)

	port, portErr := parsePortVar(vars, "ansible_port", "ansible_ssh_port")
	if portErr != nil {
		dst.BlockedReason = fmt.Sprintf("host %q: %v", hm.alias, portErr)
		dst.BlockedCode = "invalid_port"
		return
	}
	if port == 0 {
		port = store.EffectiveImportPort(hm.inlinePort, 22)
	}
	dst.Port = port

	user := stringVar(vars, "ansible_user", "ansible_ssh_user")
	if hasTemplateSyntax(user) {
		dst.BlockedReason = fmt.Sprintf("host %q user %q contains template syntax", hm.alias, user)
		dst.BlockedCode = "template_not_supported"
		return
	}
	if len(user) > 255 || strings.ContainsAny(user, "\r\n\x00") {
		dst.BlockedReason = fmt.Sprintf("host %q has invalid SSH user", hm.alias)
		dst.BlockedCode = "invalid_user"
		return
	}
	dst.User = user

	keyPath := stringVar(vars, "ansible_ssh_private_key_file", "ansible_private_key_file")
	if hasTemplateSyntax(keyPath) {
		dst.BlockedReason = fmt.Sprintf("host %q key path %q contains template syntax", hm.alias, keyPath)
		dst.BlockedCode = "template_not_supported"
		return
	}
	if strings.ContainsAny(keyPath, "\r\n\x00") {
		dst.BlockedReason = fmt.Sprintf("host %q has invalid private key path", hm.alias)
		dst.BlockedCode = "invalid_key_path"
		return
	}
	dst.KeyPath = keyPath
	if dst.User != "" && dst.KeyPath != "" {
		dst.AuthMode = "host"
	}
}

func stringVar(vars map[string]any, keys ...string) string {
	for _, k := range keys {
		val, exists := vars[k]
		if !exists || val == nil {
			continue
		}
		s := strings.TrimSpace(fmt.Sprint(val))
		if s != "" {
			return s
		}
	}
	return ""
}

func parsePortVar(vars map[string]any, keys ...string) (int, error) {
	for _, k := range keys {
		val, exists := vars[k]
		if !exists || val == nil {
			continue
		}
		switch v := val.(type) {
		case int:
			if v < 1 || v > 65535 {
				return 0, fmt.Errorf("port %d out of range (1..65535)", v)
			}
			return v, nil
		case int64:
			if v < 1 || v > 65535 {
				return 0, fmt.Errorf("port %d out of range (1..65535)", v)
			}
			return int(v), nil
		case float64:
			p := int(v)
			if float64(p) != v || p < 1 || p > 65535 {
				return 0, fmt.Errorf("invalid port %v", v)
			}
			return p, nil
		default:
			raw := strings.TrimSpace(fmt.Sprint(v))
			if raw == "" {
				continue
			}
			if hasTemplateSyntax(raw) {
				return 0, fmt.Errorf("port %q contains template syntax", raw)
			}
			p, err := strconv.Atoi(raw)
			if err != nil || p < 1 || p > 65535 {
				return 0, fmt.Errorf("invalid port %q", raw)
			}
			return p, nil
		}
	}
	return 0, nil
}

func hasTemplateSyntax(value string) bool {
	return strings.Contains(value, "{{") || strings.Contains(value, "}}") || strings.Contains(value, "{%")
}

func findPasswordKeys(vars map[string]any) []string {
	var found []string
	for _, k := range slices.Sorted(maps.Keys(vars)) {
		if ansiblePasswordKeys[k] && vars[k] != nil && strings.TrimSpace(fmt.Sprint(vars[k])) != "" {
			found = append(found, k)
		}
	}
	return found
}

func sanitizeGroupVarsJSON(vars map[string]any) string {
	if len(vars) == 0 {
		return "{}"
	}
	clean := make(map[string]any)
	for k, v := range vars {
		if ansiblePasswordKeys[k] || ansibleBlockingConnKeys[k] {
			continue
		}
		clean[k] = v
	}
	if len(clean) == 0 {
		return "{}"
	}
	encoded, err := json.Marshal(clean)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func nonNilStrings(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func stripINIComment(line string) string {
	var inSingle, inDouble, escaped bool
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if escaped {
			escaped = false
			continue
		}
		if ch == '\\' && !inSingle {
			escaped = true
			continue
		}
		if ch == '\'' && !inDouble {
			inSingle = !inSingle
			continue
		}
		if ch == '"' && !inSingle {
			inDouble = !inDouble
			continue
		}
		if !inSingle && !inDouble {
			if ch == ';' {
				return line[:i]
			}
			if ch == '#' && (i == 0 || line[i-1] == ' ' || line[i-1] == '\t') {
				return line[:i]
			}
		}
	}
	return line
}

func unquoteINIValue(value string) string {
	if len(value) >= 2 {
		if (value[0] == '"' && value[len(value)-1] == '"') || (value[0] == '\'' && value[len(value)-1] == '\'') {
			return value[1 : len(value)-1]
		}
	}
	return value
}

func splitShellLikeTokens(input string) ([]string, error) {
	var tokens []string
	var cur strings.Builder
	inToken := false
	var quote byte
	escaped := false

	for i := 0; i < len(input); i++ {
		ch := input[i]
		if escaped {
			cur.WriteByte(ch)
			escaped = false
			inToken = true
			continue
		}
		if ch == '\\' && quote != '\'' {
			escaped = true
			inToken = true
			continue
		}
		if quote != 0 {
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
			inToken = true
			continue
		}
		if ch == '"' || ch == '\'' {
			quote = ch
			inToken = true
			continue
		}
		if ch == ' ' || ch == '\t' {
			if inToken {
				tokens = append(tokens, cur.String())
				cur.Reset()
				inToken = false
			}
			continue
		}
		cur.WriteByte(ch)
		inToken = true
	}
	if escaped || quote != 0 {
		return nil, fmt.Errorf("unterminated quote or escape")
	}
	if inToken {
		tokens = append(tokens, cur.String())
	}
	return tokens, nil
}
