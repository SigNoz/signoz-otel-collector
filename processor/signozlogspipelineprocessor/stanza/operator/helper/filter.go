package signozstanzahelper

import (
	"strings"
	"sync/atomic"

	baseplate "github.com/SigNoz/baseplate.go/expr"
	"github.com/expr-lang/expr/ast"
	"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/stanza/entry"

	signozstanzaentry "github.com/SigNoz/signoz-otel-collector/processor/signozlogspipelineprocessor/stanza/entry"
)

const unprefixedFieldFunc = "__unprefixedField"

// CompileFilter compiles a SigNoz logs pipeline filter, such as
// resource.service.name = 'nginx' AND body CONTAINS 'timeout', and reports
// whether it references body fields. A field without a prefix, such as
// service.name, is read from the resource, the attributes or the parsed body,
// whichever has it first. The program runs in the env [RunWithExprEnv] builds.
func CompileFilter(filter string) (program *baseplate.Program, hasBodyFieldRef bool, err error) {
	patcher := &filterPatcher{}
	env := baseplate.TypedDynamic().FlatKeys("resource", "attribute").CaseInsensitiveContains().ParseNumbers().UncomparableAsFalse().Patch(patcher)

	program, err = baseplate.Compile(filter, env)
	if err != nil {
		return nil, false, err
	}

	return program, patcher.hasBodyFieldRef.Load(), nil
}

// filterPatcher makes body.x read body_map.x, the parsed body, and a field
// without a prefix call unprefixedFieldFunc with its whole key. A TypedDynamic
// program also applies it while running, from any goroutine.
type filterPatcher struct {
	hasBodyFieldRef atomic.Bool
}

// Visit sees children before their parent, so the key of a.b-c/d is joined
// from the calls its parts have already become.
func (p *filterPatcher) Visit(node *ast.Node) {
	switch n := (*node).(type) {
	case *ast.IdentifierNode:
		if !isFilterRoot(n.Value) {
			patchUnprefixedField(node, n.Value)
		}
	case *ast.CallNode:
		if name, ok := unprefixedField(n.Callee); ok {
			n.Callee = &ast.IdentifierNode{Value: name}
		}
	case *ast.MemberNode:
		if id, ok := n.Node.(*ast.IdentifierNode); ok && id.Value == "body" {
			id.Value = "body_map"
			p.hasBodyFieldRef.Store(true)
			return
		}

		key, isField := unprefixedField(n.Node)
		property, isName := n.Property.(*ast.StringNode)
		if isField && isName {
			patchUnprefixedField(node, key+"."+property.Value)
		}
	case *ast.BinaryNode:
		if n.Operator != "-" && n.Operator != "/" {
			return
		}

		left, isLeftField := unprefixedField(n.Left)
		right, isRightField := unprefixedField(n.Right)
		if isLeftField && isRightField {
			patchUnprefixedField(node, left+n.Operator+right)
		}
	}
}

func isFilterRoot(name string) bool {
	switch name {
	case "resource", "attribute", "body", "severity_text", "severity_number", "$", "$env":
		return true
	}

	return false
}

func patchUnprefixedField(node *ast.Node, key string) {
	ast.Patch(node, &ast.CallNode{
		Callee:    &ast.IdentifierNode{Value: unprefixedFieldFunc},
		Arguments: []ast.Node{&ast.StringNode{Value: key}},
	})
}

// unprefixedField returns the key of a call patchUnprefixedField made.
func unprefixedField(node ast.Node) (string, bool) {
	call, ok := node.(*ast.CallNode)
	if !ok {
		return "", false
	}

	callee, ok := call.Callee.(*ast.IdentifierNode)
	if !ok || callee.Value != unprefixedFieldFunc {
		return "", false
	}

	return call.Arguments[0].(*ast.StringNode).Value, true
}

// unprefixedFields is the entry unprefixedFieldFunc reads.
type unprefixedFields struct {
	entry *entry.Entry
}

// get has the signature expr calls without reflection.
func (f *unprefixedFields) get(params ...any) any {
	key := params[0].(string)

	if value, ok := f.entry.Resource[key]; ok {
		return value
	}

	if value, ok := f.entry.Attributes[key]; ok {
		return value
	}

	var value any = signozstanzaentry.ParseBodyJson(f.entry)
	for name := range strings.SplitSeq(key, ".") {
		fields, _ := value.(map[string]any)
		value = fields[name]
	}

	return value
}
