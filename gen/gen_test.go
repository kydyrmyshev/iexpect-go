package gen

import (
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

func call(t *testing.T, name string, args ...string) any {
	t.Helper()
	r := rand.New(rand.NewPCG(1, 2))
	v, err := Default()[name](r, args)
	if err != nil {
		t.Fatalf("%s(%v): %v", name, args, err)
	}
	return v
}

func TestLuhn(t *testing.T) {
	for _, n := range []string{"4111111111111111", "5555555555554444", "79927398713"} {
		if !LuhnValid(n) {
			t.Errorf("%s should be valid", n)
		}
	}
	if LuhnValid("4111111111111112") {
		t.Error("4111111111111112 should be invalid")
	}
}

func TestCard(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, kind := range []string{"visa", "mc", "mir", "elcard", "9417", ""} {
		for i := 0; i < 50; i++ {
			v, err := genCard(r, []string{kind})
			if err != nil {
				t.Fatal(err)
			}
			s := v.(string)
			if len(s) != 16 || !LuhnValid(s) {
				t.Fatalf("card(%s) = %s: bad length or Luhn", kind, s)
			}
		}
	}
	if _, err := genCard(r, []string{"amex?"}); err == nil {
		t.Error("expected error for unknown card type")
	}
}

func TestPhone(t *testing.T) {
	cases := map[string]string{
		"kg":               `^\+996\d{9}$`,
		"ru":               `^\+79\d{9}$`,
		"kz":               `^\+77\d{9}$`,
		"0555 ## ## ##":    `^0555 \d\d \d\d \d\d$`,
		"+996(700)###-###": `^\+996\(700\)\d{3}-\d{3}$`,
	}
	for a, pattern := range cases {
		s := call(t, "fake.phone", a).(string)
		if !regexp.MustCompile(pattern).MatchString(s) {
			t.Errorf("phone(%s) = %s, want /%s/", a, s, pattern)
		}
	}
}

func TestFIOGenderAgreement(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 7))
	for i := 0; i < 50; i++ {
		v, err := genPerson(r, []string{"ru", "f"})
		if err != nil {
			t.Fatal(err)
		}
		p := v.(map[string]any)
		if !strings.HasSuffix(p["lastName"].(string), "а") || !strings.HasSuffix(p["middleName"].(string), "на") {
			t.Fatalf("female person has male forms: %v", p["fullName"])
		}
	}
	fio := call(t, "fake.fio", "kg", "m").(string)
	if len(strings.Fields(fio)) != 3 {
		t.Errorf("fio = %q", fio)
	}
}

func TestKgInn(t *testing.T) {
	s := call(t, "fake.kgInn", "m").(string)
	if !regexp.MustCompile(`^2\d{13}$`).MatchString(s) {
		t.Errorf("kgInn = %s", s)
	}
}

func TestUUIDAndDeterminism(t *testing.T) {
	a := call(t, "uuid").(string)
	b := call(t, "uuid").(string)
	if a != b {
		t.Errorf("same seed should give same uuid: %s vs %s", a, b)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(a) {
		t.Errorf("bad uuid v4: %s", a)
	}
}

func TestInt(t *testing.T) {
	r := rand.New(rand.NewPCG(3, 3))
	for i := 0; i < 100; i++ {
		v, _ := genInt(r, []string{"5", "7"})
		if f := v.(float64); f < 5 || f > 7 {
			t.Fatalf("int out of range: %v", f)
		}
	}
}
