package config

import (
	"fmt"
	"net"
	"strconv"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/util"
)

// SSHJump is an explicitly configured SSH endpoint used to reach the next hop.
type SSHJump struct {
	IP             string `yaml:"ip" json:"ip"`
	Port           int    `yaml:"port,omitempty" json:"port,omitempty"`
	User           string `yaml:"user" json:"user"`
	Password       string `yaml:"password,omitempty" json:"password,omitempty"`
	KeyPath        string `yaml:"key_path,omitempty" json:"key_path,omitempty"`
	KeyPassphrase  string `yaml:"key_passphrase,omitempty" json:"key_passphrase,omitempty"`
	UseSSHAgent    *bool  `yaml:"use_ssh_agent,omitempty" json:"use_ssh_agent,omitempty"`
	KnownHostsPath string `yaml:"known_hosts_path,omitempty" json:"known_hosts_path,omitempty"`
}

func parseSSHJumps(raw any) ([]SSHJump, error) {
	const maxHops = 8
	if raw == nil {
		return []SSHJump{}, nil
	}
	list, ok := raw.([]any)
	if !ok || len(list) > maxHops {
		return nil, fmt.Errorf("proxy_jump must be a list of up to %d SSH endpoints", maxHops)
	}
	jumps := make([]SSHJump, 0, len(list))
	for i, item := range list {
		jump := SSHJump{Port: 22}
		switch value := item.(type) {
		case map[string]any:
			for field, raw := range value {
				switch field {
				case "ip", "user", "password", "key_path", "key_passphrase", "known_hosts_path":
					text, ok := raw.(string)
					if !ok {
						return nil, fmt.Errorf("proxy_jump[%d].%s must be a string", i, field)
					}
					switch field {
					case "ip":
						jump.IP = text
					case "user":
						jump.User = text
					case "password":
						jump.Password = text
					case "key_path":
						jump.KeyPath = text
					case "key_passphrase":
						jump.KeyPassphrase = text
					case "known_hosts_path":
						jump.KnownHostsPath = text
					}
				case "port":
					var ok bool
					if jump.Port, ok = raw.(int); !ok {
						return nil, fmt.Errorf("proxy_jump[%d].port must be an integer", i)
					}
				case "use_ssh_agent":
					on, ok := raw.(bool)
					if !ok {
						return nil, fmt.Errorf("proxy_jump[%d].use_ssh_agent must be a boolean", i)
					}
					jump.UseSSHAgent = &on
				default:
					return nil, fmt.Errorf("proxy_jump[%d] has an unknown option", i)
				}
			}
		case string:
			user, addr, ok := strings.Cut(value, "@")
			if !ok {
				return nil, fmt.Errorf("proxy_jump[%d] shorthand must use user@host[:port]", i)
			}
			jump.User = user
			jump.IP = addr
			if host, port, err := net.SplitHostPort(addr); err == nil {
				jump.IP = host
				jump.Port, _ = strconv.Atoi(port)
			} else if strings.HasPrefix(addr, "[") && strings.HasSuffix(addr, "]") {
				jump.IP = strings.TrimSuffix(strings.TrimPrefix(addr, "["), "]")
			}
		default:
			return nil, fmt.Errorf("proxy_jump[%d] must be an endpoint or user@host[:port]", i)
		}
		if !validSSHHost(jump.IP) || jump.User == "" || jump.Port < 1 || jump.Port > 65535 {
			return nil, fmt.Errorf("proxy_jump[%d] requires a host, user and valid port", i)
		}
		jumps = append(jumps, jump)
	}
	return jumps, nil
}

func validSSHHost(host string) bool {
	if ip := net.ParseIP(host); ip != nil {
		return true
	}
	if host == "" || len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if label == "" || len(label) > 63 {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
				return false
			}
		}
	}
	return true
}

func (c *Config) resolveSSHPaths() error {
	resolve := func(name string, field *string) error {
		var err error
		*field, err = util.ResolveLocalPath(*field, c.BaseDir)
		if err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
		return nil
	}
	resolveJumps := func(jumps []SSHJump) error {
		for i := range jumps {
			if err := resolve(fmt.Sprintf("proxy_jump[%d].key_path", i), &jumps[i].KeyPath); err != nil {
				return err
			}
			if err := resolve(fmt.Sprintf("proxy_jump[%d].known_hosts_path", i), &jumps[i].KnownHostsPath); err != nil {
				return err
			}
		}
		return nil
	}
	if err := resolve("global.default_key_path", &c.Global.DefaultKeyPath); err != nil {
		return err
	}
	if err := resolve("global.known_hosts_path", &c.Global.KnownHostsPath); err != nil {
		return err
	}
	if err := resolveJumps(c.Global.ProxyJump); err != nil {
		return err
	}
	for i := range c.Servers {
		if err := resolve(fmt.Sprintf("servers[%d].key_path", i), &c.Servers[i].KeyPath); err != nil {
			return err
		}
		if c.Servers[i].ProxyJump != nil {
			if err := resolveJumps(*c.Servers[i].ProxyJump); err != nil {
				return err
			}
		}
	}
	return nil
}

func (g GlobalConfig) SSHConfig(server Server) util.SSHConfig {
	strict := g.StrictHostKeyCheck == nil || *g.StrictHostKeyCheck
	agent := server.UseSSHAgent != nil && *server.UseSSHAgent
	options := util.SSHConfig{
		Host: server.IP, Port: server.Port, User: server.User, Password: server.Password,
		KeyPath: server.KeyPath, KeyPassphrase: server.KeyPassphrase, UseSSHAgent: agent,
		StrictHostKeyCheck: strict, KnownHostsPath: g.KnownHostsPath, DialContext: server.SSHDialContext,
	}
	if server.ProxyJump == nil {
		return options
	}
	for _, jump := range *server.ProxyJump {
		knownHosts := jump.KnownHostsPath
		if knownHosts == "" {
			knownHosts = g.KnownHostsPath
		}
		agent := g.UseSSHAgent
		if jump.UseSSHAgent != nil {
			agent = *jump.UseSSHAgent
		}
		options.ProxyJump = append(options.ProxyJump, util.SSHConfig{
			Host: jump.IP, Port: jump.Port, User: jump.User, Password: jump.Password,
			KeyPath: jump.KeyPath, KeyPassphrase: jump.KeyPassphrase, UseSSHAgent: agent,
			StrictHostKeyCheck: true, KnownHostsPath: knownHosts,
		})
	}
	return options
}
