package main

import (
	"log"
	"os"

	"shockdock/internal/app"
	"shockdock/pkg/vigembus"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--uninstall-owned-vigembus" {
		restart, err := vigembus.UninstallOwned()
		if err != nil {
			log.Fatal(err)
		}
		if restart {
			os.Exit(3010)
		}
		return
	}
	app := app.New()
	if err := app.Run(); err != nil {
		log.Fatalf("app run failed: %s\n", err)
	}
}
