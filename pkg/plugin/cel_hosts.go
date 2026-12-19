package plugin

import (
	"slices"
	"strings"
	"sync"

	"github.com/google/cel-go/common"
	"github.com/google/cel-go/common/ast"
	"github.com/google/cel-go/common/operators"
	"github.com/google/cel-go/common/types"
	"github.com/google/cel-go/parser"
)

const hostVarsIdent = "hostvars"

var getCELHostParser = sync.OnceValues(func() (*parser.Parser, error) {
	return parser.NewParser(parser.Macros(parser.AllMacros...))
})

// VariablesForCEL 返回供单个 CEL 表达式求值使用的变量副本。
// 表达式不含 hostvars 时直接跳过加载；当每一处 root hostvars 引用都是
// 静态字段选择或字符串常量索引时，仅按去重后的主机名调用 Lookup。
// 解析失败、动态索引、整表引用、宏或作用域遮蔽等无法证明安全的情况
// 一律回退到完整 hostvars。
func (vs *VariableStore) VariablesForCEL(expr string) map[string]any {
	if !strings.Contains(expr, hostVarsIdent) {
		values, _ := vs.actionVariables(false, false, nil)
		return values
	}
	includeHostVars, hosts := celHosts(expr)
	values, _ := vs.actionVariables(includeHostVars, false, hosts)
	return values
}

// celHosts 使用 cel-go 官方 parser 遍历 AST，提取可证明安全的静态主机名集合。
// 返回值含义：
//   - (false, nil)：AST 解析成功且不存在 root hostvars 引用或作用域歧义；
//   - (true, hosts)：所有 root hostvars 引用均可安全裁剪到去重后的 hosts；
//   - (true, nil)：无法证明安全，调用方应回退到完整 hostvars。
func celHosts(expr string) (includeHostVars bool, hosts []string) {
	p, err := getCELHostParser()
	if err != nil {
		return true, nil
	}
	parsed, errs := p.Parse(common.NewTextSource(expr))
	if errs != nil && len(errs.GetErrors()) > 0 {
		return true, nil
	}
	var collector celHostCollector
	if !collector.walk(parsed.Expr()) {
		return true, nil
	}
	if len(collector.hosts) == 0 {
		return false, nil
	}
	return true, collector.hosts
}

type celHostCollector struct {
	hosts []string
	seen  map[string]struct{}
}

func (c *celHostCollector) add(host string) {
	if len(c.hosts) == 0 {
		c.hosts = []string{host}
		return
	}
	if len(c.hosts) == 1 && c.hosts[0] == host {
		return
	}
	if c.seen == nil {
		c.seen = make(map[string]struct{}, 4)
		c.seen[c.hosts[0]] = struct{}{}
	}
	if _, ok := c.seen[host]; ok {
		return
	}
	c.seen[host] = struct{}{}
	c.hosts = append(c.hosts, host)
}

func isHostVarsIdent(expr ast.Expr) bool {
	return expr != nil && expr.Kind() == ast.IdentKind && expr.AsIdent() == hostVarsIdent
}

func (c *celHostCollector) walk(expr ast.Expr) bool {
	if expr == nil {
		return true
	}
	switch expr.Kind() {
	case ast.LiteralKind:
		return true
	case ast.IdentKind:
		// 仅在独立使用（整表引用、成员调用目标、宏迭代范围等）时会走到这里，
		// 静态字段选择与常量索引已在 SelectKind/CallKind 中提前消费。
		return expr.AsIdent() != hostVarsIdent && expr.AsIdent() != ".hostvars"
	case ast.SelectKind:
		// CEL also resolves flattened declarations such as hostvars.db.local.role.
		// Either db or db.local may be a host. Include every prefix so the
		// evaluator retains its normal precedence for overlapping names.
		var fields []string
		for expr.Kind() == ast.SelectKind {
			sel := expr.AsSelect()
			if len(fields) == 16 || sel.FieldName() == "" {
				return false
			}
			fields = append(fields, sel.FieldName())
			expr = sel.Operand()
		}
		if !isHostVarsIdent(expr) {
			return c.walk(expr)
		}
		slices.Reverse(fields)
		for i := range fields {
			c.add(strings.Join(fields[:i+1], "."))
		}
		return true
	case ast.CallKind:
		call := expr.AsCall()
		if !call.IsMemberFunction() && call.FunctionName() == operators.Index {
			args := call.Args()
			if len(args) == 2 && isHostVarsIdent(args[0]) {
				if args[1] == nil || args[1].Kind() != ast.LiteralKind {
					return false
				}
				host, ok := args[1].AsLiteral().(types.String)
				if !ok || host == "" {
					return false
				}
				c.add(string(host))
				return true
			}
		}
		if call.IsMemberFunction() && !c.walk(call.Target()) {
			return false
		}
		for _, arg := range call.Args() {
			if !c.walk(arg) {
				return false
			}
		}
		return true
	case ast.ListKind:
		for _, elem := range expr.AsList().Elements() {
			if !c.walk(elem) {
				return false
			}
		}
		return true
	case ast.MapKind:
		for _, entry := range expr.AsMap().Entries() {
			if entry.Kind() != ast.MapEntryKind {
				return false
			}
			me := entry.AsMapEntry()
			if !c.walk(me.Key()) || !c.walk(me.Value()) {
				return false
			}
		}
		return true
	case ast.StructKind:
		for _, field := range expr.AsStruct().Fields() {
			if field.Kind() != ast.StructFieldKind {
				return false
			}
			if !c.walk(field.AsStructField().Value()) {
				return false
			}
		}
		return true
	case ast.ComprehensionKind:
		comp := expr.AsComprehension()
		if comp.IterVar() == hostVarsIdent || comp.AccuVar() == hostVarsIdent {
			return false
		}
		return c.walk(comp.IterRange()) &&
			c.walk(comp.AccuInit()) &&
			c.walk(comp.LoopCondition()) &&
			c.walk(comp.LoopStep()) &&
			c.walk(comp.Result())
	default:
		// 未知节点保守回退到完整 hostvars。
		return false
	}
}
