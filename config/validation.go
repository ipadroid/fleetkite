package config

import "fmt"

// Validate performs basic validation of the configuration
func (c *Config) Validate() error {
	if len(c.Servers) == 0 {
		return fmt.Errorf("no servers defined")
	}
	if len(c.Plays) == 0 {
		return fmt.Errorf("no plays or tasks defined")
	}

	for i, server := range c.Servers {
		if err := ValidateConnection(server.Connection); err != nil {
			return fmt.Errorf("server %d: %w", i, err)
		}
		if server.IP == "" {
			return fmt.Errorf("server %d: IP is required", i)
		}
	}

	return c.ValidatePlayTasks()
}

// ValidatePlayTasks validates the visible play and task structure without checking
// for resolved hosts. This is also used for inline drafts.
func (c *Config) ValidatePlayTasks() error {
	plugins, err := c.ResolvePlugins(false)
	if err != nil {
		return err
	}
	if len(c.Plays) == 0 {
		return fmt.Errorf("no plays or tasks defined")
	}

	for pIdx := range c.Plays {
		if err := ValidateConnection(c.Plays[pIdx].Connection); err != nil {
			return fmt.Errorf("play %d: %w", pIdx, err)
		}
		if c.Plays[pIdx].Hosts == "" {
			return fmt.Errorf("play %d (%s): hosts pattern is required", pIdx, c.Plays[pIdx].Name)
		}

		if err := validateTasks(c.Plays[pIdx].Tasks, plugins); err != nil {
			return fmt.Errorf("play %d: %w", pIdx, err)
		}
		if err := validateTasks(c.Plays[pIdx].Handlers, plugins); err != nil {
			return fmt.Errorf("play %d handlers: %w", pIdx, err)
		}
	}

	return nil
}
