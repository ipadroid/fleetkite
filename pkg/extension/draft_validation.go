package extension

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v5"
)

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
		// Delegate JSON equality (including 1 vs 1.0) and large-list hashing
		// to the same validator used at execution time.
		known := make([]any, 0, len(arr))
		for _, item := range arr {
			if !containsTemplate(item) {
				known = append(known, item)
			}
		}
		if uniqueDraftItems.Validate(known) != nil {
			res.mergeConjunctive(draftResult{status: draftInvalid,
				issues: []PluginDraftIssue{{Path: pointer, Message: "array items must be unique"}}})
		} else {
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

var uniqueDraftItems = jsonschema.MustCompileString("unique.json", `{"uniqueItems":true}`)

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

// ContainsDraftTemplate uses the same placeholder detection as ValidateDraft.
func ContainsDraftTemplate(value any) bool { return containsTemplate(value) }
