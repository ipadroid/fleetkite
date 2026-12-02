package sdk

import (
	"fmt"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/sdk/store"
)

type sshConfigBlock struct {
	kind          string // "global" | "host" | "match"
	patterns      []string
	rawHeader     string
	line          int
	hostName      string
	port          int
	user          string
	identityFile  string
	extraIdentity bool
	blockedReason string
	blockedCode   string
}

var sshUnsafeDirectives = map[string]string{
	"include":                  "Include loads external files which are not read offline",
	"proxycommand":             "ProxyCommand alters SSH transport and cannot be imported safely",
	"proxyjump":                "ProxyJump requires configuring jump routing explicitly",
	"localcommand":             "LocalCommand executes local commands and is blocked",
	"remotecommand":            "RemoteCommand alters session command execution",
	"localforward":             "LocalForward port forwarding rules are not imported",
	"remoteforward":            "RemoteForward port forwarding rules are not imported",
	"dynamicforward":           "DynamicForward SOCKS forwarding rules are not imported",
	"tunnel":                   "Tunnel alters SSH transport",
	"canonicalizehostname":     "CanonicalizeHostname rewrites target hostnames dynamically",
	"canonicaldomains":         "CanonicalDomains alters hostname resolution dynamically",
	"hostkeyalias":             "HostKeyAlias changes the host identity checked by SSH",
	"hostkeyalgorithms":        "HostKeyAlgorithms changes host-key negotiation",
	"globalknownhostsfile":     "GlobalKnownHostsFile changes the SSH trust store",
	"userknownhostsfile":       "UserKnownHostsFile changes the SSH trust store",
	"knownhostscommand":        "KnownHostsCommand changes the SSH trust store",
	"verifyhostkeydns":         "VerifyHostKeyDNS changes host identity verification",
	"hostbasedauthentication":  "HostbasedAuthentication is not imported",
	"identityagent":            "IdentityAgent changes the source of SSH credentials",
	"certificatefile":          "CertificateFile is not supported by imported assets",
	"pkcs11provider":           "PKCS11Provider is not supported by imported assets",
	"securitykeyprovider":      "SecurityKeyProvider is not supported by imported assets",
	"preferredauthentications": "PreferredAuthentications changes SSH authentication",
	"bindaddress":              "BindAddress changes the outgoing SSH interface",
	"bindinterface":            "BindInterface changes the outgoing SSH interface",
}

