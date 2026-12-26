package jsonpath

import (
	"encoding/json"
	"testing"
)

func TestGet(t *testing.T) {
	var doc any
	_ = json.Unmarshal([]byte(`{
		"data": {"items": [{"name": "a"}, {"name": "b"}], "empty": null},
		"count": 2
	}`), &doc)

	tests := []struct {
		path  string
		want  any
		found bool
	}{
		{"count", 2.0, true},
		{"data.items.0.name", "a", true},
		{"data.items[1].name", "b", true},
		{"data.items.-1.name", "b", true},
		{"data.empty", nil, true},
		{"data.items.5", nil, false},
		{"data.missing", nil, false},
		{"count.x", nil, false},
		{"data.items.x", nil, false},
	}
	for _, tt := range tests {
		got, found := Get(doc, tt.path)
		if found != tt.found || (found && got != tt.want) {
			t.Errorf("Get(%q) = %v, %v; want %v, %v", tt.path, got, found, tt.want, tt.found)
		}
	}

	for _, root := range []string{"", "$"} {
		if got, ok := Get(doc, root); !ok || got == nil {
			t.Errorf("Get(%q) should return whole doc", root)
		}
	}
}
