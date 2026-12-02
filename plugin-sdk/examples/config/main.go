package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"

	"github.com/ipadroid/fleetkite/plugin-sdk/fkplugin"
)

type args struct {
	Root  string `json:"root"`
	Path  string `json:"path"`
	Label string `json:"label"`
}

func run(ctx context.Context, host *fkplugin.Host, args args) (fkplugin.Output, error) {
	content, err := json.MarshalIndent(map[string]string{"label": args.Label}, "", "  ")
	if err != nil {
		return fkplugin.Output{}, err
	}
	if err := host.Log().Info("Preparing approved JSON configuration"); err != nil {
		return fkplugin.Output{}, err
	}
	action, err := host.FS().Write(ctx, fkplugin.FSWriteRequest{
		Root: args.Root, Path: args.Path, Content: string(content) + "\n", Validate: "json",
	})
	if err != nil {
		return fkplugin.Output{}, err
	}
	return fkplugin.OK("Configuration " + string(action.Status)).WithData(map[string]any{
		"operation": action.Status, "preview": host.Mode().Check,
	}), nil
}

func main() {
	if err := fkplugin.ServeTyped(run); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
