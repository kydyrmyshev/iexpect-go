// Пример своего бинарника с дополнительными генератором и оператором:
//
//	go build -o bin/myexpect ./examples/custom
//	bin/myexpect run tests/
package main

import (
	"errors"
	"fmt"
	"math/rand/v2"
	"os"

	"github.com/kydyrmyshev/iexpect-go"
	"github.com/kydyrmyshev/iexpect-go/gen"
	"github.com/kydyrmyshev/iexpect-go/matcher"
)

func main() {
	app := iexpect.New()

	// ${bank.account} в тестах
	app.Gens["bank.account"] = func(r *rand.Rand, args []string) (any, error) {
		return fmt.Sprintf("1280%012d", r.Int64N(1_000_000_000_000)), nil
	}

	// data.card: { $luhn: true }
	app.Matchers.Register("$luhn", func(_ *matcher.Engine, actual any, exists bool, arg any) error {
		s, _ := actual.(string)
		if !gen.LuhnValid(s) {
			return errors.New("not a valid card number")
		}
		return nil
	})

	os.Exit(app.Run(os.Args[1:]))
}
