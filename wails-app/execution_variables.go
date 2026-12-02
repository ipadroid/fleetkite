package main

import "github.com/ipadroid/fleetkite/sdk/store"

func parseDesktopExtraVars(value string) (map[string]any, error) {
	return store.ParseExtraVarsYAML(value)
}
