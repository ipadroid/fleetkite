package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"

	"github.com/ipadroid/fleetkite/plugin-sdk/fkplugin"
)

type args struct {
	Alias    string `json:"alias"`
	RecordID string `json:"record_id"`
	Address  string `json:"address"`
	Token    string `json:"token"`
}

func run(ctx context.Context, host *fkplugin.Host, args args) (fkplugin.Output, error) {
	payload, err := json.Marshal(map[string]string{"content": args.Address})
	if err != nil {
		return fkplugin.Output{}, err
	}
	// The URL supplies a record ID. Core uses the endpoint bound to the alias.
	req, err := http.NewRequestWithContext(ctx, http.MethodPatch, "https://fleetkite.invalid/"+url.PathEscape(args.RecordID), bytes.NewReader(payload))
	if err != nil {
		return fkplugin.Output{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	if args.Token != "" {
		req.Header.Set("Authorization", "Bearer "+args.Token)
	}
	client := http.Client{Transport: host.HTTP().RoundTripper(args.Alias)}
	response, err := client.Do(req)
	if errors.Is(err, fkplugin.ErrHTTPSkipped) {
		return fkplugin.OK("Cloud API write skipped in check mode"), nil
	}
	if err != nil {
		return fkplugin.Output{}, err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fkplugin.Output{}, fkplugin.Failf("cloud API returned HTTP %d", response.StatusCode)
	}
	return fkplugin.OK("Cloud API accepted update").WithData(map[string]any{"statusCode": response.StatusCode}), nil
}

func main() {
	if err := fkplugin.ServeTyped(run); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
