// demoapi — тестовое API для примеров: go run ./cmd/demoapi
package main

import (
	"flag"
	"log"
	"net/http"

	"github.com/kydyrmyshev/iexpect-go/internal/demoapi"
)

func main() {
	addr := flag.String("addr", ":8080", "listen address")
	flag.Parse()
	log.Printf("demo API listening on %s", *addr)
	log.Fatal(http.ListenAndServe(*addr, demoapi.Handler()))
}
