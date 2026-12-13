package main

import (
	"context"
	"log"
	"strconv"

	"backend/internal/config"
	"backend/internal/database"
	"backend/internal/delivery/api/router"
	v1 "backend/internal/delivery/api/v1"
	"backend/internal/delivery/worker"
	"backend/internal/services"
	"backend/internal/types"
)

func main() {
	appConfig, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	db, err := database.Connect(appConfig)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	if appConfig.DBAutoMigrate {
		if err := database.AutoMigrate(db); err != nil {
			log.Fatalf("auto migrate: %v", err)
		}
		log.Println("auto migrate: done")
	}

	// services
	productCDMS := services.NewProductCDMS(db)
	uploadService, err := services.NewUploadService(types.UploadConfig{
		Dir:     appConfig.UploadDir,
		MaxRows: appConfig.UploadMaxRows,
	}, db, productCDMS)
	if err != nil {
		log.Fatal(err)
	}

	// workers
	worker.RegisterFetchWorker(context.Background(), appConfig, db, productCDMS)

	// api
	productHandler := v1.NewProductHandler(productCDMS, uploadService, appConfig.UploadMaxMB)
	engine := router.New(appConfig.AppEnv, db, productHandler)
	if err := engine.Run(":" + strconv.Itoa(appConfig.HTTPPort)); err != nil {
		log.Fatal(err)
	}
}
