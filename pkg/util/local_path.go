package util

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var localEnvReference = regexp.MustCompile(`\$\{[a-zA-Z_][a-zA-Z0-9_]*\}`)

// ResolveLocalPath expands only the supported controller-side path syntax.
func ResolveLocalPath(value, base string) (string, error) {
	if value == "" {
		return "", nil
	}
	var missing string
	value = localEnvReference.ReplaceAllStringFunc(value, func(ref string) string {
		key := ref[2 : len(ref)-1]
		path, ok := os.LookupEnv(key)
		if !ok {
			missing = key
		}
		return path
	})
	if missing != "" {
		return "", fmt.Errorf("environment variable %s is undefined", missing)
	}
	if value == "" {
		return "", fmt.Errorf("local path resolves to an empty value")
	}
	if value == "~" || strings.HasPrefix(value, "~/") || (os.PathSeparator == '\\' && strings.HasPrefix(value, "~\\")) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		value = filepath.Join(home, strings.TrimLeft(value[1:], `/\`))
	}
	if !filepath.IsAbs(value) && base != "" {
		value = filepath.Join(base, value)
	}
	return filepath.Clean(value), nil
}
