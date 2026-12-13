package services

import (
	"strconv"
	"strings"
	"time"
	"unicode"

	"gorm.io/gorm"

	"backend/internal/models"
	"backend/internal/types"
	"backend/internal/validation"
	"backend/pkg/cdms"
)

const productResourceName = "product"

type productCDMS struct{}

var _ cdms.Resource[types.Product] = productCDMS{}

func NewProductCDMS(db *gorm.DB) *cdms.Processor[types.Product] {
	return cdms.NewProcessor(db, productCDMS{})
}

func (productCDMS) Name() string { return productResourceName }

func (productCDMS) Key(product types.Product) string { return product.ProductID }

func (productCDMS) Normalize(product types.Product) types.Product {
	product.ProductID = strings.TrimSpace(product.ProductID)
	product.SKU = strings.TrimSpace(product.SKU)
	product.PartnerSKU = strings.TrimSpace(product.PartnerSKU)
	if product.PartnerSKU == "" {
		product.PartnerSKU = product.SKU
	}
	product.ProductName = strings.Join(strings.Fields(product.ProductName), " ")
	product.Description = strings.TrimSpace(product.Description)
	product.Color = strings.TrimSpace(product.Color)
	product.Size = strings.ToUpper(strings.TrimSpace(product.Size))
	return product
}

func (productCDMS) Validate(product types.Product) []string {
	validationErrors := validation.ProductValidate(product)
	if strings.ContainsFunc(product.SKU, unicode.IsSpace) {
		validationErrors = append(validationErrors, "sku: must not contain whitespace")
	}
	if strings.ContainsFunc(product.PartnerSKU, unicode.IsSpace) {
		validationErrors = append(validationErrors, "partnerSKU: must not contain whitespace")
	}
	return validationErrors
}

func (productCDMS) FindStates(tx *gorm.DB, productIDs []string) (map[string]cdms.State, error) {
	var rows []struct {
		ProductID       string
		SourceChangedAt time.Time
		ContentHash     string
	}
	err := tx.Model(&models.Product{}).
		Select("product_id, source_changed_at, content_hash").
		Where("product_id IN ?", productIDs).
		Find(&rows).Error
	if err != nil {
		return nil, err
	}
	states := make(map[string]cdms.State, len(rows))
	for _, row := range rows {
		states[row.ProductID] = cdms.State{ChangedAt: row.SourceChangedAt, Hash: row.ContentHash}
	}
	return states, nil
}

func (productCDMS) Create(tx *gorm.DB, items []cdms.Item[types.Product]) error {
	products := make([]*models.Product, len(items))
	for index, item := range items {
		productID := item.Key
		products[index] = &models.Product{
			ProductID:       &productID,
			SKU:             item.Data.SKU,
			PartnerSKU:      item.Data.PartnerSKU,
			ProductName:     item.Data.ProductName,
			Description:     item.Data.Description,
			Color:           item.Data.Color,
			Size:            item.Data.Size,
			IsActive:        item.Data.IsActive,
			SourceChangedAt: item.ChangedAt,
			ContentHash:     item.Hash,
		}
	}
	return tx.CreateInBatches(products, 500).Error
}

func (productCDMS) Update(tx *gorm.DB, items []cdms.Item[types.Product]) error {
	for _, item := range items {
		err := tx.Model(&models.Product{}).Where("product_id = ?", item.Key).Updates(map[string]any{
			"sku":               item.Data.SKU,
			"partner_sku":       item.Data.PartnerSKU,
			"product_name":      item.Data.ProductName,
			"description":       item.Data.Description,
			"color":             item.Data.Color,
			"size":              item.Data.Size,
			"is_active":         item.Data.IsActive,
			"source_changed_at": item.ChangedAt,
			"content_hash":      item.Hash,
		}).Error
		if err != nil {
			return err
		}
	}
	return nil
}

func ProductRecordFromWebhook(event types.ProductEvent) cdms.Record[types.Product] {
	data := event.Data
	return cdms.Record[types.Product]{
		Source:    cdms.SourceWebhook,
		SourceRef: event.EventID,
		ChangedAt: event.OccurredAt,
		Data: types.Product{
			ProductID:   string(data.ProductID),
			SKU:         data.SKU,
			PartnerSKU:  data.PartnerSKU,
			ProductName: data.ProductName,
			Description: data.Description,
			Color:       data.Color,
			Size:        data.Size,
			IsActive:    data.IsActive != nil && *data.IsActive,
		},
	}
}

func ProductRecordFromExcelRow(jobID string, rowNumber int, receivedAt time.Time, row types.ExcelProductRow) cdms.Record[types.Product] {
	return cdms.Record[types.Product]{
		Source:    cdms.SourceUpload,
		SourceRef: jobID + "#" + strconv.Itoa(rowNumber),
		ChangedAt: receivedAt,
		Data: types.Product{
			ProductID:   row.ProductID,
			SKU:         row.SKU,
			PartnerSKU:  row.PartnerSKU,
			ProductName: row.ProductName,
			Description: row.Description,
			Color:       row.Color,
			Size:        row.Size,
			IsActive:    row.IsActive,
		},
	}
}

func ProductRecordFromVietful(product types.VietfulProduct, fetchedAt time.Time) cdms.Record[types.Product] {
	changedAt := product.UpdatedAt
	if changedAt.IsZero() {
		changedAt = fetchedAt
	}
	return cdms.Record[types.Product]{
		Source:    cdms.SourceFetch,
		SourceRef: "vietful:" + strconv.Itoa(product.ProductID),
		ChangedAt: changedAt,
		Data: types.Product{
			ProductID:   strconv.Itoa(product.ProductID),
			SKU:         product.SKU,
			PartnerSKU:  product.PartnerSKU,
			ProductName: product.ProductName,
			Description: product.Description,
			Color:       product.Color,
			Size:        product.Size,
			IsActive:    product.IsActive,
		},
	}
}
