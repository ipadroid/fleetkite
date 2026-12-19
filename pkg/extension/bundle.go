package extension

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math/big"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
	_, err := b.draftIssues(args)
	return err
}

// PluginDraftIssue identifies an invalid editor value without exposing schema URLs.
type PluginDraftIssue struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

func (b VerifiedBundle) DraftIssues(args map[string]any) []PluginDraftIssue {
	issues, err := b.draftIssues(args)
	if err == nil {
		return []PluginDraftIssue{}
	}
	if len(issues) > 0 {
		return issues
	}
	return []PluginDraftIssue{{Message: err.Error()}}
}

const (
	maxDraftIssues = 8
	maxDraftDepth  = 128
	maxDraftVisits = 32768
)

type draftStatus uint8

const (
	draftValid draftStatus = iota
	draftInvalid
	draftUnknown
)

type draftResult struct {
	status draftStatus
	issues []PluginDraftIssue
}

type draftVisitKey struct {
	schema  *jsonschema.Schema
	pointer string
}

type draftState struct {
	active map[draftVisitKey]bool
	depth  int
	visits int
}

type draftValidationError struct {
	issues []PluginDraftIssue
}

func (e draftValidationError) Error() string {
	if len(e.issues) == 0 {
		return "invalid plugin draft arguments"
	}
	first := e.issues[0]
	if first.Path == "" {
		return first.Message
	}
	return first.Path + ": " + first.Message
}

func (b VerifiedBundle) draftIssues(args map[string]any) ([]PluginDraftIssue, error) {
	if b.schema == nil {
		return nil, errors.New("missing verified plugin schema")
	}
	if args == nil {
		args = map[string]any{}
	}
	_, normalized, err := encodeJSONDomain(args)
	if err != nil {
		return nil, err
	}
	if !containsTemplate(normalized) {
		if err := b.schema.Validate(normalized); err != nil {
			return extractValidationIssues("", err), err
		}
		return []PluginDraftIssue{}, nil
	}
	state := &draftState{active: make(map[draftVisitKey]bool)}
	res := validateDraftValue(b.schema, normalized, "", state)
	if res.status != draftInvalid {
		return []PluginDraftIssue{}, nil
	}
	issues := res.issues
	if len(issues) == 0 {
		issues = []PluginDraftIssue{{Message: "invalid plugin draft arguments"}}
	}
	return issues, draftValidationError{issues: issues}
}

func (r *draftResult) appendIssues(items ...PluginDraftIssue) {
	for _, item := range items {
		if len(r.issues) >= maxDraftIssues {
			return
		}
		r.issues = append(r.issues, item)
	}
}

func (r *draftResult) mergeConjunctive(other draftResult) {
	switch other.status {
	case draftInvalid:
		r.status = draftInvalid
		r.appendIssues(other.issues...)
	case draftUnknown:
		if r.status == draftValid {
			r.status = draftUnknown
		}
	}
}

func validateDraftValue(schema *jsonschema.Schema, value any, pointer string, state *draftState) draftResult {
	if schema == nil {
		return draftResult{status: draftValid}
	}
	state.visits++
	if state.visits > maxDraftVisits || state.depth > maxDraftDepth {
		return draftResult{status: draftUnknown}
	}
	key := draftVisitKey{schema: schema, pointer: pointer}
	if state.active[key] {
		// 避免循环 $ref 在同一实例路径上无限递归，未判定部分延迟到执行期校验。
		return draftResult{status: draftUnknown}
	}
	state.active[key] = true
	state.depth++
	defer func() {
		state.depth--
		delete(state.active, key)
	}()

	if schema.Always != nil {
		if *schema.Always {
			return draftResult{status: draftValid}
		}
		return draftResult{
			status: draftInvalid,
			issues: []PluginDraftIssue{{Path: pointer, Message: "value is disallowed by schema"}},
		}
	}
	if schema.Ref != nil {
		return validateDraftValue(schema.Ref, value, pointer, state)
	}
	if isTemplateString(value) {
		return draftResult{status: draftUnknown}
	}
	if !containsTemplate(value) {
		if err := schema.Validate(value); err != nil {
			return draftResult{
				status: draftInvalid,
				issues: extractValidationIssues(pointer, err),
			}
		}
		return draftResult{status: draftValid}
	}

	res := draftResult{status: draftValid}
	switch v := value.(type) {
	case map[string]any:
		res.mergeConjunctive(validateDraftObject(schema, v, pointer, state))
	case []any:
		res.mergeConjunctive(validateDraftArray(schema, v, pointer, state))
	default:
		return draftResult{status: draftUnknown}
	}
	res.mergeConjunctive(validateDraftCompound(schema, value, pointer, state))
	return res
}

