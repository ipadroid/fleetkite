package config

// GetEffectiveServer returns a server with global defaults applied
func (c *Config) GetEffectiveServer(server Server) Server {
	return c.Global.EffectiveServer(server)
}

func (g GlobalConfig) EffectiveServer(server Server) Server {
	result := server

	if result.Port == 0 {
		result.Port = g.DefaultPort
		if result.Port == 0 {
			result.Port = 22 // Final fallback
		}
	}

	if !result.ExplicitSSHAuth {
		if result.User == "" {
			result.User = g.DefaultUser
			if result.User == "" {
				result.User = "root"
			}
		}
		if result.Password == "" {
			result.Password = g.DefaultPassword
		}
		if result.KeyPath == "" {
			result.KeyPath = g.DefaultKeyPath
			if result.KeyPassphrase == "" {
				result.KeyPassphrase = g.DefaultKeyPassphrase
			}
		}
	}

	if result.UseSSHAgent == nil {
		agent := g.UseSSHAgent && !result.ExplicitSSHAuth
		result.UseSSHAgent = &agent
	}
	if result.ProxyJump == nil && len(g.ProxyJump) != 0 {
		result.ProxyJump = &g.ProxyJump
	}
	if result.RootPassword == "" {
		result.RootPassword = g.DefaultRootPassword
	}

	return result
}
