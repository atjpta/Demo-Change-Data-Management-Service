package worker

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"backend/internal/config"
	"backend/internal/services"
	"backend/internal/types"
	"backend/pkg/cdms"
)

func RegisterFetchWorker(ctx context.Context, appConfig *config.Config, db *gorm.DB, productCDMS *cdms.Processor[types.Product]) {
	if appConfig.FetchInterval <= 0 {
		log.Println("[fetch] disabled (FETCH_INTERVAL=0)")
		return
	}

	vietfulClient := services.NewVietfulClient(types.VietfulConfig{
		BaseURL:      appConfig.VietfulBaseURL,
		AuthURL:      appConfig.VietfulAuthURL,
		Realm:        appConfig.VietfulRealm,
		ClientID:     appConfig.VietfulClientID,
		ClientSecret: appConfig.VietfulClientSecret,
	})
	fetchService := services.NewFetchService(db, vietfulClient, productCDMS, appConfig.FetchPageSize)

	go newFetchWorker(fetchService, appConfig.FetchInterval).run(ctx)
}

type fetchWorker struct {
	service  *services.FetchService
	interval time.Duration
}

func newFetchWorker(service *services.FetchService, interval time.Duration) *fetchWorker {
	return &fetchWorker{service: service, interval: interval}
}

func (worker *fetchWorker) run(ctx context.Context) {
	log.Printf("[fetch] started, every %s, page size %d", worker.interval, worker.service.PageSize())
	ticker := time.NewTicker(worker.interval)
	defer ticker.Stop()
	for {
		worker.service.Fetch(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
