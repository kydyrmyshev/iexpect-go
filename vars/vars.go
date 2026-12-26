// Package vars подставляет ${...} в значения теста.
//
//	${id}                 — переменная (из vars, capture, config, -var)
//	${user.address.city}  — путь внутри переменной-объекта
//	${env.TOKEN}          — переменная окружения ОС
//	${env.PORT:-8080}     — значение по умолчанию, если не задано
//	${fake.phone(kg)}     — вызов генератора
//	${uuid}               — генератор без аргументов
//	$${not.a.var}         — экранирование: получится строка "${not.a.var}"
//
// Если строка целиком состоит из одного ${...}, значение подставляется
// со своим типом (число остаётся числом, объект — объектом).
// Внутри строки значение превращается в текст.
package vars

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/kydyrmyshev/iexpect-go/gen"
	"github.com/kydyrmyshev/iexpect-go/jsonpath"
)

// UnknownError — ссылка на переменную, которой (пока) нет.
type UnknownError struct{ Name string }

func (e *UnknownError) Error() string { return fmt.Sprintf("unknown variable ${%s}", e.Name) }

// Context хранит переменные и всё, что нужно для вычисления ${...}.
type Context struct {
	Vars map[string]any
	Gens gen.Registry
	Rand *rand.Rand
	Env  func(string) (string, bool)
}

// New создаёт контекст с пустыми переменными и os.LookupEnv.
func New(gens gen.Registry, r *rand.Rand) *Context {
	return &Context{Vars: map[string]any{}, Gens: gens, Rand: r, Env: os.LookupEnv}
}

// Set задаёт переменную.
func (c *Context) Set(name string, v any) { c.Vars[name] = v }

// Define вычисляет набор переменных, которые могут ссылаться друг на друга
// в любом порядке (map в Go не упорядочен). Делаем несколько проходов:
// на каждом вычисляем то, что уже можно вычислить.
func (c *Context) Define(raw map[string]any) error {
	pending := make(map[string]any, len(raw))
	for k, v := range raw {
		pending[k] = v
	}

	for len(pending) > 0 {
		progress := false
		var lastErrs []error

		for _, k := range sortedKeys(pending) {
			val, err := c.Interpolate(pending[k])
			var unknown *UnknownError
			if errors.As(err, &unknown) {
				lastErrs = append(lastErrs, fmt.Errorf("vars.%s: %w", k, err))
				continue
			}
			if err != nil {
				return fmt.Errorf("vars.%s: %w", k, err)
			}
			c.Vars[k] = val
			delete(pending, k)
			progress = true
		}

		if !progress {
			return errors.Join(lastErrs...)
		}
	}
	return nil
}

// Interpolate рекурсивно подставляет переменные во всех строках дерева.
// Ключи объектов не трогаются.
func (c *Context) Interpolate(v any) (any, error) {
	switch t := v.(type) {
	case string:
		return c.String(t)
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, val := range t {
			r, err := c.Interpolate(val)
			if err != nil {
				return nil, err
			}
			out[k] = r
		}
		return out, nil
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			r, err := c.Interpolate(val)
			if err != nil {
				return nil, err
			}
			out[i] = r
		}
		return out, nil
	default:
		return v, nil
	}
}

// Text — как String, но результат всегда строка.
func (c *Context) Text(s string) (string, error) {
	v, err := c.String(s)
	if err != nil {
		return "", err
	}
	return ToText(v), nil
}

// String подставляет переменные в одну строку.
func (c *Context) String(s string) (any, error) {
	if !strings.Contains(s, "${") {
		return s, nil
	}

	tokens, err := tokenize(s)
	if err != nil {
		return nil, err
	}

	// Вся строка — одно выражение: сохраняем тип значения.
	if len(tokens) == 1 && tokens[0].expr {
		return c.eval(tokens[0].text)
	}

	var b strings.Builder
	for _, t := range tokens {
		if !t.expr {
			b.WriteString(t.text)
			continue
		}
		v, err := c.eval(t.text)
		if err != nil {
			return nil, err
		}
		b.WriteString(ToText(v))
	}
	return b.String(), nil
}

type token struct {
	text string
	expr bool
}

// tokenize разбивает "a ${x} b" на [a ][x][ b].
func tokenize(s string) ([]token, error) {
	var tokens []token
	var lit strings.Builder

	flush := func() {
		if lit.Len() > 0 {
			tokens = append(tokens, token{text: lit.String()})
			lit.Reset()
		}
	}

	for i := 0; i < len(s); {
		switch {
		case strings.HasPrefix(s[i:], "$${"):
			lit.WriteString("${")
			i += 3
		case strings.HasPrefix(s[i:], "${"):
			end := closing(s, i+2)
			if end < 0 {
				return nil, fmt.Errorf("unclosed ${ in %q", s)
			}
			flush()
			tokens = append(tokens, token{text: strings.TrimSpace(s[i+2 : end]), expr: true})
			i = end + 1
		default:
			lit.WriteByte(s[i])
			i++
		}
	}
	flush()
	return tokens, nil
}

