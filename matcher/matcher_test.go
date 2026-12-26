package matcher

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func j(s string) any {
	var v any
	if err := json.Unmarshal([]byte(s), &v); err != nil {
		panic(err)
	}
	return v
}

func TestMatch(t *testing.T) {
	e := New()
	tests := []struct {
		name     string
		actual   string // JSON; "-" = не найдено
		expected string // JSON
		wantErr  string // "" = должно совпасть
	}{
		{"equal string", `"Food"`, `"Food"`, ""},
		{"equal number", `201`, `201`, ""},
		{"not equal", `"food"`, `"Food"`, `expected "Food", got "food"`},
		{"equal object", `{"a":1,"b":[1,2]}`, `{"b":[1,2],"a":1}`, ""},
		{"not found", `-`, `"x"`, "not found"},

		{"exists true", `"x"`, `{"$exists":true}`, ""},
		{"exists true missing", `-`, `{"$exists":true}`, "not found"},
		{"exists false", `-`, `{"$exists":false}`, ""},
		{"null exists", `null`, `{"$exists":true}`, ""},

		{"type string", `"x"`, `{"$type":"string"}`, ""},
		{"type integer", `5`, `{"$type":"integer"}`, ""},
		{"type integer frac", `5.5`, `{"$type":"integer"}`, "expected type integer"},
		{"type wrong", `5`, `{"$type":"string"}`, "expected type string, got number"},

		{"count", `[1,2,3]`, `{"$count":3}`, ""},
		{"count nested", `[1,2,3]`, `{"$count":{"$gte":1,"$lt":10}}`, ""},
		{"count fail", `[1]`, `{"$count":{"$gte":2}}`, "count: expected >= 2, got 1"},
		{"count string", `"abc"`, `{"$len":3}`, ""},

		{"gt", `10`, `{"$gt":5}`, ""},
		{"lte fail", `10`, `{"$lte":5}`, "expected <= 5, got 10"},
		{"cmp types", `"10"`, `{"$gt":5}`, "cannot compare"},

		{"contains str", `"hello world"`, `{"$contains":"world"}`, ""},
		{"contains arr", `[1,2,3]`, `{"$contains":2}`, ""},
		{"contains key", `{"a":1}`, `{"$contains":"a"}`, ""},
		{"contains fail", `[1,2]`, `{"$contains":5}`, "expected array to contain 5"},

		{"regex", `"ABC-123"`, `{"$regex":"^[A-Z]+-\\d+$"}`, ""},
		{"regex fail", `"abc"`, `{"$regex":"^\\d+$"}`, "to match"},

		{"oneOf", `"b"`, `{"$oneOf":["a","b"]}`, ""},
		{"oneOf fail", `"c"`, `{"$oneOf":["a","b"]}`, "expected one of"},

		{"ne", `1`, `{"$ne":2}`, ""},
		{"not", `"a"`, `{"$not":{"$regex":"^\\d"}}`, ""},
		{"not fail", `"1a"`, `{"$not":{"$regex":"^\\d"}}`, "expected not to match"},

		{"empty", `[]`, `{"$empty":true}`, ""},
		{"not empty", `[1]`, `{"$empty":false}`, ""},

		{"each value", `["a","b"]`, `{"$each":{"$type":"string"}}`, ""},
		{"each value fail", `["a",1]`, `{"$each":{"$type":"string"}}`, "[1]: expected type string"},
		{"each paths", `[{"id":"1","p":5},{"id":"2","p":7}]`, `{"$each":{"id":{"$exists":true},"p":{"$gt":0}}}`, ""},
		{"each paths fail", `[{"id":"1","p":5},{"p":-1}]`, `{"$each":{"id":{"$exists":true},"p":{"$gt":0}}}`, "[1].id"},

		{"unknown op", `1`, `{"$foo":1}`, "unknown operator $foo"},
		{"mixed keys", `1`, `{"$gt":1,"a":2}`, "mixes operators"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var actual any
			exists := tt.actual != "-"
			if exists {
				actual = j(tt.actual)
			}
			err := e.Match(actual, exists, j(tt.expected))
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected error containing %q", tt.wantErr)
			}
			if !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("error %q does not contain %q", err, tt.wantErr)
			}
		})
	}
}

func TestRegisterCustom(t *testing.T) {
	e := New()
	e.Register("even", func(_ *Engine, actual any, exists bool, arg any) error {
		f, _ := actual.(float64)
		if int(f)%2 != 0 {
			return errors.New("not even")
		}
		return nil
	})
	if err := e.Match(4.0, true, j(`{"$even":true}`)); err != nil {
		t.Fatal(err)
	}
	if err := e.Match(3.0, true, j(`{"$even":true}`)); err == nil {
		t.Fatal("expected error")
	}
}
