package main

import (
	"context"
	"fmt"
	"os"

	"github.com/ipadroid/fleetkite/plugin-sdk/fkplugin"
)

type args struct {
	Alias string `json:"alias"`
}

func run(ctx context.Context, host *fkplugin.Host, args args) (fkplugin.Output, error) {
	facts, err := host.Facts(ctx)
	if err != nil {
		return fkplugin.Output{}, err
	}
	result, err := host.Net().Probe(ctx, args.Alias)
	if err != nil {
		return fkplugin.Output{}, err
	}
	if !result.Reachable {
		return fkplugin.Output{}, fkplugin.Fail("probe target is unreachable")
	}
	return fkplugin.OK("Probe reached an approved endpoint").WithData(map[string]any{
		"os": facts.OSID, "reachable": result.Reachable, "verified": result.Verified, "notAfter": result.NotAfter,
	}), nil
}

func main() {
	if err := fkplugin.ServeTyped(run); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
