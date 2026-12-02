package extension

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
	"maps"
	"net/netip"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	semverRange "github.com/Masterminds/semver/v3"
	"github.com/ipadroid/fleetkite/pkg/util"
	"github.com/pelletier/go-toml/v2"
	"golang.org/x/crypto/bcrypt"
	"gopkg.in/ini.v1"
	"gopkg.in/yaml.v3"
)

const (
	stdLimit      = 64 << 10
	templateLimit = 8192
)

// stdService 封装每个任务独立的 std.* 纯运算状态与校验边界。
type stdService struct {
	bcryptCalls atomic.Int32
}

type templateOptions struct {
	Engine     string   `json:"engine"`
	Delimiters []string `json:"delimiters"`
}

func checkStdStringLimit(values ...string) error {
	remaining := stdLimit
	for _, value := range values {
		if len(value) > remaining {
			return fmt.Errorf("plugin string arguments exceed 64 KiB")
		}
		remaining -= len(value)
	}
	return nil
}

func (s *stdService) yamlParse(source string) (any, error) {
	if err := checkStdStringLimit(source); err != nil {
		return nil, err
	}
	return parsePluginYAML(source)
}

func (s *stdService) yamlStringify(data any) (string, error) {
	raw, err := yaml.Marshal(data)
	return string(raw), err
}

func (s *stdService) tomlParse(source string) (any, error) {
	if err := checkStdStringLimit(source); err != nil {
		return nil, err
	}
	var data map[string]any
	if err := toml.Unmarshal([]byte(source), &data); err != nil {
		return nil, fmt.Errorf("invalid TOML document")
	}
	return inJSONDomain(data)
}

func (s *stdService) tomlStringify(data map[string]any) (string, error) {
	if data == nil {
		return "", fmt.Errorf("toml.stringify requires one JSON object")
	}
	normalized, ok := normalizeTOML(data).(map[string]any)
	if !ok {
		return "", fmt.Errorf("TOML does not support null")
	}
	raw, err := toml.Marshal(normalized)
	if err != nil {
		return "", fmt.Errorf("could not encode TOML")
	}
	return string(raw), nil
}

func (s *stdService) iniParse(source string) (map[string]map[string]string, error) {
	if err := checkStdStringLimit(source); err != nil {
		return nil, err
	}
	return parsePluginINI(source)
}

func (s *stdService) iniStringify(data map[string]map[string]string) (string, error) {
	if data == nil {
		return "", fmt.Errorf("ini.stringify requires sections with string-valued keys")
	}
	return stringifyPluginINI(data)
}

func (s *stdService) base64Encode(value string) (string, error) {
	if err := checkStdStringLimit(value); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString([]byte(value)), nil
}

func (s *stdService) base64Decode(value string) (string, error) {
	if err := checkStdStringLimit(value); err != nil {
		return "", err
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil {
		return "", fmt.Errorf("invalid base64")
	}
	if !utf8.Valid(raw) {
		return "", fmt.Errorf("decoded base64 must be UTF-8")
	}
	return string(raw), nil
}

func (s *stdService) bcrypt(password string) (string, error) {
	if s.bcryptCalls.Add(1) > 4 || len(password) == 0 || len(password) > 72 {
		return "", fmt.Errorf("bcrypt requires 1–72 bytes and at most 4 calls per task")
	}
	value, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(value), err
}

func (s *stdService) sha256Hex(value string) (string, error) {
	if err := checkStdStringLimit(value); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", sha256.Sum256([]byte(value))), nil
}

func (s *stdService) hmacSHA256Hex(key, message string) (string, error) {
	if err := checkStdStringLimit(key, message); err != nil {
		return "", err
	}
	mac := hmac.New(sha256.New, []byte(key))
	mac.Write([]byte(message))
	return hex.EncodeToString(mac.Sum(nil)), nil
}

func (s *stdService) semverSatisfies(versionText, constraintText string) (bool, error) {
	if err := checkStdStringLimit(versionText, constraintText); err != nil {
		return false, err
	}
	if len(versionText) > 256 || len(constraintText) > 1024 {
		return false, fmt.Errorf("SemVer input exceeds size limit")
	}
	version, err := semverRange.StrictNewVersion(versionText)
	if err != nil {
		return false, fmt.Errorf("invalid semantic version")
	}
	constraint, err := semverRange.NewConstraint(constraintText)
	if err != nil {
		return false, fmt.Errorf("invalid semantic version constraint")
	}
	return constraint.Check(version), nil
}

func (s *stdService) semverCompare(a, b string) (int, error) {
	if err := checkStdStringLimit(a, b); err != nil {
		return 0, err
	}
	if !validVersion(a) || !validVersion(b) {
		return 0, fmt.Errorf("expected two SemVer strings")
	}
	return CompareVersions(a, b), nil
}

func (s *stdService) netParseCIDR(cidr string) (string, error) {
	if err := checkStdStringLimit(cidr); err != nil {
		return "", err
	}
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		return "", fmt.Errorf("invalid CIDR prefix")
	}
	return prefix.Masked().String(), nil
}

