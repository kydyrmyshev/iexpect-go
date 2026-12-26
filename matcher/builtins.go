package matcher

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/kydyrmyshev/iexpect-go/jsonpath"
)

func registerBuiltins(e *Engine) {
	e.Register("$eq", opEq)
	e.Register("$ne", opNe)
	e.Register("$exists", opExists)
	e.Register("$type", opType)
	e.Register("$count", opCount)
	e.Register("$len", opCount)
	e.Register("$contains", opContains)
	e.Register("$regex", opRegex)
	e.Register("$gt", cmpOp(">", func(c int) bool { return c > 0 }))
	e.Register("$gte", cmpOp(">=", func(c int) bool { return c >= 0 }))
	e.Register("$lt", cmpOp("<", func(c int) bool { return c < 0 }))
	e.Register("$lte", cmpOp("<=", func(c int) bool { return c <= 0 }))
	e.Register("$oneOf", opOneOf)
	e.Register("$each", opEach)
	e.Register("$not", opNot)
	e.Register("$empty", opEmpty)
}

func needExists(exists bool) error {
	if !exists {
		return errors.New("not found")
	}
	return nil
}

func opEq(_ *Engine, actual any, exists bool, arg any) error {
	if err := needExists(exists); err != nil {
		return err
	}
	if !Equal(actual, arg) {
		return fmt.Errorf("expected %s, got %s", Format(arg), Format(actual))
	}
	return nil
}

func opNe(_ *Engine, actual any, exists bool, arg any) error {
	if err := needExists(exists); err != nil {
		return err
	}
	if Equal(actual, arg) {
		return fmt.Errorf("expected not %s", Format(arg))
	}
	return nil
}

func opExists(_ *Engine, _ any, exists bool, arg any) error {
	want, ok := arg.(bool)
	if !ok {
		return fmt.Errorf("$exists: argument must be true or false, got %s", Format(arg))
	}
	if exists != want {
		if want {
			return errors.New("expected to exist, but not found")
		}
		return errors.New("expected to be absent, but found")
	}
	return nil
}

// $type: string | number | integer | boolean | object | array | null
func opType(_ *Engine, actual any, exists bool, arg any) error {
	if err := needExists(exists); err != nil {
		return err
	}
	want, ok := arg.(string)
	if !ok {
		return fmt.Errorf("$type: argument must be a string, got %s", Format(arg))
	}
	got := TypeName(actual)
	if want == "integer" {
		if f, ok := actual.(float64); ok && f == math.Trunc(f) {
			return nil
		}
		return fmt.Errorf("expected type integer, got %s %s", got, Format(actual))
	}
	if got != want {
		return fmt.Errorf("expected type %s, got %s %s", want, got, Format(actual))
	}
	return nil
}

func length(v any) (int, bool) {
	switch t := v.(type) {
	case []any:
		return len(t), true
	case map[string]any:
		return len(t), true
	case string:
		return len([]rune(t)), true
	}
	return 0, false
}

// $count: 3  или  $count: { $gte: 1 }. Работает для массивов, объектов, строк.
func opCount(e *Engine, actual any, exists bool, arg any) error {
	if err := needExists(exists); err != nil {
		return err
	}
	n, ok := length(actual)
	if !ok {
		return fmt.Errorf("$count: expected array, object or string, got %s", TypeName(actual))
	}
	if err := e.Match(float64(n), true, arg); err != nil {
		return fmt.Errorf("count: %w", err)
	}
	return nil
}

func opEmpty(_ *Engine, actual any, exists bool, arg any) error {
	want, ok := arg.(bool)
	if !ok {
		return fmt.Errorf("$empty: argument must be true or false, got %s", Format(arg))
	}
	empty := !exists || actual == nil
	if n, ok := length(actual); ok {
		empty = n == 0
	}
	if empty != want {
		if want {
			return fmt.Errorf("expected empty, got %s", Format(actual))
		}
		return errors.New("expected not empty")
	}
	return nil
}