func validateDraftObject(schema *jsonschema.Schema, obj map[string]any, pointer string, state *draftState) draftResult {
	res := draftResult{status: draftValid}
	if len(schema.Types) > 0 && !slices.Contains(schema.Types, "object") {
		return draftResult{
			status: draftInvalid,
			issues: []PluginDraftIssue{{Path: pointer, Message: fmt.Sprintf("expected %s, but got object", strings.Join(schema.Types, " or "))}},
		}
	}
	if len(schema.Constant) > 0 {
		if _, ok := schema.Constant[0].(map[string]any); !ok {
			return draftResult{
				status: draftInvalid,
				issues: []PluginDraftIssue{{Path: pointer, Message: "value does not match schema constant"}},
			}
		}
		res.status = draftUnknown
	}
	if len(schema.Enum) > 0 {
		hasObject := false
		for _, candidate := range schema.Enum {
			if _, ok := candidate.(map[string]any); ok {
				hasObject = true
				break
			}
		}
		if !hasObject {
			return draftResult{
				status: draftInvalid,
				issues: []PluginDraftIssue{{Path: pointer, Message: "value is not allowed by schema enum"}},
			}
		}
		res.status = draftUnknown
	}

	keys := make([]string, 0, len(obj))
	hasTemplateKey := false
	for name := range obj {
		keys = append(keys, name)
		if isTemplateString(name) {
			hasTemplateKey = true
		}
	}
	slices.Sort(keys)

	if hasTemplateKey {
		res.mergeConjunctive(draftResult{status: draftUnknown})
	} else {
		if schema.MinProperties >= 0 && len(obj) < schema.MinProperties {
			res.mergeConjunctive(draftResult{
				status: draftInvalid,
				issues: []PluginDraftIssue{{Path: pointer, Message: fmt.Sprintf("minimum %d properties required, but found %d properties", schema.MinProperties, len(obj))}},
			})
		}
		if schema.MaxProperties >= 0 && len(obj) > schema.MaxProperties {
			res.mergeConjunctive(draftResult{
				status: draftInvalid,
				issues: []PluginDraftIssue{{Path: pointer, Message: fmt.Sprintf("maximum %d properties allowed, but found %d properties", schema.MaxProperties, len(obj))}},
			})
		}
		for _, req := range schema.Required {
			if _, ok := obj[req]; !ok {
				res.mergeConjunctive(draftResult{
					status: draftInvalid,
					issues: []PluginDraftIssue{{Path: pointer, Message: fmt.Sprintf("missing required argument %q", req)}},
				})
			}
		}
	}

	patterns := sortedPatternEntries(schema.PatternProperties)
	for _, name := range keys {
		childPtr := joinJSONPointer(pointer, "/"+escapeJSONPointer(name))
		if isTemplateString(name) {
			// 模板键在执行期才确定名称，无法提前判定其属性约束。
			res.mergeConjunctive(draftResult{status: draftUnknown})
			continue
		}
		if schema.PropertyNames != nil {
			res.mergeConjunctive(validateDraftValue(schema.PropertyNames, name, childPtr, state))
		}
		childValue := obj[name]
		matched := false
		if propSchema, ok := schema.Properties[name]; ok {
			matched = true
			res.mergeConjunctive(validateDraftValue(propSchema, childValue, childPtr, state))
		}
		for _, entry := range patterns {
			if entry.pattern.MatchString(name) {
				matched = true
				res.mergeConjunctive(validateDraftValue(entry.schema, childValue, childPtr, state))
			}
		}
		if !matched {
			switch ap := schema.AdditionalProperties.(type) {
			case bool:
				if !ap {
					res.mergeConjunctive(draftResult{
						status: draftInvalid,
						issues: []PluginDraftIssue{{Path: childPtr, Message: fmt.Sprintf("unknown argument %q", name)}},
					})
				}
			case *jsonschema.Schema:
				res.mergeConjunctive(validateDraftValue(ap, childValue, childPtr, state))
			}
		}
	}

	if len(schema.Dependencies) > 0 {
		depNames := make([]string, 0, len(schema.Dependencies))
		for name := range schema.Dependencies {
			depNames = append(depNames, name)
		}
		slices.Sort(depNames)
		for _, name := range depNames {
			if _, exists := obj[name]; !exists {
				if hasTemplateKey {
					res.mergeConjunctive(draftResult{status: draftUnknown})
				}
				continue
			}
			switch dep := schema.Dependencies[name].(type) {
			case []string:
				if hasTemplateKey {
					res.mergeConjunctive(draftResult{status: draftUnknown})
					continue
				}
				for _, req := range dep {
					if _, ok := obj[req]; !ok {
						res.mergeConjunctive(draftResult{
							status: draftInvalid,
							issues: []PluginDraftIssue{{Path: pointer, Message: fmt.Sprintf("property %q depends on missing required property %q", name, req)}},
						})
					}
				}
			case *jsonschema.Schema:
				res.mergeConjunctive(validateDraftValue(dep, obj, pointer, state))
			}
		}
	}
	return res
}

