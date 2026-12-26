package gen

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"time"
)

// Тестовые BIN-префиксы. Это заведомо тестовые/служебные диапазоны,
// чтобы случайно не сгенерировать номер реальной чужой карты.
// Свой BIN (например, от вашего процессинга) передавай цифрами: ${fake.card(9417)}.
var cardBins = map[string]string{
	"visa":   "411111",
	"mc":     "555555",
	"mir":    "220000",
	"elcard": "941700", // проверь BIN Элкарт у своего процессинга
}

// ${fake.card} / ${fake.card(visa)} / ${fake.card(mc)} / ${fake.card(9417,16)}
// Номер всегда проходит проверку Луна.
func genCard(r *rand.Rand, args []string) (any, error) {
	kind := arg(args, 0, "visa")
	prefix, ok := cardBins[strings.ToLower(kind)]
	if !ok {
		if strings.Trim(kind, "0123456789") != "" {
			return nil, fmt.Errorf("unknown card type %q (use visa, mc, mir, elcard or digits of a BIN)", kind)
		}
		prefix = kind
	}
	length, err := intArg(args, 1, 16)
	if err != nil {
		return nil, err
	}
	if length < len(prefix)+1 || length > 19 {
		return nil, fmt.Errorf("bad card length %d for prefix %s", length, prefix)
	}

	body := prefix + digits(r, length-len(prefix)-1)
	return body + string(rune('0'+LuhnCheckDigit(body))), nil
}

// LuhnCheckDigit считает контрольную цифру для номера без неё.
func LuhnCheckDigit(number string) int {
	sum := 0
	// Идём справа налево; так как контрольной цифры ещё нет,
	// удваиваем каждую первую, третью... цифру с конца.
	double := true
	for i := len(number) - 1; i >= 0; i-- {
		d := int(number[i] - '0')
		if double {
			d *= 2
			if d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return (10 - sum%10) % 10
}

// LuhnValid проверяет полный номер (с контрольной цифрой).
func LuhnValid(number string) bool {
	if len(number) < 2 || strings.Trim(number, "0123456789") != "" {
		return false
	}
	last := int(number[len(number)-1] - '0')
	return LuhnCheckDigit(number[:len(number)-1]) == last
}

// ${fake.cardExpiry} — "MM/YY" в будущем (1–5 лет).
func genCardExpiry(r *rand.Rand, _ []string) (any, error) {
	t := time.Now().AddDate(1+r.IntN(5), 0, 0)
	return fmt.Sprintf("%02d/%02d", 1+r.IntN(12), t.Year()%100), nil
}

func genCVV(r *rand.Rand, _ []string) (any, error) {
	return digits(r, 3), nil
}

var phonePrefixes = map[string][]string{
	// Кыргызстан: +996 и код оператора, дальше 6 цифр.
	"kg": {"500", "502", "505", "507", "508", "550", "551", "552", "553", "554", "555", "556", "557",
		"700", "701", "702", "703", "704", "705", "706", "707", "708", "709",
		"770", "771", "772", "773", "774", "775", "776", "777", "778", "779",
		"220", "221", "222", "223", "224", "225", "226", "227"},
	// Россия: +7 9XX
	"ru": {"900", "901", "902", "903", "904", "905", "906", "909", "910", "911", "912", "915", "916", "917", "919",
		"920", "921", "925", "926", "929", "950", "951", "952", "953", "960", "961", "962", "965", "977", "985", "999"},
	// Казахстан: +7 7XX
	"kz": {"700", "701", "702", "705", "707", "708", "747", "771", "775", "776", "777", "778"},
}

var phoneCountryCode = map[string]string{"kg": "+996", "ru": "+7", "kz": "+7"}

// ${fake.phone(kg)} -> +996555123456
// ${fake.phone(ru)} -> +79161234567
// ${fake.phone(0555 ## ## ##)} — маска: # заменяется цифрой.
func genPhone(r *rand.Rand, args []string) (any, error) {
	a := arg(args, 0, "kg")
	if strings.Contains(a, "#") {
		var b strings.Builder
		for _, ch := range a {
			if ch == '#' {
				b.WriteByte(byte('0' + r.IntN(10)))
			} else {
				b.WriteRune(ch)
			}
		}
		return b.String(), nil
	}

	country := strings.ToLower(a)
	prefixes, ok := phonePrefixes[country]
	if !ok {
		return nil, fmt.Errorf("unknown phone country %q (use kg, ru, kz or a mask like +996555######)", a)
	}
	op := prefixes[r.IntN(len(prefixes))]
	rest := 9 - len(op)
	if country != "kg" {
		rest = 10 - len(op)
	}
	return phoneCountryCode[country] + op + digits(r, rest), nil
}

// ${fake.birthDate} / ${fake.birthDate(18,60)} — "YYYY-MM-DD", возраст в годах [min, max].
func genBirthDate(r *rand.Rand, args []string) (any, error) {
	t, err := birthTime(r, args)
	if err != nil {
		return nil, err
	}
	return t.Format("2006-01-02"), nil
}

func birthTime(r *rand.Rand, args []string) (time.Time, error) {
	minAge, err := intArg(args, 0, 18)
	if err != nil {
		return time.Time{}, err
	}
	maxAge, err := intArg(args, 1, 70)
	if err != nil {
		return time.Time{}, err
	}
	if maxAge < minAge {
		return time.Time{}, fmt.Errorf("max age %d < min age %d", maxAge, minAge)
	}
	now := time.Now()
	from := now.AddDate(-maxAge-1, 0, 1)
	to := now.AddDate(-minAge, 0, 0)
	days := int(to.Sub(from).Hours() / 24)
	return from.AddDate(0, 0, r.IntN(days+1)), nil
}

// ${fake.kgInn} / ${fake.kgInn(m)} / ${fake.kgInn(f)}
// ПИН (ИНН физлица) КР: 14 цифр = пол (1 — жен., 2 — муж.) + дата рождения DDMMYYYY + 5 цифр.
// Сверь формат с требованиями своей системы.
func genKgInn(r *rand.Rand, args []string) (any, error) {
	g, err := gender(r, arg(args, 0, ""))
	if err != nil {
		return nil, err
	}
	first := "1"
	if g == "m" {
		first = "2"
	}
	born, err := birthTime(r, nil)
	if err != nil {
		return nil, err
	}
	return first + born.Format("02012006") + digits(r, 5), nil
}
