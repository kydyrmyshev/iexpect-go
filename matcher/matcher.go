// Package matcher сравнивает значения из ответа с ожиданиями из теста.
//
// Ожидание — это либо обычное значение (сравнивается на равенство),
// либо объект, у которого все ключи начинаются с "$" — операторы:
//
//	data.name: Food                       # равенство
//	data.id:   { $exists: true, $type: string }
//	data:      { $count: { $gte: 1 } }   # операторы можно вкладывать
package matcher

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
)

// Operator проверяет actual против аргумента оператора.
// exists=false значит, что по пути ничего нет.
// Через e можно рекурсивно вызывать Match для вложенных ожиданий.
type Operator func(e *Engine, actual any, exists bool, arg any) error

// Engine — реестр операторов.
type Engine struct {
	ops map[string]Operator
}

// New возвращает Engine со всеми встроенными операторами.
func New() *Engine {
	e := &Engine{ops: map[string]Operator{}}
	registerBuiltins(e)
	return e
}

// Register добавляет или заменяет оператор. Имя должно начинаться с "$".
func (e *Engine) Register(name string, op Operator) {
	if !strings.HasPrefix(name, "$") {
		name = "$" + name
	}
	e.ops[name] = op
}

// Operators возвращает имена зарегистрированных операторов (для справки/ошибок).
func (e *Engine) Operators() []string {
	names := make([]string, 0, len(e.ops))
	for n := range e.ops {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Match проверяет одно значение. Возвращает nil, если всё совпало.
func (e *Engine) Match(actual any, exists bool, expected any) error {
	ops, isOps, err := splitOps(expected)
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

// splitOps определяет, является ли ожидание набором операторов.
// Объект с ключами только на "$" — операторы; без "$" — обычное значение;
// смесь — ошибка (скорее всего опечатка в тесте).
func splitOps(expected any) (map[string]any, bool, error) {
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

// IsOps сообщает, является ли значение набором операторов.
func IsOps(v any) bool {
	_, ok, _ := splitOps(v)
	return ok
}

// Equal — глубокое сравнение нормализованных JSON-значений.
func Equal(a, b any) bool {
	return reflect.DeepEqual(a, b)
}

// Format печатает значение компактно в JSON-виде для сообщений об ошибках.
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

// TypeName возвращает JSON-тип значения: string, number, boolean, object, array, null.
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