func validateDraftArray(schema *jsonschema.Schema, arr []any, pointer string, state *draftState) draftResult {
	res := draftResult{status: draftValid}
	if len(schema.Types) > 0 && !slices.Contains(schema.Types, "array") {
		return draftResult{
			status: draftInvalid,
			issues: []PluginDraftIssue{{Path: pointer, Message: fmt.Sprintf("expected %s, but got array", strings.Join(schema.Types, " or "))}},
		}
	}
	if len(schema.Constant) > 0 {
		if _, ok := schema.Constant[0].([]any); !ok {
			return draftResult{
				status: draftInvalid,
				issues: []PluginDraftIssue{{Path: pointer, Message: "value does not match schema constant"}},
			}
		}
		res.status = draftUnknown
	}
	if len(schema.Enum) > 0 {
		hasArray := false
		for _, candidate := range schema.Enum {
			if _, ok := candidate.([]any); ok {
				hasArray = true
				break
			}
		}
		if !hasArray {
			return draftResult{
				status: draftInvalid,
				issues: []PluginDraftIssue{{Path: pointer, Message: "value is not allowed by schema enum"}},
			}
		}
		res.status = draftUnknown
	}
	if schema.MinItems >= 0 && len(arr) < schema.MinItems {
		res.mergeConjunctive(draftResult{
			status: draftInvalid,
			issues: []PluginDraftIssue{{Path: pointer, Message: fmt.Sprintf("minimum %d items required, but found %d items", schema.MinItems, len(arr))}},
		})
	}
	if schema.MaxItems >= 0 && len(arr) > schema.MaxItems {
		res.mergeConjunctive(draftResult{
			status: draftInvalid,
			issues: []PluginDraftIssue{{Path: pointer, Message: fmt.Sprintf("maximum %d items allowed, but found %d items", schema.MaxItems, len(arr))}},
		})
	}
	switch items := schema.Items.(type) {
	case *jsonschema.Schema:
		for i, item := range arr {
			res.mergeConjunctive(validateDraftValue(items, item, joinJSONPointer(pointer, "/"+strconv.Itoa(i)), state))
		}
	case []*jsonschema.Schema:
		for i, item := range arr {
			itemPtr := joinJSONPointer(pointer, "/"+strconv.Itoa(i))
			if i < len(items) {
				res.mergeConjunctive(validateDraftValue(items[i], item, itemPtr, state))
				continue
			}
			switch ai := schema.AdditionalItems.(type) {
			case bool:
				if !ai {
					res.mergeConjunctive(draftResult{
						status: draftInvalid,
						issues: []PluginDraftIssue{{Path: itemPtr, Message: "additional array item is not allowed"}},
					})
				}
			case *jsonschema.Schema:
				res.mergeConjunctive(validateDraftValue(ai, item, itemPtr, state))
			}
		}
	}
	if schema.Contains != nil {
		containsValid := false
		containsUnknown := false
		for i, item := range arr {
			itemRes := validateDraftValue(schema.Contains, item, joinJSONPointer(pointer, "/"+strconv.Itoa(i)), state)
			if itemRes.status == draftValid {
				containsValid = true
				break
			}
			if itemRes.status == draftUnknown {
				containsUnknown = true
			}
		}
		if !containsValid {
			if containsUnknown {
				res.mergeConjunctive(draftResult{status: draftUnknown})
			} else {
				res.mergeConjunctive(draftResult{
					status: draftInvalid,
					issues: []PluginDraftIssue{{Path: pointer, Message: "array does not contain any matching item"}},
				})
			}
		}
	}
	if schema.UniqueItems {
		duplicate := false
		for i := range arr {
			if containsTemplate(arr[i]) {
				continue
			}
			for j := i + 1; j < len(arr); j++ {
				if containsTemplate(arr[j]) {
					continue
				}
				if jsonValuesEqual(arr[i], arr[j]) {
					duplicate = true
					res.mergeConjunctive(draftResult{
						status: draftInvalid,
						issues: []PluginDraftIssue{{Path: pointer, Message: fmt.Sprintf("items at index %d and %d are equal", i, j)}},
					})
					break
				}
			}
			if duplicate {
				break
			}
		}
		if !duplicate {
			// 数组含模板元素时，渲染后可能与已知元素重复，延迟到执行期判定。
			res.mergeConjunctive(draftResult{status: draftUnknown})
		}
	}
	return res
}

