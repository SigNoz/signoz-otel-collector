package signozstanzahelper

import (
	"sync/atomic"

	baseplate "github.com/SigNoz/baseplate.go/expr"
	"github.com/expr-lang/expr/ast"
)

// CompileFilter compiles a SigNoz logs pipeline filter, such as
// resource.service.name = 'nginx' AND body CONTAINS 'timeout', and reports
// whether it references body fields. The program runs in the env
// [RunWithExprEnv] builds.
func CompileFilter(filter string) (program *baseplate.Program, hasBodyFieldRef bool, err error) {
	patcher := &bodyFieldPatcher{}
	env := baseplate.TypedDynamic().FlatKeys("resource", "attribute").CaseInsensitiveContains().ParseNumbers().UncomparableAsFalse().Patch(patcher)

	program, err = baseplate.Compile(filter, env)
	if err != nil {
		return nil, false, err
	}

	return program, patcher.found.Load(), nil
}

// bodyFieldPatcher makes body.x read body_map.x, the parsed body. A
// TypedDynamic program also applies it while running, from any goroutine.
type bodyFieldPatcher struct {
	found atomic.Bool
}

func (p *bodyFieldPatcher) Visit(node *ast.Node) {
	member, ok := (*node).(*ast.MemberNode)
	if !ok {
		return
	}

	if id, ok := member.Node.(*ast.IdentifierNode); ok && id.Value == "body" {
		id.Value = "body_map"
		p.found.Store(true)
	}
}