func parseSSHConfigInventory(data []byte) ([]parsedInventoryHost, []InventoryImportIssue, error) {
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")

	globalBlock := &sshConfigBlock{kind: "global", rawHeader: "(global)"}
	var blocks []*sshConfigBlock
	current := globalBlock

	var issues []InventoryImportIssue

	for idx, rawLine := range lines {
		lineNum := idx + 1
		keyword, args, err := parseSSHConfigLine(rawLine)
		if err != nil {
			if current.blockedReason == "" {
				current.blockedReason = fmt.Sprintf("invalid SSH config syntax at line %d: %v", lineNum, err)
				current.blockedCode = "invalid_syntax"
			}
			continue
		}
		if keyword == "" {
			continue
		}

		switch keyword {
		case "hostname", "port", "user", "identityfile":
			if len(args) != 1 || args[0] == "" {
				if current.blockedReason == "" {
					current.blockedReason = fmt.Sprintf("invalid %s at line %d", keyword, lineNum)
					current.blockedCode = "invalid_syntax"
				}
				continue
			}
		}

		switch keyword {
		case "host":
			if len(args) == 0 {
				b := &sshConfigBlock{
					kind:          "host",
					rawHeader:     "Host",
					line:          lineNum,
					blockedReason: fmt.Sprintf("empty Host directive at line %d", lineNum),
					blockedCode:   "invalid_syntax",
				}
				blocks = append(blocks, b)
				current = b
				continue
			}
			b := &sshConfigBlock{
				kind:      "host",
				patterns:  args,
				rawHeader: strings.Join(args, " "),
				line:      lineNum,
			}
			blocks = append(blocks, b)
			current = b
		case "match":
			criteria := strings.Join(args, " ")
			if criteria == "" {
				criteria = "(empty)"
			}
			b := &sshConfigBlock{
				kind:          "match",
				rawHeader:     "Match " + criteria,
				line:          lineNum,
				blockedReason: fmt.Sprintf("Match block %q depends on runtime connection conditions and cannot be imported", criteria),
				blockedCode:   "unsupported_match",
			}
			blocks = append(blocks, b)
			current = b
		case "include":
			if current.blockedReason == "" {
				current.blockedReason = fmt.Sprintf("Include at line %d is not expanded offline", lineNum)
				current.blockedCode = "unsupported_include"
			}
		case "hostname":
			if len(args) > 0 && current.hostName == "" {
				val := args[0]
				if strings.Contains(val, "%") {
					if current.blockedReason == "" {
						current.blockedReason = fmt.Sprintf("HostName %q uses dynamic OpenSSH tokens", val)
						current.blockedCode = "dynamic_token"
					}
				} else {
					current.hostName = val
				}
			}
		case "port":
			if len(args) > 0 && current.port == 0 {
				p, convErr := strconv.Atoi(args[0])
				if convErr != nil || p < 1 || p > 65535 {
					if current.blockedReason == "" {
						current.blockedReason = fmt.Sprintf("invalid Port %q at line %d", args[0], lineNum)
						current.blockedCode = "invalid_port"
					}
				} else {
					current.port = p
				}
			}
		case "user":
			if len(args) > 0 && current.user == "" {
				val := args[0]
				if strings.Contains(val, "%") {
					if current.blockedReason == "" {
						current.blockedReason = fmt.Sprintf("User %q uses dynamic OpenSSH tokens", val)
						current.blockedCode = "dynamic_token"
					}
				} else {
					current.user = val
				}
			}
		case "identityfile":
			if len(args) > 0 {
				val := args[0]
				if strings.Contains(val, "%") {
					if current.blockedReason == "" {
						current.blockedReason = fmt.Sprintf("IdentityFile %q uses dynamic OpenSSH tokens", val)
						current.blockedCode = "dynamic_token"
					}
				} else if current.identityFile == "" {
					current.identityFile = val
				} else {
					current.extraIdentity = true
				}
			}
		default:
			if desc, unsafe := sshUnsafeDirectives[keyword]; unsafe {
				argText := strings.Join(args, " ")
				if (keyword == "proxycommand" || keyword == "proxyjump" || keyword == "localcommand" || keyword == "remotecommand") &&
					strings.EqualFold(strings.TrimSpace(argText), "none") {
					continue
				}
				if current.blockedReason == "" {
					current.blockedReason = fmt.Sprintf("%s (%s)", desc, keyword)
					current.blockedCode = "unsupported_directive"
				}
			}
		}
	}

	var parsedHosts []parsedInventoryHost
	if globalBlock.blockedReason != "" {
		issues = append(issues, InventoryImportIssue{
			Severity: "error", Scope: "file", Target: "global",
			Code: globalBlock.blockedCode, Message: globalBlock.blockedReason,
		})
	}
	var matchBlock *sshConfigBlock
	for _, block := range blocks {
		if block.kind == "match" {
			matchBlock = block
			break
		}
	}
	seen := make(map[string]bool)
	for _, block := range blocks {
		if block.kind == "match" || len(block.patterns) == 0 || hasWildcardSSHPattern(block.patterns) {
			reason, code := block.blockedReason, block.blockedCode
			if reason == "" {
				reason, code = "Host patterns apply to explicit aliases and do not define a standalone asset", "wildcard_host"
			}
			parsedHosts = append(parsedHosts, parsedInventoryHost{
				Alias: block.rawHeader, Line: block.line, BlockedReason: reason, BlockedCode: code,
			})
			issues = append(issues, InventoryImportIssue{
				Severity: "error", Scope: "host", Target: block.rawHeader, Line: block.line,
				Code: code, Message: reason,
			})
		}
		for _, alias := range block.patterns {
			if hasWildcardSSHPattern([]string{alias}) || !matchSSHPatterns(alias, block.patterns) {
				continue
			}
			folded := strings.ToLower(alias)
			if seen[folded] {
				continue
			}
			seen[folded] = true
			entry := resolveSSHImportHost(alias, block.line, globalBlock, blocks, matchBlock)
			if entry.BlockedReason != "" {
				issues = append(issues, InventoryImportIssue{
					Severity: "error", Scope: "host", Target: alias, Line: block.line,
					Code: entry.BlockedCode, Message: entry.BlockedReason,
				})
			}
			parsedHosts = append(parsedHosts, entry)
		}
	}
	return parsedHosts, issues, nil
}