func validateDraftCompound(schema *jsonschema.Schema, value any, pointer string, state *draftState) draftResult {
	res := draftResult{status: draftValid}
	for _, sub := range schema.AllOf {
		res.mergeConjunctive(validateDraftValue(sub, value, pointer, state))
	}
	if len(schema.AnyOf) > 0 {
		hasValid := false
		hasUnknown := false
		var firstIssues []PluginDraftIssue
		for _, sub := range schema.AnyOf {
			subRes := validateDraftValue(sub, value, pointer, state)
			switch subRes.status {
			case draftValid:
				hasValid = true
			case draftUnknown:
				hasUnknown = true
			case draftInvalid:
				if len(firstIssues) == 0 {
					firstIssues = subRes.issues
				}
			}
			if hasValid {
				break
			}
		}
		if !hasValid {
			if hasUnknown {
				res.mergeConjunctive(draftResult{status: draftUnknown})
			} else {
				branch := draftResult{status: draftInvalid}
				branch.appendIssues(PluginDraftIssue{Path: pointer, Message: "value does not match any allowed schema branch"})
				branch.appendIssues(firstIssues...)
				res.mergeConjunctive(branch)
			}
		}
	}
	if len(schema.OneOf) > 0 {
		validCount := 0
		unknownCount := 0
		var firstIssues []PluginDraftIssue
		for _, sub := range schema.OneOf {
			subRes := validateDraftValue(sub, value, pointer, state)
			switch subRes.status {
			case draftValid:
				validCount++
			case draftUnknown:
				unknownCount++
			case draftInvalid:
				if len(firstIssues) == 0 {
					firstIssues = subRes.issues
				}
			}
		}
		switch {
		case validCount > 1:
			res.mergeConjunctive(draftResult{
				status: draftInvalid,
				issues: []PluginDraftIssue{{Path: pointer, Message: "value matches more than one mutually exclusive schema branch"}},
			})
		case validCount == 1 && unknownCount == 0:
			// 恰好匹配一个分支。
		case validCount == 0 && unknownCount == 0:
			branch := draftResult{status: draftInvalid}
			branch.appendIssues(PluginDraftIssue{Path: pointer, Message: "value does not match any mutually exclusive schema branch"})
			branch.appendIssues(firstIssues...)
			res.mergeConjunctive(branch)
		default:
			res.mergeConjunctive(draftResult{status: draftUnknown})
		}
	}
	if schema.Not != nil {
		notRes := validateDraftValue(schema.Not, value, pointer, state)
		switch notRes.status {
		case draftValid:
			res.mergeConjunctive(draftResult{
				status: draftInvalid,
				issues: []PluginDraftIssue{{Path: pointer, Message: "value must not match negated schema"}},
			})
		case draftUnknown:
			res.mergeConjunctive(draftResult{status: draftUnknown})
		}
	}
	if schema.If != nil {
		condRes := validateDraftValue(schema.If, value, pointer, state)
		switch condRes.status {
		case draftValid:
			if schema.Then != nil {
				res.mergeConjunctive(validateDraftValue(schema.Then, value, pointer, state))
			}
		case draftInvalid:
			if schema.Else != nil {
				res.mergeConjunctive(validateDraftValue(schema.Else, value, pointer, state))
			}
		case draftUnknown:
			if schema.Then != nil && schema.Else != nil {
				thenRes := validateDraftValue(schema.Then, value, pointer, state)
				elseRes := validateDraftValue(schema.Else, value, pointer, state)
				if thenRes.status == draftInvalid && elseRes.status == draftInvalid {
					branch := draftResult{status: draftInvalid}
					branch.appendIssues(PluginDraftIssue{Path: pointer, Message: "value violates both conditional branches"})
					branch.appendIssues(thenRes.issues...)
					res.mergeConjunctive(branch)
					break
				}
				if thenRes.status == draftValid && elseRes.status == draftValid {
					break
				}
			}
			res.mergeConjunctive(draftResult{status: draftUnknown})
		}
	}
	return res
}

