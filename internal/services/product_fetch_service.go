package services

import (
	"context"
	"log"
	"time"

	"gorm.io/gorm"

	"backend/internal/types"
	"backend/internal/validation"
	"backend/pkg/cdms"
)

const fetchMaxPages = 10000

type FetchService struct {
	db          *gorm.DB
	client      *VietfulClient
	productCDMS *cdms.Processor[types.Product]
	pageSize    int
}

func NewFetchService(db *gorm.DB, client *VietfulClient, productCDMS *cdms.Processor[types.Product], pageSize int) *FetchService {
	return &FetchService{db: db, client: client, productCDMS: productCDMS, pageSize: pageSize}
}

func (service *FetchService) PageSize() int { return service.pageSize }

func (service *FetchService) Fetch(ctx context.Context) {
	start := time.Now()
	resourceName := service.productCDMS.ResourceName()

	checkpoint, err := cdms.LoadCheckpoint(ctx, service.db, resourceName, cdms.SourceFetch)
	if err != nil {
		log.Printf("[fetch] failed: cannot load checkpoint: %v", err)
		return
	}
	if checkpoint.IsZero() {
		log.Printf("[fetch] no checkpoint, fetching all products")
	} else {
		log.Printf("[fetch] fetching products updated after %s", checkpoint.Format(time.RFC3339Nano))
	}

	var total, loggedInvalid int
	totals := cdms.Totals{}
	newestUpdatedAt := checkpoint
	query := types.VietfulProductQuery{PageSize: service.pageSize, UpdatedAfter: checkpoint}

	for page := 0; page < fetchMaxPages; page++ {
		query.PageIndex = page
		fetchedAt := time.Now()
		items, err := service.client.ListProducts(ctx, query)
		if err != nil {
			log.Printf("[fetch] failed at page %d: %v (checkpoint not moved)", page, err)
			return
		}

		records := make([]cdms.Record[types.Product], len(items))
		for index, product := range items {
			total++
			if updatedAt := product.UpdatedAt.Truncate(time.Microsecond); updatedAt.After(newestUpdatedAt) {
				newestUpdatedAt = updatedAt
			}
			records[index] = ProductRecordFromVietful(product, fetchedAt)
			records[index].SourceErrors = validation.ProductValidate(product)
		}

		report, err := service.productCDMS.Process(ctx, records)
		totals.Add(report)
		if err != nil {
			log.Printf("[fetch] page %d failed, rolled back: %v (checkpoint not moved)", page, err)
			return
		}
		for position, outcome := range report.Outcomes {
			if outcome.Action == cdms.ActionInvalid && loggedInvalid < maxLoggedInvalid {
				loggedInvalid++
				log.Printf("[fetch] %s invalid: %v", records[position].SourceRef, outcome.Errors)
			}
		}

		if len(items) < service.pageSize {
			break
		}
		lastProduct := items[len(items)-1]
		query.UpdatedAfter = lastProduct.UpdatedAt
		query.AfterProductID = lastProduct.ProductID
	}

	if newestUpdatedAt.After(checkpoint) {
		if err := cdms.SaveCheckpoint(ctx, service.db, resourceName, cdms.SourceFetch, newestUpdatedAt); err != nil {
			log.Printf("[fetch] cannot save checkpoint: %v", err)
		}
	}
	log.Printf("[fetch] done: %d items; result: %s in %s", total, totals, time.Since(start).Round(time.Millisecond))
}