func (s *stdService) netContains(cidr, target string) (bool, error) {
	if err := checkStdStringLimit(cidr, target); err != nil {
		return false, err
	}
	prefix, err := netip.ParsePrefix(cidr)
	if err != nil {
		return false, fmt.Errorf("invalid CIDR prefix")
	}
	ip, err := netip.ParseAddr(target)
	if err == nil {
		return prefix.Contains(ip), nil
	}
	other, err := netip.ParsePrefix(target)
	if err != nil {
		return false, fmt.Errorf("expected an IP address or CIDR prefix")
	}
	return prefix.Bits() <= other.Bits() && prefix.Contains(other.Masked().Addr()), nil
}

func (s *stdService) pathClean(p string) (string, error) {
	if err := checkStdStringLimit(p); err != nil {
		return "", err
	}
	return path.Clean(p), nil
}

func (s *stdService) pathJoin(parts []string) (string, error) {
	if parts == nil || len(parts) > 32 {
		return "", fmt.Errorf("invalid number of plugin arguments")
	}
	if err := checkStdStringLimit(parts...); err != nil {
		return "", err
	}
	return path.Join(parts...), nil
}

func (s *stdService) templateRender(source string, data map[string]any, opts templateOptions) (string, error) {
	if len(source) > templateLimit {
		return "", fmt.Errorf("template.render requires a template of at most 8 KiB and a JSON object")
	}
	if data == nil {
		return "", fmt.Errorf("template data must be a JSON object within 64 KiB")
	}
	if opts.Engine != "" && opts.Engine != "gotmpl" {
		return "", fmt.Errorf("template engine must be gotmpl")
	}
	return util.RenderPluginGoTemplate(source, data, opts.Delimiters)
}

func parsePluginYAML(source string) (any, error) {
	dec := yaml.NewDecoder(strings.NewReader(source))
	var root, extra yaml.Node
	if err := dec.Decode(&root); err != nil {
		return nil, fmt.Errorf("invalid YAML document")
	}
	if err := dec.Decode(&extra); err != io.EOF {
		return nil, fmt.Errorf("expected one YAML document")
	}
	if err := checkPluginYAML(&root, 0); err != nil {
		return nil, err
	}
	var value any
	if err := root.Decode(&value); err != nil {
		return nil, fmt.Errorf("invalid YAML value")
	}
	return inJSONDomain(value)
}

func checkPluginYAML(node *yaml.Node, depth int) error {
	if depth > 32 || node.Kind == yaml.AliasNode || node.ShortTag() == "!!merge" {
		return fmt.Errorf("YAML depth, aliases or merge keys exceed supported input")
	}
	for i, child := range node.Content {
		if node.Kind == yaml.MappingNode && i%2 == 0 && (child.Kind != yaml.ScalarNode || child.ShortTag() != "!!str") {
			return fmt.Errorf("YAML mapping keys must be strings")
		}
		if err := checkPluginYAML(child, depth+1); err != nil {
			return err
		}
	}
	return nil
}

// ValidateYAMLDocument applies the plugin YAML syntax and data-domain rules.
func ValidateYAMLDocument(source string) error {
	_, err := parsePluginYAML(source)
	return err
}

func normalizeTOML(value any) any {
	switch v := value.(type) {
	case float64:
		if integer := int64(v); v == float64(integer) {
			return integer
		}
	case map[string]any:
		for key, child := range v {
			v[key] = normalizeTOML(child)
			if v[key] == nil {
				return nil
			}
		}
	case []any:
		for index, child := range v {
			v[index] = normalizeTOML(child)
			if v[index] == nil {
				return nil
			}
		}
	}
	return value
}

var iniName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_. -]{0,127}$`)

func parsePluginINI(source string) (map[string]map[string]string, error) {
	config, err := ini.Load([]byte(source))
	if err != nil {
		return nil, fmt.Errorf("invalid INI document")
	}
	data := make(map[string]map[string]string)
	for _, section := range config.Sections() {
		if section.Name() == ini.DefaultSection && len(section.Keys()) == 0 {
			continue
		}
		keys := make(map[string]string)
		for _, key := range section.Keys() {
			keys[key.Name()] = key.Value()
		}
		data[section.Name()] = keys
	}
	return data, nil
}

func stringifyPluginINI(data map[string]map[string]string) (string, error) {
	config := ini.Empty()
	for _, name := range slices.Sorted(maps.Keys(data)) {
		if !iniName.MatchString(name) || name != strings.TrimSpace(name) || data[name] == nil {
			return "", fmt.Errorf("invalid INI section")
		}
		section, err := config.NewSection(name)
		if err != nil {
			return "", fmt.Errorf("invalid INI section")
		}
		for _, key := range slices.Sorted(maps.Keys(data[name])) {
			value := data[name][key]
			if !iniName.MatchString(key) || key != strings.TrimSpace(key) || strings.ContainsAny(value, "\x00\r\n") {
				return "", fmt.Errorf("invalid INI key or value")
			}
			if _, err := section.NewKey(key, value); err != nil {
				return "", fmt.Errorf("invalid INI key")
			}
		}
	}
	var output bytes.Buffer
	if _, err := config.WriteTo(&output); err != nil {
		return "", fmt.Errorf("could not encode INI")
	}
	return output.String(), nil
}
