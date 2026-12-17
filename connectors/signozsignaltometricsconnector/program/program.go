// Package program is the contract between the SigNoz backend, which writes
// the condition and value of a signoz_signal_to_metrics definition as expr
// programs, and the connector, which runs them.
package program

import (
	"fmt"
	"reflect"

	"github.com/SigNoz/baseplate.go/expr"
)

// Condition is a program, one expr expression, that returns true or false,
// such as kind_string == 'Server'. It matches when the program returns true.
// Compiled from an empty programStr it has no program and always matches.
type Condition struct {
	program *expr.Program
}

// CompileCondition compiles programStr against E. A name E lacks, or a type
// mismatch, is an error.
func CompileCondition[E Env](programStr string) (*Condition, error) {
	if programStr == "" {
		return &Condition{}, nil
	}

	compiled, err := expr.Compile(programStr, expr.TypedStatic(*new(E)))
	if err != nil {
		return nil, err
	}

	return &Condition{program: compiled}, nil
}

// Match runs the condition on env, a Span or a Log. An env of another type
// than the one the condition is compiled against is an error.
//
// env is an any, not an E, so that a caller running many programs on one
// span or log record converts the struct once: each conversion copies it.
func (c *Condition) Match(env any) (bool, error) {
	if c.program == nil {
		return true, nil
	}

	return c.program.Bool(env)
}

// Value is a program that returns a number, such as duration_nano / 1e6.
type Value struct {
	program *expr.Program
}

// CompileValue compiles programStr as CompileCondition does.
func CompileValue[E Env](programStr string) (*Value, error) {
	compiled, err := expr.CompileValue(programStr, expr.TypedStatic(*new(E)))
	if err != nil {
		return nil, err
	}

	return &Value{program: compiled}, nil
}

// Eval runs the value on env, which it takes as Match does. It returns an
// integer result as int64 and a float result as float64, whatever width the
// program gave it. Any other result is an error.
func (v *Value) Eval(env any) (any, error) {
	result, err := v.program.Run(env)
	if err != nil {
		return nil, err
	}

	number := reflect.ValueOf(result)
	switch {
	case number.CanInt():
		return number.Int(), nil
	case number.CanUint():
		return int64(number.Uint()), nil
	case number.CanFloat():
		return number.Float(), nil
	}

	return nil, fmt.Errorf("value is %T (%v), expected a number", result, result)
}
