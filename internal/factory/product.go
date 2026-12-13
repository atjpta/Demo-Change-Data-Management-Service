package factory

import (
	"log"
	"strings"

	"github.com/brianvoe/gofakeit/v7"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"backend/internal/models"
)

func Product() *models.Product {
	id := uuid.Must(uuid.NewV7())
	productID := id.String()

	return &models.Product{
		ID:          id,
		ProductID:   &productID,
		SKU:         strings.ToUpper(gofakeit.LetterN(3)) + "-" + gofakeit.DigitN(9),
		PartnerSKU:  "P-" + gofakeit.DigitN(10),
		ProductName: gofakeit.ProductName(),
		Description: gofakeit.ProductDescription(),
		Color:       gofakeit.SafeColor(),
		Size:        gofakeit.RandomString([]string{"S", "M", "L", "XL"}),
		IsActive:    true,
	}
}

func Products(count int) []*models.Product {
	items := make([]*models.Product, count)
	for index := range items {
		items[index] = Product()
	}
	return items
}

func SeedProducts(db *gorm.DB, count int) error {
	if count <= 0 {
		return nil
	}
	if err := db.CreateInBatches(Products(count), 100).Error; err != nil {
		return err
	}
	log.Printf("Created %d products", count)
	return nil
}
