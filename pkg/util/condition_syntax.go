package util

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/ext"
)

const (
	invalidCELSyntaxFormat = "invalid CEL syntax at line %d, column %d"
	singleEqualsHint       = "; use == for equality"
)

// ValidateConditionSyntax parses a CEL condition without compiling or
// evaluating it. Empty conditions are valid. Template placeholders outside
// CEL strings and comments are allowed because they may be rendered before
// evaluation; braces inside literals or comments do not grant that allowance.
func ValidateConditionSyntax(condition string) error {
	if condition == "" {
		return nil
	}

	scan := scanConditionSyntax(condition)
	transformed := transformInOperator(condition, nil)

	env, err := cel.NewEnv(ext.Strings())
	if err != nil {
		return newConditionSyntaxError(1, 1, false)
	}
	_, issues := env.Parse(transformed)
	if issues == nil || issues.Err() == nil {
		return nil
	}

	if scan.hasTemplate {
		if scan.singleEquals >= 0 {
			line, column := lineColumnAtByteOffset(condition, scan.singleEquals)
			return newConditionSyntaxError(line, column, true)
		}
		return nil
	}

	line, column := 1, 1
	if errs := issues.Errors(); len(errs) > 0 && errs[0].Location != nil {
		loc := errs[0].Location
		line, column = loc.Line(), loc.Column()+1
		if spans := containsTransformSpans(condition); len(spans) > 0 {
			transformedRunes := []rune(transformed)
			offset := runeOffsetAtLineColumn(transformedRunes, loc.Line(), loc.Column())
			originalOffset := mapTransformedRuneOffset(offset, spans)
			line, column = lineColumnAtRuneOffset([]rune(condition), originalOffset)
		}
	}
	return newConditionSyntaxError(line, column, scan.singleEquals >= 0)
}

func newConditionSyntaxError(line, column int, singleEquals bool) error {
	if line < 1 {
		line = 1
	}
	if column < 1 {
		column = 1
	}
	message := fmt.Sprintf(invalidCELSyntaxFormat, line, column)
	if singleEquals {
		message += singleEqualsHint
	}
	return errors.New(message)
}

type conditionSyntaxScan struct {
	hasTemplate  bool
	singleEquals int
}

func scanConditionSyntax(condition string) conditionSyntaxScan {
	result := conditionSyntaxScan{singleEquals: -1}
	for i := 0; i < len(condition); {
		switch {
		case condition[i] == '/' && i+1 < len(condition) && condition[i+1] == '/':
			i += 2
			for i < len(condition) && condition[i] != '\n' {
				i++
			}
		case condition[i] == '\'' || condition[i] == '"':
			i = skipCELString(condition, i)
		case condition[i] == '{' && i+1 < len(condition) && condition[i+1] == '{':
			if end, ok := templatePlaceholderEnd(condition, i); ok {
				result.hasTemplate = true
				i = end
			} else {
				i++
			}
		case condition[i] == '=':
			if i+1 < len(condition) && condition[i+1] == '=' {
				i += 2
				continue
			}
			if result.singleEquals < 0 {
				result.singleEquals = i
			}
			i++
		case (condition[i] == '!' || condition[i] == '<' || condition[i] == '>') &&
			i+1 < len(condition) && condition[i+1] == '=':
			i += 2
		default:
			i++
		}
	}
	return result
}

// templatePlaceholderEnd returns the byte offset just past a closed {{ ... }}
// placeholder. Unclosed braces are left to the CEL parser to report.
func templatePlaceholderEnd(condition string, start int) (int, bool) {
	rel := strings.Index(condition[start+2:], "}}")
	if rel <= 0 {
		return 0, false
	}
	return start + 2 + rel + 2, true
}

func skipCELString(condition string, quote int) int {
	raw := celStringIsRaw(condition, quote)
	q := condition[quote]
	if quote+2 < len(condition) && condition[quote+1] == q && condition[quote+2] == q {
		for i := quote + 3; i < len(condition); {
			if !raw && condition[i] == '\\' {
				i += 2
				continue
			}
			if condition[i] == q && i+2 < len(condition) && condition[i+1] == q && condition[i+2] == q {
				return i + 3
			}
			i++
		}
		return len(condition)
	}
	for i := quote + 1; i < len(condition); {
		c := condition[i]
		if !raw && c == '\\' {
			i += 2
			continue
		}
		if c == q {
			return i + 1
		}
		if c == '\n' || c == '\r' {
			return i
		}
		i++
	}
	return len(condition)
}

func celStringIsRaw(condition string, quote int) bool {
	j := quote - 1
	if j < 0 {
		return false
	}
	raw := false
	switch condition[j] {
	case 'r', 'R':
		raw = true
		j--
		if j >= 0 && (condition[j] == 'b' || condition[j] == 'B') {
			j--
		}
	case 'b', 'B':
		if j-1 >= 0 && (condition[j-1] == 'r' || condition[j-1] == 'R') {
			raw = true
			j -= 2
		} else {
			return false
		}
	default:
		return false
	}
	if j >= 0 && isCELIdentChar(condition[j]) {
		return false
	}
	return raw
}

func isCELIdentChar(c byte) bool {
	return c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
}

type runeSpan struct {
	start int
	end   int
}

// containsTransformSpans mirrors the spans rewritten by transformInOperator
// when evaluated without an environment: only receiver contains literal.
func containsTransformSpans(condition string) []runeSpan {
	if !strings.Contains(condition, "in") || !strings.ContainsAny(condition, "'\"") {
		return nil
	}
	var spans []runeSpan
	for _, m := range celMembership.FindAllStringSubmatchIndex(condition, -1) {
		if m[6] < 0 {
			continue
		}
		spans = append(spans, runeSpan{
			start: utf8.RuneCountInString(condition[:m[0]]),
			end:   utf8.RuneCountInString(condition[:m[1]]),
		})
	}
	return spans
}

// mapTransformedRuneOffset maps an offset in the transformed expression back
// to the original. Each receiver contains literal rewrite inserts one ')'.
func mapTransformedRuneOffset(offset int, spans []runeSpan) int {
	delta := 0
	for _, span := range spans {
		transformedStart := span.start + delta
		transformedEnd := span.end + delta + 1
		if offset < transformedStart {
			return offset - delta
		}
		if offset < transformedEnd {
			mapped := offset - delta
			if mapped > span.end {
				mapped = span.end
			}
			return mapped
		}
		delta++
	}
	return offset - delta
}

func runeOffsetAtLineColumn(text []rune, line, column int) int {
	if line < 1 {
		line = 1
	}
	if column < 0 {
		column = 0
	}
	offset := 0
	for currentLine := 1; currentLine < line && offset < len(text); offset++ {
		if text[offset] == '\n' {
			currentLine++
		}
	}
	offset += column
	if offset > len(text) {
		offset = len(text)
	}
	return offset
}

func lineColumnAtByteOffset(text string, byteOffset int) (int, int) {
	if byteOffset < 0 {
		byteOffset = 0
	}
	if byteOffset > len(text) {
		byteOffset = len(text)
	}
	return lineColumnAtRuneOffset([]rune(text), utf8.RuneCountInString(text[:byteOffset]))
}

func lineColumnAtRuneOffset(text []rune, offset int) (int, int) {
	if offset < 0 {
		offset = 0
	}
	if offset > len(text) {
		offset = len(text)
	}
	line, column := 1, 1
	for i := 0; i < offset; i++ {
		if text[i] == '\n' {
			line++
			column = 1
		} else {
			column++
		}
	}
	return line, column
}
