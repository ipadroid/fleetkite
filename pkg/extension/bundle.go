package extension

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/santhosh-tekuri/jsonschema/v5"
	"golang.org/x/mod/semver"
	"gopkg.in/yaml.v3"
)

const (
	APIVersion              = "fleetkite.io/v1"
	APIVersion15            = "fleetkite.io/v1.5"
	APIVersion2             = "fleetkite.io/v2"
	WasmRuntimeType         = "wasm-wasi"
	maxWasmExecutable       = 32 << 20
	FactsRead               = "facts.read"
	ServiceStatusPermission = "service.status"
	TextEnsure              = "text.ensure"
	manifestName            = "manifest.yaml"
	maxMember               = 512 << 10
	maxAssets               = 64
	maxBundle               = 4 << 20
)

var (
	pluginID      = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?/[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
	entryName     = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}\.js$`)
	assetName     = regexp.MustCompile(`^assets/([A-Za-z0-9_-][A-Za-z0-9_.-]*/)*[A-Za-z0-9_-][A-Za-z0-9_.-]*$`)
	digestPattern = regexp.MustCompile("^[0-9a-f]{64}$")
)

func ValidID(id string) bool { return pluginID.MatchString(id) }

func validVersion(version string) bool {
	return version != "" && semver.Canonical("v"+version) == "v"+strings.SplitN(version, "+", 2)[0]
}

type Manifest struct {
	APIVersion  string         `yaml:"apiVersion" json:"apiVersion"`
	Kind        string         `yaml:"kind" json:"kind"`
	ID          string         `yaml:"id" json:"id"`
	Version     string         `yaml:"version" json:"version"`
	Title       string         `yaml:"title" json:"title"`
	Description string         `yaml:"description" json:"description"`
	Runtime     RuntimeSpec    `yaml:"runtime" json:"runtime"`
	Permissions []string       `yaml:"permissions" json:"permissions"`
	ArgsSchema  map[string]any `yaml:"argsSchema" json:"argsSchema"`
	Examples    []Example      `yaml:"examples" json:"examples"`
}

type RuntimeSpec struct {
	Type  string `yaml:"type" json:"type"`
	Entry string `yaml:"entry" json:"entry"`
}

type Example struct {
	Name string         `yaml:"name" json:"name"`
	Args map[string]any `yaml:"args" json:"args"`
}

type VerifiedBundle struct {
	Manifest  Manifest
	Digest    string
	Publisher string
	files     map[string][]byte
	schema    *jsonschema.Schema
}

// Source supplies the files in a package. All sources are verified the same way.
type Source interface {
	Files() (map[string][]byte, error)
}

type Directory string
type Archive string

func Read(source Source) (VerifiedBundle, error) {
	files, err := source.Files()
	if err != nil {
		return VerifiedBundle{}, err
	}
	return verify(files)
}

func OpenSource(path string) (Source, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return Directory(path), nil
	}
	if info.Mode().IsRegular() {
		return Archive(path), nil
	}
	return nil, fmt.Errorf("plugin source must be a directory or ZIP file")
}

func (dir Directory) Files() (map[string][]byte, error) {
	root, err := os.OpenRoot(string(dir))
	if err != nil {
		return nil, err
	}
	defer root.Close()
	read := func(name string, limit int) ([]byte, error) {
		info, err := root.Lstat(name)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > int64(limit) {
			return nil, fmt.Errorf("invalid package member %q", name)
		}
		file, err := root.Open(name)
		if err != nil {
			return nil, err
		}
		defer file.Close()
		return readMember(file, limit)
	}
	raw, err := read(manifestName, maxMember)
	if err != nil {
		return nil, err
	}
	manifest, err := parseManifest(raw)
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{manifestName: raw}
	for _, name := range []string{manifest.Runtime.Entry, "README.md", "LICENSE", SignatureName} {
		data, err := read(name, manifest.memberLimit(name))
		if errors.Is(err, os.ErrNotExist) && name != manifest.Runtime.Entry {
			continue
		}
		if err != nil {
			return nil, err
		}
		files[name] = data
	}
	if manifest.APIVersion != APIVersion {
		info, err := root.Lstat("assets")
		if errors.Is(err, fs.ErrNotExist) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		if !info.IsDir() {
			return nil, fmt.Errorf("plugin assets must be a directory")
		}
		total, count, visited := 0, 0, 0
		err = fs.WalkDir(root.FS(), "assets", func(name string, entry fs.DirEntry, walkErr error) error {
			if name == "assets" && errors.Is(walkErr, fs.ErrNotExist) {
				return nil
			}
			if walkErr != nil {
				return walkErr
			}
			visited++
			if visited > 2*maxAssets+1 {
				return fmt.Errorf("too many plugin asset entries")
			}
			if name != "assets" && !validAssetName(name) {
				return fmt.Errorf("invalid asset path %q", name)
			}
			if entry.IsDir() {
				return nil
			}
			count++
			if count > maxAssets || name == "assets" {
				return fmt.Errorf("invalid or excessive asset members")
			}
			data, err := read(name, maxMember)
			if err != nil {
				return err
			}
			total += len(data)
			if total > maxBundle {
				return fmt.Errorf("plugin assets exceed size limit")
			}
			files[name] = data
			return nil
		})
		if err != nil {
			return nil, err
		}
	}

	return files, nil
}

func (archive Archive) Files() (map[string][]byte, error) {
	info, err := os.Stat(string(archive))
	if err != nil {
		return nil, err
	}
	if info.Size() > maxBundle+maxWasmExecutable+65536 {
		return nil, fmt.Errorf("plugin ZIP exceeds package size limit")
	}
	z, err := zip.OpenReader(string(archive))
	if err != nil {
		return nil, err
	}
	defer z.Close()
	if len(z.File) > 2*maxAssets+5 {
		return nil, fmt.Errorf("too many plugin ZIP members")
	}
	var manifest Manifest
	var manifestFound bool
	for _, file := range z.File {
		if file.Name != manifestName {
			continue
		}
		if manifestFound {
			return nil, fmt.Errorf("duplicate plugin manifest")
		}
		if !file.Mode().IsRegular() || file.UncompressedSize64 > maxMember {
			return nil, fmt.Errorf("invalid plugin manifest member")
		}
		raw, err := readZipMember(file, maxMember)
		if err != nil {
			return nil, err
		}
		manifest, err = parseManifest(raw)
		if err != nil {
			return nil, err
		}
		manifestFound = true
	}
	if !manifestFound {
		return nil, fmt.Errorf("plugin ZIP is missing manifest.yaml")
	}
	if info.Size() > int64(manifest.bundleLimit()+65536) {
		return nil, fmt.Errorf("plugin ZIP exceeds package size limit")
	}
	files := make(map[string][]byte, len(z.File))
	assetsAndMetadata := 0
	seen := make(map[string]bool, len(z.File))
	for _, file := range z.File {
		name := strings.TrimSuffix(file.Name, "/")
		if seen[name] {
			return nil, fmt.Errorf("duplicate plugin ZIP member %q", name)
		}
		seen[name] = true
		if file.Mode().IsDir() && strings.HasSuffix(file.Name, "/") && (name == "assets" || validAssetName(name)) {
			continue
		}
		if (filepath.Base(file.Name) != file.Name && !validAssetName(file.Name)) || !file.Mode().IsRegular() || file.UncompressedSize64 > uint64(manifest.memberLimit(name)) {
			return nil, fmt.Errorf("invalid plugin ZIP member %q", file.Name)
		}
		data, err := readZipMember(file, manifest.memberLimit(name))
		if err != nil {
			return nil, err
		}
		if manifest.memberLimit(name) <= maxMember {
			assetsAndMetadata += len(data)
			if assetsAndMetadata > maxBundle {
				return nil, fmt.Errorf("plugin ZIP exceeds expanded metadata and asset limit")
			}
		}
		files[file.Name] = data
	}
	return files, nil
}

func readZipMember(file *zip.File, limit int) ([]byte, error) {
	reader, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	return readMember(reader, limit)
}

func readMember(r io.Reader, limit int) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, int64(limit)+1))
	if err == nil && len(data) > limit {
		err = fmt.Errorf("plugin member exceeds %d bytes", limit)
	}
	return data, err
}

func parseManifest(raw []byte) (Manifest, error) {
	var m Manifest
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	decoder.KnownFields(true)
	if err := decoder.Decode(&m); err != nil {
		return m, fmt.Errorf("invalid plugin manifest: %w", err)
	}
	var extra yaml.Node
	if err := decoder.Decode(&extra); err != io.EOF {
		return m, fmt.Errorf("plugin manifest must contain one YAML document")
	}
	if !m.validRuntime() || m.Kind != "Plugin" || !ValidID(m.ID) || !validVersion(m.Version) ||
		strings.TrimSpace(m.Title) == "" || strings.TrimSpace(m.Description) == "" ||
		m.Permissions == nil || len(m.Examples) == 0 {
		return m, fmt.Errorf("invalid plugin manifest fields")
	}
	seen := make(map[string]bool)
	for _, perm := range m.Permissions {
		if !validPermission(m.APIVersion, perm) || seen[perm] {
			return m, fmt.Errorf("invalid or duplicate plugin permission %q", perm)
		}
		seen[perm] = true
	}
	if seen[TextEnsureBecome] && !seen[TextEnsure] {
		return m, fmt.Errorf("%s requires %s", TextEnsureBecome, TextEnsure)
	}
	if seen[FSBecome] && !seen[FSRead] && !seen[FSManage] && !seen[ArchiveExtract] {
		return m, fmt.Errorf("fs.become requires a file capability")
	}
	if seen[CommandValidate] && !seen[FSManage] {
		return m, fmt.Errorf("cmd.validate requires fs.manage")
	}
	if seen[ArchiveExtract] && !seen[ArtifactFetch] {
		return m, fmt.Errorf("archive.extract requires artifact.fetch")
	}
	return m, nil
}

func verify(files map[string][]byte) (VerifiedBundle, error) {
	m, err := parseManifest(files[manifestName])
	if err != nil {
		return VerifiedBundle{}, err
	}
	if len(files[m.Runtime.Entry]) == 0 {
		return VerifiedBundle{}, fmt.Errorf("missing or empty plugin entry %q", m.Runtime.Entry)
	}
	if m.Runtime.Type == WasmRuntimeType {
		if err := validateWasmBinary(files[m.Runtime.Entry]); err != nil {
			return VerifiedBundle{}, err
		}
	}
	names := make([]string, 0, len(files))
	assetsAndMetadata, assets := 0, 0
	for name, data := range files {
		asset := m.APIVersion != APIVersion && validAssetName(name)
		if asset {
			assets++
		}
		limit := m.memberLimit(name)
		if limit <= maxMember {
			assetsAndMetadata += len(data)
		}
		if assetsAndMetadata > maxBundle || assets > maxAssets || (name != manifestName && name != m.Runtime.Entry && name != "README.md" && name != "LICENSE" && name != SignatureName && !asset) || len(data) > limit {
			return VerifiedBundle{}, fmt.Errorf("invalid plugin member %q", name)
		}
		names = append(names, name)
	}
	paths := make(map[string]string)
	for _, name := range names {
		for part := name; part != "."; part = filepath.ToSlash(filepath.Dir(part)) {
			key := strings.ToLower(part)
			if prior, ok := paths[key]; ok && prior != part && m.APIVersion != APIVersion {
				return VerifiedBundle{}, fmt.Errorf("case-conflicting plugin path %q", part)
			}
			paths[key] = part
		}
		for parent := filepath.ToSlash(filepath.Dir(name)); parent != "."; parent = filepath.ToSlash(filepath.Dir(parent)) {
			if _, exists := files[parent]; exists {
				return VerifiedBundle{}, fmt.Errorf("plugin member is both a file and an ancestor: %q", parent)
			}
		}
	}
	slices.Sort(names)
	digest := computeFilesDigest(names, files, "")
	var publisher string
	if sigRaw, signed := files[SignatureName]; signed {
		unsignedDigest := computeFilesDigest(names, files, SignatureName)
		publisher, err = verifySignatureEnvelope(sigRaw, unsignedDigest)
		if err != nil {
			return VerifiedBundle{}, err
		}
	}
	schema, err := compileSchema(m.ArgsSchema)
	if err != nil {
		return VerifiedBundle{}, fmt.Errorf("plugin %s argsSchema: %w", m.ID, err)
	}
	bundle := VerifiedBundle{Manifest: m, Digest: digest, Publisher: publisher, files: files, schema: schema}
	for i, example := range m.Examples {
		if example.Name == "" || example.Args == nil {
			return VerifiedBundle{}, fmt.Errorf("plugin %s example %d requires name and args", m.ID, i+1)
		}
		if err := bundle.Validate(example.Args); err != nil {
			return VerifiedBundle{}, fmt.Errorf("plugin %s example %d: %w", m.ID, i+1, err)
		}
	}
	return bundle, nil
}

func compileSchema(schema map[string]any) (*jsonschema.Schema, error) {
	if schema["type"] != "object" || schema["additionalProperties"] != false {
		return nil, fmt.Errorf("require type object and additionalProperties: false")
	}
	if err := checkSchemaReferences(schema); err != nil {
		return nil, err
	}
	raw, err := json.Marshal(schema)
	if err != nil {
		return nil, err
	}
	const name = "https://fleetkite.invalid/args.json"
	compiler := jsonschema.NewCompiler()
	compiler.Draft = jsonschema.Draft7
	compiler.LoadURL = func(string) (io.ReadCloser, error) { return nil, fmt.Errorf("external schema references are disabled") }
	if err := compiler.AddResource(name, bytes.NewReader(raw)); err != nil {
		return nil, err
	}
	return compiler.Compile(name)
}

func checkSchemaReferences(value any) error {
	switch v := value.(type) {
	case map[string]any:
		for key, child := range v {
			if s, ok := child.(string); ok {
				switch key {
				case "$ref":
					if !strings.HasPrefix(s, "#/") {
						return fmt.Errorf("only local JSON Schema references are supported")
					}
				case "$id":
					return fmt.Errorf("JSON Schema resource IDs are unsupported")
				case "$schema":
					if s != "http://json-schema.org/draft-07/schema#" {
						return fmt.Errorf("only JSON Schema Draft-07 is supported")
					}
				}
			}
			if err := checkSchemaReferences(child); err != nil {
				return err
			}
		}
	case []any:
		for _, child := range v {
			if err := checkSchemaReferences(child); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b VerifiedBundle) Validate(args map[string]any) error {
	_, err := b.validatedArgs(args)
	return err
}

// Retain the validated JSON for the guest. Re-encoding the caller's map can
// invoke a custom marshaler twice and deliver a different value to the plugin.
func (b VerifiedBundle) validatedArgs(args map[string]any) (json.RawMessage, error) {
	if b.schema == nil {
		return nil, errors.New("missing verified plugin schema")
	}
	if args == nil {
		args = map[string]any{}
	}
	raw, value, err := encodeJSONDomain(args)
	if err != nil {
		return nil, err
	}
	if err := b.schema.Validate(value); err != nil {
		return nil, err
	}
	return raw, nil
}

func (b VerifiedBundle) ValidateDraft(args map[string]any) error {
	if b.schema == nil {
		return errors.New("missing verified plugin schema")
	}
	hasTemplate := false
	for _, value := range args {
		hasTemplate = hasTemplate || containsTemplate(value)
	}
	if !hasTemplate {
		return b.Validate(args)
	}
	for _, name := range b.schema.Required {
		if _, ok := args[name]; !ok {
			return fmt.Errorf("missing required argument %q", name)
		}
	}
	for name, value := range args {
		child, ok := b.schema.Properties[name]
		if !ok {
			for pattern := range b.schema.PatternProperties {
				ok = ok || pattern.MatchString(name)
			}
			if !ok {
				return fmt.Errorf("unknown argument %q", name)
			}
		}
		if child != nil && !containsTemplate(value) {
			value, err := inJSONDomain(value)
			if err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
			if err := child.Validate(value); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	return nil
}

// PluginDraftIssue identifies an invalid editor value without exposing schema URLs.
type PluginDraftIssue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (b VerifiedBundle) DraftIssues(args map[string]any) []PluginDraftIssue {
	err := b.ValidateDraft(args)
	if err == nil {
		return []PluginDraftIssue{}
	}
	var validation *jsonschema.ValidationError
	if !errors.As(err, &validation) {
		return []PluginDraftIssue{{Message: err.Error()}}
	}
	issues := make([]PluginDraftIssue, 0)
	var visit func(*jsonschema.ValidationError)
	visit = func(node *jsonschema.ValidationError) {
		if len(issues) >= 8 {
			return
		}
		if len(node.Causes) == 0 {
			issues = append(issues, PluginDraftIssue{Path: node.InstanceLocation, Message: node.Message})
		}
		for _, child := range node.Causes {
			visit(child)
		}
	}
	visit(validation)
	return issues
}

func containsTemplate(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.Contains(v, "{{")
	case []any:
		return slices.ContainsFunc(v, containsTemplate)
	case map[string]any:
		for _, child := range v {
			if containsTemplate(child) {
				return true
			}
		}
	}
	return false
}

func (b VerifiedBundle) SensitiveArgs(args map[string]any) []string {
	var secrets []string
	all := make(map[string]bool)
	const maxVisits = 32768
	visits := 0
	truncated := false
	fallback := false
	var collect func(any)
	collect = func(value any) {
		if !fallback {
			visits++
			if visits > maxVisits {
				truncated = true
				return
			}
		}
		switch v := value.(type) {
		case string:
			if v != "" && !all[v] {
				all[v] = true
				secrets = append(secrets, v)
			}
		case []any:
			for _, child := range v {
				collect(child)
			}
		case map[string]any:
			for _, child := range v {
				collect(child)
			}
		}
	}

	patterns := make(map[string]*regexp.Regexp)
	var visit func(any, map[string]any, int)
	visit = func(value any, schema map[string]any, depth int) {
		if truncated || len(schema) == 0 {
			return
		}
		visits++
		if visits > maxVisits || depth > 64 {
			truncated = true
			return
		}
		ui, _ := schema["x-ui"].(map[string]any)
		if schema["x-sensitive"] == true || ui["widget"] == "password" {
			collect(value)
			return
		}
		if ref, _ := schema["$ref"].(string); strings.HasPrefix(ref, "#/") {
			part := b.Manifest.ArgsSchema
			for _, key := range strings.Split(ref[2:], "/") {
				key = strings.ReplaceAll(strings.ReplaceAll(key, "~1", "/"), "~0", "~")
				part, _ = part[key].(map[string]any)
			}
			visit(value, part, depth+1)
			return
		}
		childSchema := func(child any, fragment any) {
			object, _ := fragment.(map[string]any)
			visit(child, object, depth+1)
		}
		switch v := value.(type) {
		case []any:
			tuple, _ := schema["items"].([]any)
			for i, child := range v {
				if truncated {
					return
				}
				if tuple == nil {
					childSchema(child, schema["items"])
				} else if i < len(tuple) {
					childSchema(child, tuple[i])
				} else {
					childSchema(child, schema["additionalItems"])
				}
				childSchema(child, schema["contains"])
			}
		case map[string]any:
			properties, _ := schema["properties"].(map[string]any)
			patternProperties, _ := schema["patternProperties"].(map[string]any)
			for name, child := range v {
				if truncated {
					return
				}
				childSchema(name, schema["propertyNames"])
				prop, matched := properties[name]
				childSchema(child, prop)
				for pattern, annotation := range patternProperties {
					visits++
					if visits > maxVisits {
						truncated = true
						return
					}
					regex, known := patterns[pattern]
					if !known {
						regex, _ = regexp.Compile(pattern)
						patterns[pattern] = regex
					}
					if regex != nil && regex.MatchString(name) {
						matched = true
						childSchema(child, annotation)
					}
				}
				if !matched {
					childSchema(child, schema["additionalProperties"])
				}
			}
			dependencies, _ := schema["dependencies"].(map[string]any)
			for name, dependency := range dependencies {
				if _, exists := v[name]; exists {
					childSchema(value, dependency)
				}
			}
		}
		for _, keyword := range []string{"allOf", "anyOf", "oneOf"} {
			alternatives, _ := schema[keyword].([]any)
			for _, child := range alternatives {
				childSchema(value, child)
			}
		}
		childSchema(value, schema["then"])
		childSchema(value, schema["else"])
	}
	visit(args, b.Manifest.ArgsSchema, 0)
	if truncated {
		// Preserve redaction when a schema's recursion or branching exceeds its budget.
		fallback = true
		collect(args)
	}
	return secrets
}

func validAssetName(name string) bool {
	return len(name) <= 240 && assetName.MatchString(name)
}

func (b VerifiedBundle) readAsset(name string) (string, error) {
	if !validAssetName(name) {
		return "", fmt.Errorf("expected a relative assets/ path")
	}
	data, exists := b.files[name]
	if !exists || !utf8.Valid(data) || bytes.IndexByte(data, 0) >= 0 {
		return "", fmt.Errorf("asset is missing or is not UTF-8 text")
	}
	return string(data), nil
}
