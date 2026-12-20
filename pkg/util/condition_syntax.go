package util

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common"
	"github.com/google/cel-go/ext"
)

var conditionParser = sync.OnceValues(func() (*cel.Env, error) {
	return cel.NewEnv(ext.Strings())
})

// ValidateConditionSyntax uses the runtime parser without binding variables,
// compiling programs or evaluating anything. Task controls go directly to CEL,
// unlike plugin arguments which are interpolated before invocation.
func ValidateConditionSyntax(condition string) error {
	if condition == "" {
		return nil
	}
	env, err := conditionParser()
	if err != nil {
		return errors.New("cannot initialize CEL parser")
	}
	parsed := transformInOperator(condition, nil)
	source := common.NewTextSource(parsed)
	_, issues := env.ParseSource(source)
	if issues == nil || len(issues.Errors()) == 0 {
		return nil
	}

	// The CEL diagnostic itself may contain secrets from the expression.
	loc := issues.Errors()[0].Location
	if loc == nil || loc.Line() < 1 {
		return errors.New("invalid CEL syntax")
	}
	offset, ok := source.LocationOffset(loc)
	hint := ""
	if ok {
		runes := []rune(parsed)
		i := int(offset)
		if i >= 0 && i < len(runes) && runes[i] == '=' &&
			(i == 0 || !strings.ContainsRune("=!<>", runes[i-1])) &&
			(i+1 == len(runes) || runes[i+1] != '=') {
			hint = "; use == for equality"
		} else if strings.HasPrefix(strings.TrimSpace(condition), "{{") {
			hint = "; use variable names directly in CEL"
		}
		if parsed != condition {
			original := originalConditionOffset(condition, i)
			loc, _ = common.NewTextSource(condition).OffsetLocation(int32(original))
		}
	}
	return fmt.Errorf("invalid CEL syntax at line %d, column %d%s", loc.Line(), loc.Column()+1, hint)
}

// With no runtime variables, only "path contains literal" is rewritten.
// Map offsets after each rewrite back to the original, including whitespace
// and newlines around contains. CEL columns count code points, not bytes.
func originalConditionOffset(condition string, offset int) int {
	last, original, parsed := 0, 0, 0
	for _, m := range celMembership.FindAllStringSubmatchIndex(condition, -1) {
		if m[6] < 0 {
			continue
		}
		prefix := utf8.RuneCountInString(condition[last:m[7]])
		original += prefix
		parsed += prefix
		if offset < parsed {
			break
		}
		if offset < parsed+len(".contains(") {
			return original
		}
		original += m[8] - m[7] // ASCII whitespace and the operator
		parsed += len(".contains(")
		literal := utf8.RuneCountInString(condition[m[8]:m[9]])
		if offset <= parsed+literal {
			break
		}
		original += literal
		parsed += literal + 1 // inserted closing parenthesis
		last = m[9]
	}
	return original + offset - parsed
}
