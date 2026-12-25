package signozstanzahelper

import (
	baseplate "github.com/SigNoz/baseplate.go/expr"
)

// CompileFilter compiles a SigNoz logs pipeline filter, such as
// resource.service.name = 'nginx' AND body CONTAINS 'timeout', and reports
// whether it references body fields. The program runs in the env
// [RunWithExprEnv] builds.
func CompileFilter(filter string) (program *baseplate.Program, hasBodyFieldRef bool, err error) {
	patcher := &signozExprPatcher{compiledPatterns: map[string]func(s string) bool{}}
	env := baseplate.Untyped().FlatKeys("resource", "attribute").CaseInsensitiveContains().ParseNumbers().UncomparableAsFalse().Patch(patcher)

	program, err = baseplate.Compile(filter, env)
	if err != nil {
		return nil, false, err
	}

	return program, patcher.foundBodyFieldRef, nil
}