// closing ищет "}" с учётом кавычек и скобок внутри выражения.
func closing(s string, from int) int {
	depth := 0
	var quote byte
	for i := from; i < len(s); i++ {
		ch := s[i]
		switch {
		case quote != 0:
			if ch == quote {
				quote = 0
			}
		case ch == '"' || ch == '\'':
			quote = ch
		case ch == '(':
			depth++
		case ch == ')':
			depth--
		case ch == '}' && depth <= 0:
			return i
		}
	}
	return -1
}

func (c *Context) eval(expr string) (any, error) {
	if expr == "" {
		return nil, errors.New("empty ${}")
	}

	// Значение по умолчанию: ${env.PORT:-8080}
	if main, def, ok := splitDefault(expr); ok {
		v, err := c.eval(main)
		var unknown *UnknownError
		if errors.As(err, &unknown) {
			return def, nil
		}
		return v, err
	}

	name, args, isCall, err := parseCall(expr)
	if err != nil {
		return nil, err
	}

	if isCall {
		fn, ok := c.Gens[name]
		if !ok {
			return nil, fmt.Errorf("unknown function %s() (available: %s)", name, strings.Join(c.Gens.Names(), ", "))
		}
		v, err := fn(c.Rand, args)
		if err != nil {
			return nil, fmt.Errorf("%s(): %w", name, err)
		}
		return v, nil
	}

	if strings.HasPrefix(name, "env.") {
		key := strings.TrimPrefix(name, "env.")
		if v, ok := c.Env(key); ok {
			return v, nil
		}
		return nil, &UnknownError{Name: name}
	}

	segs := jsonpath.Split(name)
	if len(segs) > 0 {
		if v, ok := c.Vars[segs[0]]; ok {
			if len(segs) == 1 {
				return v, nil
			}
			sub, found := jsonpath.Get(v, strings.Join(segs[1:], "."))
			if !found {
				return nil, fmt.Errorf("${%s}: path %q not found in variable %q", name, strings.Join(segs[1:], "."), segs[0])
			}
			return sub, nil
		}
	}

	if fn, ok := c.Gens[name]; ok {
		v, err := fn(c.Rand, nil)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		return v, nil
	}

	return nil, &UnknownError{Name: name}
}

func splitDefault(expr string) (string, string, bool) {
	depth := 0
	for i := 0; i < len(expr)-1; i++ {
		switch expr[i] {
		case '(':
			depth++
		case ')':
			depth--
		case ':':
			if depth == 0 && expr[i+1] == '-' {
				return strings.TrimSpace(expr[:i]), strings.TrimSpace(expr[i+2:]), true
			}
		}
	}
	return "", "", false
}

// parseCall: "fake.phone(kg, m)" -> ("fake.phone", ["kg","m"], true).
func parseCall(expr string) (string, []string, bool, error) {
	open := strings.IndexByte(expr, '(')
	if open < 0 {
		return expr, nil, false, nil
	}
	if !strings.HasSuffix(expr, ")") {
		return "", nil, false, fmt.Errorf("bad call syntax %q: missing ')'", expr)
	}
	name := strings.TrimSpace(expr[:open])
	inner := expr[open+1 : len(expr)-1]
	return name, splitArgs(inner), true, nil
}

// splitArgs делит по запятым вне кавычек и снимает кавычки.
func splitArgs(s string) []string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	var args []string
	var cur strings.Builder
	var quote byte
	for i := 0; i < len(s); i++ {
		ch := s[i]
		switch {
		case quote != 0:
			if ch == quote {
				quote = 0
			} else {
				cur.WriteByte(ch)
			}
		case ch == '"' || ch == '\'':
			quote = ch
		case ch == ',':
			args = append(args, strings.TrimSpace(cur.String()))
			cur.Reset()
		default:
			cur.WriteByte(ch)
		}
	}
	args = append(args, strings.TrimSpace(cur.String()))
	return args
}

// ToText превращает значение в строку для подстановки внутрь текста.
func ToText(v any) string {
	switch t := v.(type) {
	case nil:
		return ""
	case string:
		return t
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	default:
		b, err := json.Marshal(t)
		if err != nil {
			return fmt.Sprint(t)
		}
		return string(b)
	}
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
