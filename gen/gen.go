// Package gen — генераторы тестовых данных: ${uuid}, ${fake.phone(kg)},
// ${fake.card(visa)}, ${fake.person(ru)} и т.д.
//
// Все генераторы получают один *rand.Rand, созданный из seed. Поэтому прогон
// с тем же -seed даёт те же данные — упавший тест можно повторить точно.
package gen

import (
	"fmt"
	"math/rand/v2"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Func — генератор. Числа возвращай как float64 (JSON-тип), строки как string,
// объекты как map[string]any.
type Func func(r *rand.Rand, args []string) (any, error)

// Registry — имя -> генератор.
type Registry map[string]Func

// Names — отсортированный список имён (для справки и сообщений об ошибках).
func (reg Registry) Names() []string {
	names := make([]string, 0, len(reg))
	for n := range reg {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// Default возвращает все встроенные генераторы.
func Default() Registry {
	return Registry{
		"uuid":            genUUID,
		"now":             genNow,
		"fake.int":        genInt,
		"fake.digits":     genDigits,
		"fake.string":     genString,
		"fake.pick":       genPick,
		"fake.bool":       genBool,
		"fake.email":      genEmail,
		"fake.phone":      genPhone,
		"fake.card":       genCard,
		"fake.cardExpiry": genCardExpiry,
		"fake.cvv":        genCVV,
		"fake.firstName":  genFirstName,
		"fake.lastName":   genLastName,
		"fake.middleName": genMiddleName,
		"fake.fio":        genFIO,
		"fake.person":     genPerson,
		"fake.birthDate":  genBirthDate,
		"fake.kgInn":      genKgInn,
	}
}

func arg(args []string, i int, def string) string {
	if i < len(args) && args[i] != "" {
		return args[i]
	}
	return def
}

func intArg(args []string, i int, def int) (int, error) {
	s := arg(args, i, "")
	if s == "" {
		return def, nil
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, fmt.Errorf("argument %d: %q is not an integer", i+1, s)
	}
	return n, nil
}

func digits(r *rand.Rand, n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		b.WriteByte(byte('0' + r.IntN(10)))
	}
	return b.String()
}

// ${uuid} — UUID v4. Берётся из seed-генератора, поэтому воспроизводим.
func genUUID(r *rand.Rand, _ []string) (any, error) {
	var b [16]byte
	for i := range b {
		b[i] = byte(r.IntN(256))
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// ${now} — RFC3339; ${now(unix)} — секунды; ${now(2006-01-02)} — Go-формат.
func genNow(_ *rand.Rand, args []string) (any, error) {
	t := time.Now()
	switch layout := arg(args, 0, time.RFC3339); layout {
	case "unix":
		return float64(t.Unix()), nil
	case "unixms":
		return float64(t.UnixMilli()), nil
	default:
		return t.Format(layout), nil
	}
}

// ${fake.int(1,100)} — целое в [min, max].
func genInt(r *rand.Rand, args []string) (any, error) {
	lo, err := intArg(args, 0, 0)
	if err != nil {
		return nil, err
	}
	hi, err := intArg(args, 1, 1000)
	if err != nil {
		return nil, err
	}
	if hi < lo {
		return nil, fmt.Errorf("max %d < min %d", hi, lo)
	}
	return float64(lo + r.IntN(hi-lo+1)), nil
}

// ${fake.digits(6)} — строка из цифр (с ведущими нулями).
func genDigits(r *rand.Rand, args []string) (any, error) {
	n, err := intArg(args, 0, 6)
	if err != nil {
		return nil, err
	}
	return digits(r, n), nil
}

// ${fake.string(8)} — латинские буквы в нижнем регистре.
func genString(r *rand.Rand, args []string) (any, error) {
	n, err := intArg(args, 0, 8)
	if err != nil {
		return nil, err
	}
	const letters = "abcdefghijklmnopqrstuvwxyz"
	b := make([]byte, n)
	for i := range b {
		b[i] = letters[r.IntN(len(letters))]
	}
	return string(b), nil
}

// ${fake.pick(new,active,blocked)} — один из вариантов.
func genPick(r *rand.Rand, args []string) (any, error) {
	if len(args) == 0 {
		return nil, fmt.Errorf("fake.pick needs at least one option")
	}
	return args[r.IntN(len(args))], nil
}

func genBool(r *rand.Rand, _ []string) (any, error) {
	return r.IntN(2) == 1, nil
}

// ${fake.email} или ${fake.email(mycompany.kg)}.
func genEmail(r *rand.Rand, args []string) (any, error) {
	user, _ := genString(r, []string{"8"})
	return fmt.Sprintf("test.%s@%s", user, arg(args, 0, "example.com")), nil
}
