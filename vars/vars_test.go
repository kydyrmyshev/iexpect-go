package vars

import (
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"

	"github.com/kydyrmyshev/iexpect-go/gen"
)

func newCtx() *Context {
	c := New(gen.Default(), rand.New(rand.NewPCG(1, 1)))
	c.Env = func(k string) (string, bool) {
		if k == "TOKEN" {
			return "secret", true
		}
		return "", false
	}
	c.Set("id", "abc")
	c.Set("count", 3.0)
	c.Set("user", map[string]any{"name": "Asel", "tags": []any{"a", "b"}})
	return c
}

func TestString(t *testing.T) {
	c := newCtx()
	tests := []struct {
		in   string
		want any
	}{
		{"plain", "plain"},
		{"${id}", "abc"},
		{"${count}", 3.0},               // тип сохраняется
		{"/items/${count}", "/items/3"}, // внутри строки — текст
		{"${user.name}", "Asel"},
		{"${user.tags.1}", "b"},
		{"${user}", map[string]any{"name": "Asel", "tags": []any{"a", "b"}}},
		{"Bearer ${env.TOKEN}", "Bearer secret"},
		{"${env.MISSING:-def}", "def"},
		{"${nope:-x}", "x"},
		{"$${id}", "${id}"},
		{"a${id}b${id}", "aabcbabc"},
	}
	for _, tt := range tests {
		got, err := c.String(tt.in)
		if err != nil {
			t.Errorf("%q: %v", tt.in, err)
			continue
		}
		if !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%q = %#v, want %#v", tt.in, got, tt.want)
		}
	}
}

func TestStringErrors(t *testing.T) {
	c := newCtx()
	for in, want := range map[string]string{
		"${nope}":          "unknown variable",
		"${env.MISSING}":   "unknown variable",
		"${id":             "unclosed",
		"${nosuch.fn(1)}":  "unknown function",
		"${user.missing}":  "not found",
		"${fake.int(a,b)}": "not an integer",
	} {
		_, err := c.String(in)
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%q: err = %v, want %q", in, err, want)
		}
	}
}

func TestGenerators(t *testing.T) {
	c := newCtx()
	v, err := c.String("${fake.int(5, 5)}")
	if err != nil || v != 5.0 {
		t.Errorf("fake.int(5,5) = %v, %v", v, err)
	}
	v, err = c.String("${uuid}")
	if err != nil || len(v.(string)) != 36 {
		t.Errorf("uuid = %v, %v", v, err)
	}
	v, err = c.String(`${fake.phone("+996 555 ######")}`)
	if err != nil || !strings.HasPrefix(v.(string), "+996 555 ") {
		t.Errorf("phone mask = %v, %v", v, err)
	}
}

func TestDefineAnyOrder(t *testing.T) {
	c := newCtx()
	err := c.Define(map[string]any{
		"url":  "${base}/users/${uid}",
		"base": "http://x",
		"uid":  "${id}-1",
	})
	if err != nil {
		t.Fatal(err)
	}
	if c.Vars["url"] != "http://x/users/abc-1" {
		t.Errorf("url = %v", c.Vars["url"])
	}
}

func TestDefineCycle(t *testing.T) {
	c := newCtx()
	err := c.Define(map[string]any{"a": "${b}", "b": "${a}"})
	if err == nil || !strings.Contains(err.Error(), "unknown variable") {
		t.Errorf("expected unknown variable error, got %v", err)
	}
}

func TestInterpolateTree(t *testing.T) {
	c := newCtx()
	got, err := c.Interpolate(map[string]any{
		"id":   "${id}",
		"list": []any{"${count}", "x"},
		"n":    1.0,
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"id": "abc", "list": []any{3.0, "x"}, "n": 1.0}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v", got)
	}
}
