package signozstanzahelper

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"math/big"
	"regexp"
	"slices"
	"strconv"
	"strings"

	baseplate "github.com/SigNoz/baseplate.go/expr"
	"github.com/expr-lang/expr/ast"
)

const (
	filterFieldFunc    = "__filter_field"
	filterExistsFunc   = "__filter_exists"
	filterEqualFunc    = "__filter_equal"
	filterCompareFunc  = "__filter_compare"
	filterContainsFunc = "__filter_contains"
	filterMatchesFunc  = "__filter_matches"
	filterInFunc       = "__filter_in"
)

// CompileFilter compiles a filter written in the baseplate dialect, such as
// `resource.service.name = 'nginx' AND body CONTAINS 'timeout'`, and reports
// whether it reads fields inside body. Its comparisons behave as in the SigNoz
// explorer: a missing field matches only negated comparisons, values are compared
// as the type of the literal, CONTAINS ignores case, and so does REGEXP on the
// whole body. The program runs against the env of RunWithExprEnv.
func CompileFilter(filter string) (*baseplate.Program, bool, error) {
	patcher := &filterPatcher{}
	program, err := baseplate.Compile(filter, baseplate.Untyped().FlatKeys("resource", "attribute").Patch(patcher))
	if err := errors.Join(append(patcher.errs, err)...); err != nil {
		return nil, false, err
	}

	return program, patcher.foundBodyFieldRef, nil
}

type filterPatcher struct {
	foundBodyFieldRef bool
	errs              []error
}

func (p *filterPatcher) Visit(node *ast.Node) {
	binary, ok := (*node).(*ast.BinaryNode)
	if !ok {
		return
	}
	if !slices.Contains([]string{"==", "!=", "<", "<=", ">", ">=", "contains", "matches", "in"}, binary.Operator) {
		return
	}
	root, path, ok := fieldPath(binary.Left)
	if !ok {
		return
	}

	field := p.field(root, path)
	_, isNil := binary.Right.(*ast.NilNode)

	switch {
	case isNil && binary.Operator == "!=":
		ast.Patch(node, call(filterExistsFunc, field))
	case isNil && binary.Operator == "==":
		ast.Patch(node, not(call(filterExistsFunc, field)))
	case binary.Operator == "==":
		ast.Patch(node, call(filterEqualFunc, field, binary.Right))
	case binary.Operator == "!=":
		ast.Patch(node, not(call(filterEqualFunc, field, binary.Right)))
	case binary.Operator == "contains":
		ast.Patch(node, call(filterContainsFunc, field, binary.Right))
	case binary.Operator == "in":
		ast.Patch(node, call(filterInFunc, field, binary.Right))
	case binary.Operator == "matches":
		pattern, ok := binary.Right.(*ast.StringNode)
		if !ok {
			p.errs = append(p.errs, errors.New("REGEXP needs a quoted pattern"))
			return
		}
		flags := ""
		if root == "body" && len(path) == 0 {
			flags = "(?i)"
		}
		compiled, err := regexp.Compile(flags + pattern.Value)
		if err != nil {
			p.errs = append(p.errs, fmt.Errorf("invalid REGEXP pattern %q: %w", pattern.Value, err))
			return
		}
		ast.Patch(node, call(filterMatchesFunc, field, &ast.ConstantNode{Value: compiled}))
	default:
		ast.Patch(node, call(filterCompareFunc, &ast.StringNode{Value: binary.Operator}, field, binary.Right))
	}
}

func (p *filterPatcher) field(root string, path []string) ast.Node {
	switch {
	case root == "attribute":
		root = "attributes"
	case root == "body" && len(path) > 0:
		root = "body_map"
		p.foundBodyFieldRef = true
	}

	if len(path) == 0 {
		return &ast.IdentifierNode{Value: root}
	}

	arguments := []ast.Node{&ast.IdentifierNode{Value: root}}
	for _, key := range path {
		arguments = append(arguments, &ast.StringNode{Value: key})
	}

	return call(filterFieldFunc, arguments...)
}

func fieldPath(node ast.Node) (string, []string, bool) {
	switch node := node.(type) {
	case *ast.IdentifierNode:
		return node.Value, nil, slices.Contains([]string{"resource", "attribute", "body", "severity_text", "severity_number"}, node.Value)
	case *ast.MemberNode:
		root, path, ok := fieldPath(node.Node)
		property, isString := node.Property.(*ast.StringNode)
		if !ok || !isString {
			return "", nil, false
		}
		return root, append(path, property.Value), true
	}

	return "", nil, false
}

func call(name string, arguments ...ast.Node) ast.Node {
	return &ast.CallNode{Callee: &ast.IdentifierNode{Value: name}, Arguments: arguments}
}

func not(node ast.Node) ast.Node {
	return &ast.UnaryNode{Operator: "not", Node: node}
}

func filterField(value any, path ...string) any {
	for _, key := range path {
		object, ok := value.(map[string]any)
		if !ok {
			return nil
		}
		value = object[key]
	}

	return value
}

func filterExists(value any) bool {
	return value != nil
}

func filterEqual(value any, literal any) bool {
	if number, ok := literalNumber(literal); ok {
		actual, ok := toNumber(value)
		return ok && actual.Cmp(number) == 0
	}

	actual, ok := toText(value)
	expected, expectedOk := toText(literal)
	return ok && expectedOk && actual == expected
}

func filterCompare(operator string, value any, literal any) bool {
	var order int
	if number, ok := literalNumber(literal); ok {
		actual, ok := toNumber(value)
		if !ok {
			return false
		}
		order = actual.Cmp(number)
	} else {
		actual, ok := value.(string)
		expected, expectedOk := literal.(string)
		if !ok || !expectedOk {
			return false
		}
		order = strings.Compare(actual, expected)
	}

	switch operator {
	case "<":
		return order < 0
	case "<=":
		return order <= 0
	case ">":
		return order > 0
	default:
		return order >= 0
	}
}

func filterContains(value any, literal any) bool {
	actual, ok := toText(value)
	expected, expectedOk := toText(literal)
	return ok && expectedOk && strings.Contains(strings.ToLower(actual), strings.ToLower(expected))
}

func filterMatches(value any, pattern *regexp.Regexp) bool {
	actual, ok := toText(value)
	return ok && pattern.MatchString(actual)
}

func filterIn(value any, literals []any) bool {
	return slices.ContainsFunc(literals, func(literal any) bool { return filterEqual(value, literal) })
}

func literalNumber(literal any) (*big.Float, bool) {
	switch literal.(type) {
	case string, bool, nil:
		return nil, false
	}

	return toNumber(literal)
}

func toNumber(value any) (*big.Float, bool) {
	switch value := value.(type) {
	case int:
		return new(big.Float).SetInt64(int64(value)), true
	case int64:
		return new(big.Float).SetInt64(value), true
	case float64:
		if math.IsNaN(value) {
			return nil, false
		}
		return big.NewFloat(value), true
	case string:
		if integer, err := strconv.ParseInt(value, 10, 64); err == nil {
			return new(big.Float).SetInt64(integer), true
		}
		float, err := strconv.ParseFloat(value, 64)
		if err != nil {
			return nil, false
		}
		return toNumber(float)
	}

	return nil, false
}

func toText(value any) (string, bool) {
	switch value := value.(type) {
	case nil:
		return "", false
	case string:
		return value, true
	case []byte:
		return string(value), true
	case float64:
		return strconv.FormatFloat(value, 'f', -1, 64), true
	case map[string]any, []any:
		encoded, err := json.Marshal(value)
		return string(encoded), err == nil
	default:
		return fmt.Sprint(value), true
	}
}
