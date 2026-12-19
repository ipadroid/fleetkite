package executor

import (
	"strings"

	"github.com/ipadroid/fleetkite/config"
	"github.com/ipadroid/fleetkite/pkg/plugin"
)

// applyBecomeLogic applies become configuration to command arguments
func (tr *TaskRunner) applyBecomeLogic(task config.Task, vars map[string]any) map[string]interface{} {
	// Render before quoting so interpolation cannot break the outer shell word.
	args := plugin.RenderArgs(task.Args, vars)
	for _, key := range []string{"_become_enabled", "_become_method", "_become_user", "_become_password"} {
		delete(args, key)
	}

	// Determine if become is enabled
	becomeEnabled := false
	if task.Become != nil {
		becomeEnabled = *task.Become
	} else {
		// Inherit from global config
		becomeEnabled = tr.config.Global.Become
	}

	if !becomeEnabled {
		return args
	}

	// Get become configuration
	becomeMethod := task.BecomeMethod
	if becomeMethod == "" {
		becomeMethod = tr.config.Global.BecomeMethod
		if becomeMethod == "" {
			becomeMethod = "sudo" // Default
		}
	}

	becomeUser := task.BecomeUser
	if becomeUser == "" {
		becomeUser = tr.config.Global.BecomeUser
		if becomeUser == "" {
			becomeUser = "root" // Default
		}
	}

	becomePassword := task.BecomePassword
	if becomePassword == "" {
		becomePassword = tr.config.Global.BecomePassword
	}
	becomeMethod = plugin.RenderString(becomeMethod, vars)
	becomeUser = plugin.RenderString(becomeUser, vars)
	becomePassword = plugin.RenderString(becomePassword, vars)

	// Inject become metadata so any plugin can access it
	args["_become_enabled"] = true
	args["_become_method"] = becomeMethod
	args["_become_user"] = becomeUser
	if becomePassword != "" {
		args["_become_password"] = becomePassword
	}

	becomeCfg := plugin.BecomeConfig{
		Enabled:  true,
		Method:   becomeMethod,
		User:     becomeUser,
		Password: becomePassword,
	}

	// For shell/command plugins, wrap the command with safe shell escaping
	if cmd, ok := args["command"].(string); ok && strings.TrimSpace(cmd) != "" {
		if task.Type == "shell" && task.Async <= 0 && becomeMethod == "su" && becomePassword != "" {
			tr.logger.Debugf("    Applied become: su - %s (with password)", becomeUser)
			return args
		}
		args["command"] = plugin.WrapWithBecome(cmd, becomeCfg)

		if becomeMethod == "su" {
			if becomePassword != "" {
				// Get or create expect_pairs
				expectPairs, _ := args["expect_pairs"].([]any)
				expectPairs = append(expectPairs, map[string]interface{}{
					"prompt": "Password:",
					"answer": becomePassword,
				})

				args["expect_pairs"] = expectPairs
				args["end_prompt"] = "#\\s*$"
				tr.logger.Debugf("    Applied become: su - %s (with password)", becomeUser)
			} else {
				tr.logger.Debugf("    Applied become: su - %s (no password)", becomeUser)
			}
		} else {
			tr.logger.Debugf("    Applied become: sudo -u %s", becomeUser)
		}
	}

	return args
}
