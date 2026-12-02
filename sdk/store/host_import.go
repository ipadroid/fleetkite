package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"slices"
	"strconv"
	"strings"
)

// InventoryImportGroupSpec 描述待导入的分组及其已过滤敏感信息的静态变量 JSON。
type InventoryImportGroupSpec struct {
	Name string
	Vars string
}

// InventoryImportHostSpec 描述待导入的单条主机资产。
type InventoryImportHostSpec struct {
	Name       string
	Notes      string
	IP         string
	Port       int
	User       string
	KeyPath    string
	AuthMode   string
	GroupNames []string
}

// InventoryImportSnapshot 表示只读预览阶段所需的当前库内地址端口与分组快照。
type InventoryImportSnapshot struct {
	DefaultPort       int
	ExistingEndpoints map[string]struct{}
	ExistingGroups    map[string]int64
}

// InventoryImportCommitResult 记录一次事务性清单导入的统计结果。
type InventoryImportCommitResult struct {
	AddedHosts        int
	SkippedDuplicates int
	CreatedGroups     int
	ReusedGroups      int
	CreatedGroupNames []string
}

// ValidHostAddress 复用 store 的主机地址校验规则。
func ValidHostAddress(address string) bool {
	return validHostAddress(strings.TrimSpace(address))
}

// EffectiveImportPort 按现有库存规则计算主机生效端口（port -> global default_port -> 22）。
func EffectiveImportPort(port, defaultPort int) int {
	if port > 0 {
		return port
	}
	if defaultPort > 0 {
		return defaultPort
	}
	return 22
}

// NormalizeAddressKey 对 IP 字面量与域名做统一规范化，保证判重一致性。
func NormalizeAddressKey(address string) string {
	trimmed := strings.TrimSpace(address)
	if ip, err := netip.ParseAddr(trimmed); err == nil {
		return ip.String()
	}
	return strings.ToLower(strings.TrimSuffix(trimmed, "."))
}

// NormalizeEndpointKey 返回规范化的「地址|生效端口」判重键。
func NormalizeEndpointKey(address string, port, defaultPort int) string {
	return NormalizeAddressKey(address) + "|" + strconv.Itoa(EffectiveImportPort(port, defaultPort))
}

// SnapshotInventoryImportState 只读采集当前全局默认端口、已有主机端点和已有分组映射。
func (s *Store) SnapshotInventoryImportState(ctx context.Context) (InventoryImportSnapshot, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return readInventoryImportState(ctx, s.db)
}

type queryRower interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func readInventoryImportState(ctx context.Context, q queryRower) (InventoryImportSnapshot, error) {
	snapshot := InventoryImportSnapshot{
		DefaultPort:       22,
		ExistingEndpoints: make(map[string]struct{}),
		ExistingGroups:    make(map[string]int64),
	}
	var rawDefault sql.NullInt64
	err := q.QueryRowContext(ctx, `SELECT COALESCE(NULLIF(default_port, 0), 22) FROM global_config WHERE id = 1`).Scan(&rawDefault)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return snapshot, err
	}
	if rawDefault.Valid && rawDefault.Int64 > 0 {
		snapshot.DefaultPort = int(rawDefault.Int64)
	}

	hostRows, err := q.QueryContext(ctx, `SELECT ip, COALESCE(NULLIF(port, 0), ?, 22) FROM hosts`, snapshot.DefaultPort)
	if err != nil {
		return snapshot, err
	}
	defer hostRows.Close()
	for hostRows.Next() {
		var ip string
		var effPort int
		if err := hostRows.Scan(&ip, &effPort); err != nil {
			return snapshot, err
		}
		snapshot.ExistingEndpoints[NormalizeEndpointKey(ip, effPort, snapshot.DefaultPort)] = struct{}{}
	}
	if err := hostRows.Err(); err != nil {
		return snapshot, err
	}

	groupRows, err := q.QueryContext(ctx, `SELECT id, name FROM groups`)
	if err != nil {
		return snapshot, err
	}
	defer groupRows.Close()
	for groupRows.Next() {
		var id int64
		var name string
		if err := groupRows.Scan(&id, &name); err != nil {
			return snapshot, err
		}
		snapshot.ExistingGroups[name] = id
	}
	if err := groupRows.Err(); err != nil {
		return snapshot, err
	}
	return snapshot, nil
}

