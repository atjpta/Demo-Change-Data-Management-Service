package main

import (
	"flag"
	"log"

	"backend/internal/config"
	"backend/internal/database"
	"backend/internal/factory"
)

func main() {
	productCount := flag.Int("products", 100, "number of products to create")
	flag.Parse()

	appConfig, err := config.Load()
	if err != nil {
		log.Fatalf("Load config: %v", err)
	}
	db, err := database.Connect(appConfig)
	if err != nil {
		log.Fatalf("Connect database: %v", err)
	}

	if err := factory.SeedProducts(db, *productCount); err != nil {
		log.Fatalf("Seed products: %v", err)
	}
}
