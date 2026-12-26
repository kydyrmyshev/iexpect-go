package iexpect

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestDiscoverSkipsUnderscore(t *testing.T) {
	dir := t.TempDir()
	for _, p := range []string{"a.yaml", "_b.yaml", "_shared/c.yaml", "sub/d.yaml"} {
		p = filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	check := func(roots []string, want ...string) {
		t.Helper()
		for i := range roots {
			roots[i] = filepath.Join(dir, roots[i])
		}
		for i := range want {
			want[i] = filepath.Join(dir, want[i])
		}
		got, err := discoverTestFiles(roots)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %v, %v; want %v", got, err, want)
		}
	}
	check([]string{"."}, "a.yaml", "sub/d.yaml")
	check([]string{"_b.yaml", "_shared"}, "_b.yaml", "_shared/c.yaml")
}
