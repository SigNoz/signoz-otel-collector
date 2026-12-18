// Package program is the contract between the SigNoz backend, which writes
// the condition and value of a signoz_signal_to_metrics definition as expr
// programs, and the connector, which runs them.
package program

import (
	"fmt"
	"math"
	"reflect"

	"github.com/SigNoz/baseplate.go/expr"
)

// Condition is a program that returns true or false, such as
// kind_string == 'Server'. Compiled from an empty programStr it always
// matches.
type Condition struct {
	program *expr.Program
}

// CompileCondition rejects a name E lacks and a type mismatch.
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

// Match takes a Span or a Log. An env of another type than the one the
// condition is compiled against is an error.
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

func CompileValue[E Env](programStr string) (*Value, error) {
	compiled, err := expr.CompileValue(programStr, expr.TypedStatic(*new(E)))
	if err != nil {
		return nil, err
	}

	return &Value{program: compiled}, nil
}

// Eval takes env as Match does. It returns an integer result as int64 and a
// float result as float64, whatever width the program gave it. An integer
// above the int64 range comes back as a float64. NaN, an infinity and any
// result that is not a number are errors.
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
		if number.Uint() > math.MaxInt64 {
			return float64(number.Uint()), nil
		}
		return int64(number.Uint()), nil
	case number.CanFloat():
		if math.IsNaN(number.Float()) || math.IsInf(number.Float(), 0) {
			return nil, fmt.Errorf("value is %v, expected a finite number", number.Float())
		}
		return number.Float(), nil
	}

	return nil, fmt.Errorf("value is %T (%v), expected a number", result, result)
}
