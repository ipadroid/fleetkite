package workflow

import (
	"cmp"
	"slices"
	"strings"

	"github.com/ipadroid/fleetkite/pkg/extension"
)

func ExternalPluginInfo(bundle extension.VerifiedBundle) PluginInfo {
	manifest := bundle.Manifest
	check := "supported"
	diff := slices.Contains(manifest.Permissions, extension.TextEnsure)
	if diff {
		check = "predicts file changes"
	}
	info := PluginInfo{
		Name: manifest.ID, Description: manifest.Description, Kind: "external",
		CheckMode: check, Diff: diff, Manifest: &manifest, Version: manifest.Version, SHA256: bundle.Digest, Publisher: bundle.Publisher,
		Arguments: []Argument{},
	}
	example := manifest.Examples[0]
	info.Example = map[string]any{"name": example.Name, "type": manifest.ID, "args": example.Args}
	fields, _ := manifest.ArgsSchema["properties"].(map[string]any)
	required, _ := manifest.ArgsSchema["required"].([]any)
	for name, value := range fields {
		field, _ := value.(map[string]any)
		arg := Argument{Name: name, Default: field["default"]}
		arg.Type, _ = field["type"].(string)
		if arg.Type == "" {
			arg.Type = "JSON value"
		}
		arg.Description, _ = field["description"].(string)
		arg.Required = slices.Contains(required, any(name))
		for _, candidate := range valuesOf(field["enum"]) {
			if label, ok := candidate.(string); ok {
				arg.Values = append(arg.Values, label)
			}
		}
		info.Arguments = append(info.Arguments, arg)
	}
	slices.SortFunc(info.Arguments, func(a, b Argument) int { return cmp.Compare(a.Name, b.Name) })
	return info
}

func valuesOf(value any) []any {
	list, _ := value.([]any)
	return list
}

func PluginCatalogue(store extension.Store, project string) ([]PluginInfo, error) {
	list := ListPlugins()
	if project == "" {
		bundles, err := store.Installed()
		if err != nil {
			return nil, err
		}
		for _, bundle := range bundles {
			list = append(list, ExternalPluginInfo(bundle))
		}
	} else {
		lock, err := extension.ReadLock(project)
		if err != nil {
			return nil, err
		}
		pins, err := store.Resolve(lock, false)
		if err != nil {
			return nil, err
		}
		for _, selected := range pins {
			list = append(list, ExternalPluginInfo(selected.Bundle))
		}
	}
	slices.SortStableFunc(list, func(a, b PluginInfo) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}