type patternSchemaEntry struct {
	pattern *regexp.Regexp
	schema  *jsonschema.Schema
}

func sortedPatternEntries(patterns map[*regexp.Regexp]*jsonschema.Schema) []patternSchemaEntry {
	if len(patterns) == 0 {
		return nil
	}
	entries := make([]patternSchemaEntry, 0, len(patterns))
	for pattern, schema := range patterns {
		entries = append(entries, patternSchemaEntry{pattern: pattern, schema: schema})
	}
	slices.SortFunc(entries, func(a, b patternSchemaEntry) int {
		return strings.Compare(a.pattern.String(), b.pattern.String())
	})
	return entries
}

func extractValidationIssues(prefix string, err error) []PluginDraftIssue {
	var validation *jsonschema.ValidationError
	if !errors.As(err, &validation) {
		return []PluginDraftIssue{{Path: prefix, Message: err.Error()}}
	}
	issues := make([]PluginDraftIssue, 0)
	var visit func(*jsonschema.ValidationError)
	visit = func(node *jsonschema.ValidationError) {
		if len(issues) >= maxDraftIssues {
			return
		}
		if len(node.Causes) == 0 {
			issues = append(issues, PluginDraftIssue{
				Path:    joinJSONPointer(prefix, node.InstanceLocation),
				Message: node.Message,
			})
		}
		for _, child := range node.Causes {
			visit(child)
		}
	}
	visit(validation)
	return issues
}

func joinJSONPointer(prefix, part string) string {
	if prefix == "" {
		if part == "" || strings.HasPrefix(part, "/") {
			return part
		}
		return "/" + part
	}
	if part == "" {
		return prefix
	}
	if strings.HasPrefix(part, "/") {
		return prefix + part
	}
	return prefix + "/" + part
}

func escapeJSONPointer(token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	return strings.ReplaceAll(token, "/", "~1")
}

func jsonValuesEqual(a, b any) bool {
	switch av := a.(type) {
	case nil:
		return b == nil
	case bool:
		bv, ok := b.(bool)
		return ok && av == bv
	case string:
		bv, ok := b.(string)
		return ok && av == bv
	case json.Number:
		bv, ok := b.(json.Number)
		if !ok {
			return false
		}
		ar, ok1 := new(big.Rat).SetString(av.String())
		br, ok2 := new(big.Rat).SetString(bv.String())
		return ok1 && ok2 && ar.Cmp(br) == 0
	case []any:
		bv, ok := b.([]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for i := range av {
			if !jsonValuesEqual(av[i], bv[i]) {
				return false
			}
		}
		return true
	case map[string]any:
		bv, ok := b.(map[string]any)
		if !ok || len(av) != len(bv) {
			return false
		}
		for k, val := range av {
			other, exists := bv[k]
			if !exists || !jsonValuesEqual(val, other) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func isTemplateString(value any) bool {
	s, ok := value.(string)
	return ok && strings.Contains(s, "{{")
}

func containsTemplate(value any) bool {
	switch v := value.(type) {
	case string:
		return strings.Contains(v, "{{")
	case []any:
		return slices.ContainsFunc(v, containsTemplate)
	case map[string]any:
		for key, child := range v {
			if strings.Contains(key, "{{") || containsTemplate(child) {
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