func resolveSSHImportHost(alias string, line int, global *sshConfigBlock, blocks []*sshConfigBlock, matchBlock *sshConfigBlock) parsedInventoryHost {
	entry := parsedInventoryHost{Alias: alias, Line: line}
	if matchBlock != nil {
		entry.BlockedCode = matchBlock.blockedCode
		entry.BlockedReason = fmt.Sprintf("Match at line %d may change the effective connection", matchBlock.line)
		return entry
	}

	// OpenSSH takes the first value for scalar settings. IdentityFile is cumulative.
	applicable := []*sshConfigBlock{global}
	for _, block := range blocks {
		if block.kind == "host" && matchSSHPatterns(alias, block.patterns) {
			applicable = append(applicable, block)
		}
	}
	for _, block := range applicable {
		if block.blockedReason != "" {
			entry.BlockedCode, entry.BlockedReason = block.blockedCode, block.blockedReason
			return entry
		}
		if entry.IP == "" {
			entry.IP = block.hostName
		}
		if entry.Port == 0 {
			entry.Port = block.port
		}
		if entry.User == "" {
			entry.User = block.user
		}
		if block.extraIdentity || (entry.KeyPath != "" && block.identityFile != "" && entry.KeyPath != block.identityFile) {
			entry.BlockedCode, entry.BlockedReason = "multiple_identity_files", "multiple IdentityFile settings cannot be represented by one asset"
			return entry
		}
		if entry.KeyPath == "" {
			entry.KeyPath = block.identityFile
		}
	}
	if entry.IP == "" {
		entry.IP = alias
	}
	if !store.ValidHostAddress(entry.IP) {
		entry.BlockedCode, entry.BlockedReason = "invalid_address", "Host resolves to an invalid address"
		return entry
	}
	if entry.Port == 0 {
		entry.Port = 22
	}
	if len(entry.User) > 255 || strings.ContainsAny(entry.User, "\r\n\x00") {
		entry.BlockedCode, entry.BlockedReason = "invalid_user", "invalid SSH user"
		return entry
	}
	if entry.KeyPath != "" && !filepath.IsAbs(entry.KeyPath) && !strings.HasPrefix(entry.KeyPath, "~/") {
		entry.BlockedCode, entry.BlockedReason = "unsupported_directive", "IdentityFile must use an absolute or ~/ path"
		return entry
	}
	if entry.User != "" && entry.KeyPath != "" {
		entry.AuthMode = "host"
	}
	return entry
}

func hasWildcardSSHPattern(patterns []string) bool {
	for _, p := range patterns {
		if strings.ContainsAny(p, "*?!") {
			return true
		}
	}
	return false
}

func matchSSHPatterns(alias string, patterns []string) bool {
	positive := false
	alias = strings.ToLower(alias)
	for _, p := range patterns {
		p = strings.ToLower(p)
		if strings.HasPrefix(p, "!") {
			if ok, _ := path.Match(p[1:], alias); ok {
				return false
			}
			continue
		}
		if ok, _ := path.Match(p, alias); ok {
			positive = true
		}
	}
	return positive
}

func parseSSHConfigLine(raw string) (string, []string, error) {
	stripped := stripSSHConfigComment(raw)
	trimmed := strings.TrimSpace(stripped)
	if trimmed == "" {
		return "", nil, nil
	}

	// OpenSSH 支持 `Keyword = Value` 与 `Keyword Value` 两种形式
	tokens, err := splitShellLikeTokens(trimmed)
	if err != nil {
		return "", nil, err
	}
	if len(tokens) == 0 {
		return "", nil, nil
	}

	first := tokens[0]
	var rest []string
	if kw, val, hasEq := strings.Cut(first, "="); hasEq {
		first = strings.TrimSpace(kw)
		if val = strings.TrimSpace(val); val != "" {
			rest = append(rest, val)
		}
		rest = append(rest, tokens[1:]...)
	} else {
		rest = tokens[1:]
		if len(rest) > 0 && rest[0] == "=" {
			rest = rest[1:]
		} else if len(rest) > 0 && strings.HasPrefix(rest[0], "=") {
			rest[0] = strings.TrimSpace(strings.TrimPrefix(rest[0], "="))
			if rest[0] == "" {
				rest = rest[1:]
			}
		}
	}
	return strings.ToLower(first), rest, nil
}

func stripSSHConfigComment(line string) string {
	var inDouble bool
	for i := 0; i < len(line); i++ {
		ch := line[i]
		if ch == '"' {
			inDouble = !inDouble
			continue
		}
		if ch == '#' && !inDouble {
			return line[:i]
		}
	}
	return line
}
