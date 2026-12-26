// Package jsonpath достаёт значения из разобранного JSON по простому пути.
//
// Синтаксис:
//
//	data.items.0.name     — ключи и индексы через точку
//	data.items[0].name    — то же самое
//	data.items.-1         — последний элемент
//	"" или "$"            — весь документ
package jsonpath

import (
	"strconv"
	"strings"
)

// Get возвращает значение по пути и признак, что оно найдено.
// Значение null считается найденным (found=true, value=nil).
func Get(doc any, path string) (any, bool) {
	cur := doc
	for _, seg := range Split(path) {
		switch node := cur.(type) {
		case map[string]any:
			v, ok := node[seg]
			if !ok {
				return nil, false
			}
			cur = v
		case []any:
			i, err := strconv.Atoi(seg)
			if err != nil {
				return nil, false
			}
			if i < 0 {
				i += len(node)
			}
			if i < 0 || i >= len(node) {
				return nil, false
			}
			cur = node[i]
		default:
			return nil, false
		}
	}
	return cur, true
}

// Split разбивает путь на сегменты: "a.b[0].c" -> [a b 0 c].
func Split(path string) []string {
	path = strings.TrimSpace(path)
	path = strings.TrimPrefix(path, "$")
	path = strings.TrimPrefix(path, ".")
	if path == "" {
		return nil
	}
	path = strings.ReplaceAll(path, "[", ".")
	path = strings.ReplaceAll(path, "]", "")

	parts := strings.Split(path, ".")
	out := parts[:0]
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
