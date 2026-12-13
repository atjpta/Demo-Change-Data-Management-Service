package main

import (
	"flag"
	"log"

	"backend/internal/config"
	"backend/internal/database"
)

func main() {
	verbose := flag.Bool("v", false, "print SQL statements")
	fresh := flag.Bool("fresh", false, "drop all tables, then create them again")
	flag.Parse()

	appConfig, err := config.Load()
	if err != nil {
		log.Fatalf("Load config: %v", err)
	}
	if *fresh && appConfig.AppEnv == "production" {
		log.Fatal("-fresh is not allowed when APP_ENV=production")
	}

	db, err := database.Connect(appConfig)
	if err != nil {
		log.Fatalf("Connect database: %v", err)
	}
	if *verbose {
		db = db.Debug()
	}

	if *fresh {
		if err := database.DropAll(db); err != nil {
			log.Fatalf("Drop tables: %v", err)
		}
		log.Println("Dropped all tables")
	}
	if err := database.AutoMigrate(db); err != nil {
		log.Fatalf("Auto migrate: %v", err)
	}
	log.Println("Auto migrate: done")
}
