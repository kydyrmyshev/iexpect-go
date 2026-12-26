package spec

import "fmt"

// Normalize приводит дерево из YAML к тем же типам, что даёт encoding/json:
// все числа -> float64, map[any]any -> map[string]any, []any.
//
// Зачем: yaml.v3 разбирает `201` как int, а JSON-ответ сервера — как float64.
// Без нормализации 201 != 201.0 и сравнение значений сломается.
func Normalize(v any) any {
	switch t := v.(type) {
	case map[string]any:
		return NormalizeMap(t)
	case map[any]any:
		m := make(map[string]any, len(t))
		for k, val := range t {
			m[fmt.Sprint(k)] = Normalize(val)
		}
		return m
	case []any:
		out := make([]any, len(t))
		for i, val := range t {
			out[i] = Normalize(val)
		}
		return out
	case int:
		return float64(t)
	case int8:
		return float64(t)
	case int16:
		return float64(t)
	case int32:
		return float64(t)
	case int64:
		return float64(t)
	case uint:
		return float64(t)
	case uint8:
		return float64(t)
	case uint16:
		return float64(t)
	case uint32:
		return float64(t)
	case uint64:
		return float64(t)
	case float32:
		return float64(t)
	default:
		return v
	}
}

// NormalizeMap — Normalize для map, nil остаётся nil.
func NormalizeMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for k, v := range m {
		out[k] = Normalize(v)
	}
	return out
}
