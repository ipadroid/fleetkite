package auditplan

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/google/cel-go/cel"
	"github.com/google/cel-go/common/types"
)

const (
	// maxConditionLength bounds the expression before parsing to keep compile
	// and evaluation work small. Length is measured in bytes.
	maxConditionLength = 4096
	// maxConditionNesting keeps parser recursion below the cel-go default.
	maxConditionNesting = 128
	// maxConditionEvalCost bounds runtime work including comprehensions.
	maxConditionEvalCost = 10000
)

var (
	errConditionTooLong       = errors.New("condition expression is too long")
	errConditionEmpty         = errors.New("condition expression must not be empty")
	errConditionEnvironment   = errors.New("cannot initialize condition environment")
	errConditionInvalid       = errors.New("invalid condition expression")
	errConditionResultType    = errors.New("condition expression must evaluate to a boolean")
	errConditionProgram       = errors.New("cannot prepare condition evaluation")
	errConditionNotReady      = errors.New("condition is not initialized")
	errConditionContextNeeded = errors.New("condition evaluation requires a context")
	errConditionEvalFailed    = errors.New("condition evaluation failed")
	errConditionCostExceeded  = errors.New("condition evaluation cost limit exceeded")
	errConditionResultNotBool = errors.New("condition result must be a boolean")
)

// Condition is a compiled condition expression. It is immutable and safe for
// concurrent evaluation.
type Condition struct {
	program cel.Program
	binding string
}

// CompilePassWhen compiles an expression that may only read plugin data through
// the result map binding. The static output must be bool or dyn; dyn results are
// checked to be real booleans at evaluation time.
func CompilePassWhen(expression string) (*Condition, error) {
	return compileCondition(expression, "result")
}

func compileCondition(expression, binding string) (*Condition, error) {
	if len(expression) > maxConditionLength {
		return nil, errConditionTooLong
	}
	if strings.TrimSpace(expression) == "" {
		return nil, errConditionEmpty
	}
	// Check even quoted literals. A leftover interpolation would otherwise
	// compile as a constant and silently turn a missing input into a risk.
	if containsTemplate(expression) {
		return nil, errConditionInvalid
	}

	env, err := cel.NewEnv(
		cel.Variable(binding, cel.MapType(cel.StringType, cel.DynType)),
		cel.ParserExpressionSizeLimit(maxConditionLength),
		cel.ParserRecursionLimit(maxConditionNesting),
	)
	if err != nil {
		return nil, errConditionEnvironment
	}

	ast, issues := env.Compile(expression)
	if issues != nil && issues.Err() != nil {
		return nil, conditionCompileError(issues)
	}
	if ast == nil {
		return nil, errConditionInvalid
	}
	out := ast.OutputType()
	if out == nil || (!out.IsExactType(cel.BoolType) && !out.IsExactType(cel.DynType)) {
		return nil, errConditionResultType
	}

	program, err := env.Program(ast,
		cel.CostLimit(maxConditionEvalCost),
		cel.InterruptCheckFrequency(1),
	)
	if err != nil || program == nil {
		return nil, errConditionProgram
	}
	return &Condition{program: program, binding: binding}, nil
}

// conditionCompileError reports only a safe location. CEL diagnostics can
// include expression source and identifiers, so their messages are discarded.
func conditionCompileError(issues *cel.Issues) error {
	for _, issue := range issues.Errors() {
		if issue == nil || issue.Location == nil {
			continue
		}
		line := int(issue.Location.Line())
		column := int(issue.Location.Column()) + 1
		if line > 0 && column > 0 {
			return fmt.Errorf("%w at line %d, column %d", errConditionInvalid, line, column)
		}
	}
	return errConditionInvalid
}

// Evaluate evaluates the compiled condition with data bound to its single input. It
// short-circuits through CEL evaluation, enforces the runtime cost limit, and
// honors context cancellation. Errors never include expression source, field
// names, or data values.
func (c *Condition) Evaluate(ctx context.Context, data map[string]any) (bool, error) {
	if c == nil || c.program == nil {
		return false, errConditionNotReady
	}
	if ctx == nil {
		return false, errConditionContextNeeded
	}
	if err := ctx.Err(); err != nil {
		return false, fmt.Errorf("condition evaluation interrupted: %w", err)
	}
	if data == nil {
		data = map[string]any{}
	}

	out, details, err := c.program.ContextEval(ctx, map[string]any{c.binding: data})
	if ctxErr := ctx.Err(); ctxErr != nil {
		return false, fmt.Errorf("condition evaluation interrupted: %w", ctxErr)
	}
	if err != nil || out == nil || types.IsError(out) {
		if details != nil {
			if cost := details.ActualCost(); cost != nil && *cost > maxConditionEvalCost {
				return false, errConditionCostExceeded
			}
		}
		return false, errConditionEvalFailed
	}

	value, ok := out.(types.Bool)
	if !ok {
		return false, errConditionResultNotBool
	}
	return bool(value), nil
}
