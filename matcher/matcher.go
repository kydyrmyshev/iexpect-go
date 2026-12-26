package matcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

type Operator func(e *Engine, actual any, exists bool, arg any) error

type Engine struct {
	ops map[string]Operator
}

func New() *Engine {
	e := &Engine{ops: map[string]Operator{}}
	registerBuiltins(e)
	return e
}

func (e *Engine) Register(name string, op Operator) {
	if !strings.HasPrefix(name, "$") {
		name = "$" + name
	}
	e.ops[name] = op
}

func (e *Engine) Operators() []string {
	names := make([]string, 0, len(e.ops))
	for n := range e.ops {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func (e *Engine) Match(actual any, exists bool, expected any) error {
	ops, isOps, err := operatorsFromExpectation(expected)
	if err != nil {
		return err
	}

	if !isOps {
		if !exists {
			return fmt.Errorf("not found, expected %s", Format(expected))
		}
		if !Equal(actual, expected) {
			return fmt.Errorf("expected %s, got %s", Format(expected), Format(actual))
		}
		return nil
	}

	names := make([]string, 0, len(ops))
	for n := range ops {
		names = append(names, n)
	}
	sort.Strings(names)

	var errs []error
	for _, name := range names {
		op, ok := e.ops[name]
		if !ok {
			errs = append(errs, fmt.Errorf("unknown operator %s (known: %s)", name, strings.Join(e.Operators(), ", ")))
			continue
		}
		if err := op(e, actual, exists, ops[name]); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func operatorsFromExpectation(expected any) (map[string]any, bool, error) {
	m, ok := expected.(map[string]any)
	if !ok || len(m) == 0 {
		return nil, false, nil
	}
	withDollar := 0
	for k := range m {
		if strings.HasPrefix(k, "$") {
			withDollar++
		}
	}
	switch withDollar {
	case 0:
		return nil, false, nil
	case len(m):
		return m, true, nil
	default:
		return nil, false, fmt.Errorf("object mixes operators ($...) and plain keys: %s", Format(expected))
	}
}

func IsOps(v any) bool {
	_, ok, _ := operatorsFromExpectation(v)
	return ok
}

func Equal(a, b any) bool {
	return reflect.DeepEqual(a, b)
}

func Format(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%v", v)
	}
	s := string(b)
	if len(s) > 200 {
		s = s[:200] + "…"
	}
	return s
}

func TypeName(v any) string {
	switch v.(type) {
	case nil:
		return "null"
	case string:
		return "string"
	case float64:
		return "number"
	case bool:
		return "boolean"
	case map[string]any:
		return "object"
	case []any:
		return "array"
	default:
		return fmt.Sprintf("%T", v)
	}
}
