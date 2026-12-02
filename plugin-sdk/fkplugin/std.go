package fkplugin

import (
	"context"
	"encoding/json"
	"errors"
)

const (
	maxStdInputBytes      = 64 << 10
	maxTemplateInputBytes = 8192
	maxPathJoinParts      = 32
)

// StdClient 提供通过宿主 host.std.* 执行的无额外授权纯运算能力。
type StdClient struct{ h *Host }

func (c StdClient) Codec() StdCodecClient       { return StdCodecClient(c) }
func (c StdClient) Crypto() StdCryptoClient     { return StdCryptoClient(c) }
func (c StdClient) Ops() StdOpsClient           { return StdOpsClient(c) }
func (c StdClient) Template() StdTemplateClient { return StdTemplateClient(c) }

type StdCodecClient struct{ h *Host }

func (c StdCodecClient) YAML() StdYAMLClient     { return StdYAMLClient(c) }
func (c StdCodecClient) TOML() StdTOMLClient     { return StdTOMLClient(c) }
func (c StdCodecClient) INI() StdINIClient       { return StdINIClient(c) }
func (c StdCodecClient) Base64() StdBase64Client { return StdBase64Client(c) }

type StdYAMLClient struct{ h *Host }
type StdTOMLClient struct{ h *Host }
type StdINIClient struct{ h *Host }
type StdBase64Client struct{ h *Host }
type StdCryptoClient struct{ h *Host }

type StdOpsClient struct{ h *Host }

func (c StdOpsClient) SemVer() StdSemVerClient { return StdSemVerClient(c) }
func (c StdOpsClient) Net() StdNetClient       { return StdNetClient(c) }
func (c StdOpsClient) Path() StdPathClient     { return StdPathClient(c) }

type StdSemVerClient struct{ h *Host }
type StdNetClient struct{ h *Host }
type StdPathClient struct{ h *Host }
type StdTemplateClient struct{ h *Host }

func callStd[T any](h *Host, ctx context.Context, method string, params any) (T, error) {
	var zero T
	res, err := call[struct {
		Value T `json:"value"`
	}](h, ctx, method, params)
	if err != nil {
		return zero, err
	}
	return res.Value, nil
}

func checkStdBytes(values ...string) error {
	remaining := maxStdInputBytes
	for _, value := range values {
		if len(value) > remaining {
			return errors.New("std input exceeds 64 KiB")
		}
		remaining -= len(value)
	}
	return nil
}

func encodeBoundedJSON(value any) (json.RawMessage, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxStdInputBytes {
		return nil, errors.New("std input exceeds 64 KiB")
	}
	return raw, nil
}

func (c StdYAMLClient) Parse(ctx context.Context, source string) (any, error) {
	if err := checkStdBytes(source); err != nil {
		return nil, err
	}
	return callStd[any](c.h, ctx, "host.std.codec.yaml.parse", struct {
		Source string `json:"source"`
	}{Source: source})
}

func (c StdYAMLClient) Stringify(ctx context.Context, value any) (string, error) {
	raw, err := encodeBoundedJSON(value)
	if err != nil {
		return "", err
	}
	return callStd[string](c.h, ctx, "host.std.codec.yaml.stringify", struct {
		Value json.RawMessage `json:"value"`
	}{Value: raw})
}

func (c StdTOMLClient) Parse(ctx context.Context, source string) (map[string]any, error) {
	if err := checkStdBytes(source); err != nil {
		return nil, err
	}
	return callStd[map[string]any](c.h, ctx, "host.std.codec.toml.parse", struct {
		Source string `json:"source"`
	}{Source: source})
}

func (c StdTOMLClient) Stringify(ctx context.Context, data map[string]any) (string, error) {
	if data == nil {
		return "", errors.New("toml.stringify requires one JSON object")
	}
	raw, err := encodeBoundedJSON(data)
	if err != nil {
		return "", err
	}
	return callStd[string](c.h, ctx, "host.std.codec.toml.stringify", struct {
		Data json.RawMessage `json:"data"`
	}{Data: raw})
}

func (c StdINIClient) Parse(ctx context.Context, source string) (map[string]map[string]string, error) {
	if err := checkStdBytes(source); err != nil {
		return nil, err
	}
	return callStd[map[string]map[string]string](c.h, ctx, "host.std.codec.ini.parse", struct {
		Source string `json:"source"`
	}{Source: source})
}

func (c StdINIClient) Stringify(ctx context.Context, data map[string]map[string]string) (string, error) {
	if data == nil {
		return "", errors.New("ini.stringify requires sections with string-valued keys")
	}
	raw, err := encodeBoundedJSON(data)
	if err != nil {
		return "", err
	}
	return callStd[string](c.h, ctx, "host.std.codec.ini.stringify", struct {
		Data json.RawMessage `json:"data"`
	}{Data: raw})
}