// ImportInventoryAssets 在单事务内按最新库状态判重并持久化主机与分组，不覆盖既有资产或凭据。
func (s *Store) ImportInventoryAssets(ctx context.Context, groups []InventoryImportGroupSpec, hosts []InventoryImportHostSpec) (InventoryImportCommitResult, error) {
	var result InventoryImportCommitResult
	if len(hosts) == 0 {
		return result, nil
	}

	groupVarsByName := make(map[string]string, len(groups))
	for _, g := range groups {
		name := strings.TrimSpace(g.Name)
		if name == "" || isReservedInventoryGroupName(name) {
			return result, fmt.Errorf("invalid inventory group name %q", g.Name)
		}
		if len(name) > 255 || strings.ContainsAny(name, "\r\n\x00") {
			return result, fmt.Errorf("invalid inventory group name %q", g.Name)
		}
		vars := strings.TrimSpace(g.Vars)
		if vars == "" {
			vars = "{}"
		}
		if !json.Valid([]byte(vars)) {
			return result, fmt.Errorf("invalid variables JSON for group %q", name)
		}
		groupVarsByName[name] = vars
	}

	for i := range hosts {
		h := &hosts[i]
		h.IP = strings.TrimSpace(h.IP)
		h.Name = strings.TrimSpace(h.Name)
		h.User = strings.TrimSpace(h.User)
		h.KeyPath = strings.TrimSpace(h.KeyPath)
		if !validHostAddress(h.IP) {
			return result, fmt.Errorf("%w: %q", ErrInvalidHostAddress, h.IP)
		}
		if h.Port < 0 || h.Port > 65535 {
			return result, fmt.Errorf("invalid SSH port %d for host %q", h.Port, h.IP)
		}
		if len(h.User) > 255 || strings.ContainsAny(h.User, "\r\n\x00") {
			return result, fmt.Errorf("invalid SSH user for host %q", h.IP)
		}
		if strings.ContainsAny(h.KeyPath, "\r\n\x00") {
			return result, fmt.Errorf("invalid SSH key path for host %q", h.IP)
		}
		switch h.AuthMode {
		case "":
		case "host":
			if h.User == "" || h.KeyPath == "" {
				return result, fmt.Errorf("host %q with auth_mode=host requires user and key_path", h.IP)
			}
		default:
			return result, fmt.Errorf("unsupported import auth_mode %q for host %q", h.AuthMode, h.IP)
		}
		for _, gName := range h.GroupNames {
			gName = strings.TrimSpace(gName)
			if gName == "" || isReservedInventoryGroupName(gName) || len(gName) > 255 || strings.ContainsAny(gName, "\r\n\x00") {
				return result, fmt.Errorf("invalid group reference %q for host %q", gName, h.IP)
			}
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	state, err := readInventoryImportState(ctx, tx)
	if err != nil {
		return result, err
	}

	reusedSet := make(map[string]bool)
	for _, h := range hosts {
		key := NormalizeEndpointKey(h.IP, h.Port, state.DefaultPort)
		if _, exists := state.ExistingEndpoints[key]; exists {
			result.SkippedDuplicates++
			continue
		}

		var groupIDs []int64
		seenGroup := make(map[string]bool, len(h.GroupNames))
		for _, rawName := range h.GroupNames {
			gName := strings.TrimSpace(rawName)
			if gName == "" || seenGroup[gName] {
				continue
			}
			seenGroup[gName] = true
			gid, exists := state.ExistingGroups[gName]
			if !exists {
				rawVars := groupVarsByName[gName]
				if rawVars == "" {
					rawVars = "{}"
				}
				sealedVars, err := s.seal(rawVars)
				if err != nil {
					return result, err
				}
				res, err := tx.ExecContext(ctx, `INSERT INTO groups (name, vars) VALUES (?, ?)`, gName, sealedVars)
				if err != nil {
					return result, err
				}
				gid, err = res.LastInsertId()
				if err != nil {
					return result, err
				}
				state.ExistingGroups[gName] = gid
				reusedSet[gName] = true
				result.CreatedGroups++
				result.CreatedGroupNames = append(result.CreatedGroupNames, gName)
			} else if !reusedSet[gName] {
				reusedSet[gName] = true
				result.ReusedGroups++
			}
			groupIDs = append(groupIDs, gid)
		}

		slices.Sort(groupIDs)
		varsJSON := "{}"
		if len(groupIDs) > 0 {
			encoded, err := json.Marshal(map[string]any{"groups": groupIDs})
			if err != nil {
				return result, err
			}
			varsJSON = string(encoded)
		}
		sealedHostVars, err := s.seal(varsJSON)
		if err != nil {
			return result, err
		}

		// 离线清单导入绝不迁入密码，password 与 credential_id 始终保持空值和 0。
		res, err := tx.ExecContext(ctx,
			`INSERT INTO hosts (name, notes, ip, port, user, password, key_path, vars, auth_mode, credential_id)
			 VALUES (?, ?, ?, ?, ?, '', ?, ?, ?, 0)`,
			h.Name, h.Notes, h.IP, h.Port, h.User, h.KeyPath, sealedHostVars, h.AuthMode,
		)
		if err != nil {
			return result, err
		}
		hostID, err := res.LastInsertId()
		if err != nil {
			return result, err
		}
		for _, gid := range groupIDs {
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO host_groups (host_id, group_id) VALUES (?, ?)`, hostID, gid); err != nil {
				return result, err
			}
		}

		state.ExistingEndpoints[key] = struct{}{}
		result.AddedHosts++
	}

	if err := tx.Commit(); err != nil {
		return InventoryImportCommitResult{}, err
	}
	return result, nil
}

func isReservedInventoryGroupName(name string) bool {
	return name == "all" || name == "ungrouped"
}