// $contains: подстрока для строки, элемент для массива, ключ для объекта.
func opContains(_ *Engine, actual any, exists bool, arg any) error {
	if err := needExists(exists); err != nil {
		return err
	}
	switch t := actual.(type) {
	case string:
		s, ok := arg.(string)
		if !ok {
			return fmt.Errorf("$contains on string needs a string argument, got %s", Format(arg))
		}
		if !strings.Contains(t, s) {
			return fmt.Errorf("expected %s to contain %s", Format(actual), Format(arg))
		}
	case []any:
		for _, el := range t {
			if Equal(el, arg) {
				return nil
			}
		}
		return fmt.Errorf("expected array to contain %s, got %s", Format(arg), Format(actual))
	case map[string]any:
		k, ok := arg.(string)
		if !ok {
			return fmt.Errorf("$contains on object needs a key name, got %s", Format(arg))
		}
		if _, ok := t[k]; !ok {
			return fmt.Errorf("expected object to have key %q", k)
		}
	default:
		return fmt.Errorf("$contains: unsupported type %s", TypeName(actual))
	}
	return nil
}

func opRegex(_ *Engine, actual any, exists bool, arg any) error {
	if err := needExists(exists); err != nil {
		return err
	}
	pattern, ok := arg.(string)
	if !ok {
		return fmt.Errorf("$regex: argument must be a string, got %s", Format(arg))
	}
	re, err := regexp.Compile(pattern)
	if err != nil {
		return fmt.Errorf("$regex: bad pattern: %w", err)
	}
	var s string
	switch t := actual.(type) {
	case string:
		s = t
	case float64, bool:
		s = fmt.Sprint(t)
	default:
		return fmt.Errorf("$regex: expected string, got %s", TypeName(actual))
	}
	if !re.MatchString(s) {
		return fmt.Errorf("expected %s to match /%s/", Format(actual), pattern)
	}
	return nil
}

// compare сравнивает числа с числами и строки со строками.
func compare(a, b any) (int, error) {
	switch x := a.(type) {
	case float64:
		y, ok := b.(float64)
		if !ok {
			break
		}
		switch {
		case x < y:
			return -1, nil
		case x > y:
			return 1, nil
		}
		return 0, nil
	case string:
		y, ok := b.(string)
		if !ok {
			break
		}
		return strings.Compare(x, y), nil
	}
	return 0, fmt.Errorf("cannot compare %s with %s", Format(a), Format(b))
}

func cmpOp(sign string, ok func(int) bool) Operator {
	return func(_ *Engine, actual any, exists bool, arg any) error {
		if err := needExists(exists); err != nil {
			return err
		}
		c, err := compare(actual, arg)
		if err != nil {
			return err
		}
		if !ok(c) {
			return fmt.Errorf("expected %s %s, got %s", sign, Format(arg), Format(actual))
		}
		return nil
	}
}

func opOneOf(_ *Engine, actual any, exists bool, arg any) error {
	if err := needExists(exists); err != nil {
		return err
	}
	list, ok := arg.([]any)
	if !ok {
		return fmt.Errorf("$oneOf: argument must be a list, got %s", Format(arg))
	}
	for _, v := range list {
		if Equal(actual, v) {
			return nil
		}
	}
	return fmt.Errorf("expected one of %s, got %s", Format(arg), Format(actual))
}

func opNot(e *Engine, actual any, exists bool, arg any) error {
	if e.Match(actual, exists, arg) == nil {
		return fmt.Errorf("expected not to match %s, got %s", Format(arg), Format(actual))
	}
	return nil
}

// $each проверяет каждый элемент массива.
//
//	$each: { $type: string }                # ожидание к самому элементу
//	$each: { id: { $exists: true }, price: { $gt: 0 } }  # пути внутри элемента
func opEach(e *Engine, actual any, exists bool, arg any) error {
	if err := needExists(exists); err != nil {
		return err
	}
	list, ok := actual.([]any)
	if !ok {
		return fmt.Errorf("$each: expected array, got %s", TypeName(actual))
	}

	paths, byPath := arg.(map[string]any)
	byPath = byPath && len(paths) > 0 && !IsOps(arg)

	var errs []error
	for i, el := range list {
		if !byPath {
			if err := e.Match(el, true, arg); err != nil {
				errs = append(errs, fmt.Errorf("[%d]: %w", i, err))
			}
			continue
		}
		for _, p := range sortedKeys(paths) {
			v, found := jsonpath.Get(el, p)
			if err := e.Match(v, found, paths[p]); err != nil {
				errs = append(errs, fmt.Errorf("[%d].%s: %w", i, p, err))
			}
		}
	}
	return errors.Join(errs...)
}