func (c StdBase64Client) Encode(ctx context.Context, value string) (string, error) {
	if err := checkStdBytes(value); err != nil {
		return "", err
	}
	return callStd[string](c.h, ctx, "host.std.codec.base64.encode", struct {
		Value string `json:"value"`
	}{Value: value})
}

func (c StdBase64Client) Decode(ctx context.Context, value string) (string, error) {
	if err := checkStdBytes(value); err != nil {
		return "", err
	}
	return callStd[string](c.h, ctx, "host.std.codec.base64.decode", struct {
		Value string `json:"value"`
	}{Value: value})
}

func (c StdCryptoClient) Bcrypt(ctx context.Context, password string) (string, error) {
	if len(password) == 0 || len(password) > 72 {
		return "", errors.New("bcrypt requires 1–72 bytes and at most 4 calls per task")
	}
	return callStd[string](c.h, ctx, "host.std.crypto.bcrypt", struct {
		Password string `json:"password"`
	}{Password: password})
}

func (c StdCryptoClient) SHA256(ctx context.Context, value string) (string, error) {
	if err := checkStdBytes(value); err != nil {
		return "", err
	}
	return callStd[string](c.h, ctx, "host.std.crypto.sha256", struct {
		Value string `json:"value"`
	}{Value: value})
}

func (c StdCryptoClient) HMACSHA256(ctx context.Context, key, message string) (string, error) {
	if err := checkStdBytes(key, message); err != nil {
		return "", err
	}
	return callStd[string](c.h, ctx, "host.std.crypto.hmacSha256", struct {
		Key     string `json:"key"`
		Message string `json:"message"`
	}{Key: key, Message: message})
}

func (c StdSemVerClient) Satisfies(ctx context.Context, version, constraint string) (bool, error) {
	if err := checkStdBytes(version, constraint); err != nil {
		return false, err
	}
	if len(version) > 256 || len(constraint) > 1024 {
		return false, errors.New("SemVer input exceeds size limit")
	}
	return callStd[bool](c.h, ctx, "host.std.ops.semver.satisfies", struct {
		Version    string `json:"version"`
		Constraint string `json:"constraint"`
	}{Version: version, Constraint: constraint})
}

func (c StdSemVerClient) Compare(ctx context.Context, a, b string) (int, error) {
	if err := checkStdBytes(a, b); err != nil {
		return 0, err
	}
	return callStd[int](c.h, ctx, "host.std.ops.semver.compare", struct {
		A string `json:"a"`
		B string `json:"b"`
	}{A: a, B: b})
}

func (c StdNetClient) ParseCIDR(ctx context.Context, cidr string) (string, error) {
	if err := checkStdBytes(cidr); err != nil {
		return "", err
	}
	return callStd[string](c.h, ctx, "host.std.ops.net.parseCIDR", struct {
		CIDR string `json:"cidr"`
	}{CIDR: cidr})
}

func (c StdNetClient) Contains(ctx context.Context, cidr, target string) (bool, error) {
	if err := checkStdBytes(cidr, target); err != nil {
		return false, err
	}
	return callStd[bool](c.h, ctx, "host.std.ops.net.contains", struct {
		CIDR   string `json:"cidr"`
		Target string `json:"target"`
	}{CIDR: cidr, Target: target})
}

func (c StdPathClient) Clean(ctx context.Context, p string) (string, error) {
	if err := checkStdBytes(p); err != nil {
		return "", err
	}
	return callStd[string](c.h, ctx, "host.std.ops.path.clean", struct {
		Path string `json:"path"`
	}{Path: p})
}

func (c StdPathClient) Join(ctx context.Context, parts ...string) (string, error) {
	if parts == nil {
		parts = []string{}
	}
	if len(parts) > maxPathJoinParts {
		return "", errors.New("invalid number of plugin arguments")
	}
	if err := checkStdBytes(parts...); err != nil {
		return "", err
	}
	return callStd[string](c.h, ctx, "host.std.ops.path.join", struct {
		Parts []string `json:"parts"`
	}{Parts: parts})
}

func (c StdTemplateClient) Render(ctx context.Context, source string, data map[string]any, opts *TemplateOptions) (string, error) {
	if len(source) > maxTemplateInputBytes {
		return "", errors.New("template.render requires a template of at most 8 KiB and a JSON object")
	}
	if data == nil {
		return "", errors.New("template data must be a JSON object within 64 KiB")
	}
	rawData, err := encodeBoundedJSON(data)
	if err != nil {
		return "", err
	}
	if opts != nil && opts.Engine != "" && opts.Engine != "gotmpl" {
		return "", errors.New("template engine must be gotmpl")
	}
	return callStd[string](c.h, ctx, "host.std.template.render", struct {
		Source  string           `json:"source"`
		Data    json.RawMessage  `json:"data"`
		Options *TemplateOptions `json:"options,omitempty"`
	}{Source: source, Data: rawData, Options: opts})
}
