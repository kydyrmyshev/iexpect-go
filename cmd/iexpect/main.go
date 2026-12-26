package main

import (
	"os"

	"github.com/kydyrmyshev/iexpect-go"
)

func main() {
	os.Exit(iexpect.New().Run(os.Args[1:]))
}
