package main

import (
	"log"
	"shockdock/internal/app"
)

func main() {
	app := app.New()
	if err := app.Run(); err != nil {
		log.Fatalf("app run failed: %s\n", err)
	}
}
