package models

import (
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

type Product struct {
	ID              uuid.UUID `gorm:"type:uuid;primaryKey" json:"id"`
	ProductID       *string   `gorm:"size:100;uniqueIndex" json:"productId"`
	SKU             string    `gorm:"size:100;not null;index" json:"sku"`
	PartnerSKU      string    `gorm:"size:100;not null;index" json:"partnerSKU"`
	ProductName     string    `gorm:"size:500;not null" json:"productName"`
	Description     string    `gorm:"type:text;not null" json:"description"`
	Color           string    `gorm:"size:100;not null" json:"color"`
	Size            string    `gorm:"size:100;not null" json:"size"`
	IsActive        bool      `gorm:"not null" json:"isActive"`
	SourceChangedAt time.Time `gorm:"not null;default:'1970-01-01 00:00:00+00'" json:"sourceChangedAt"`
	ContentHash     string    `gorm:"size:64;not null;default:''" json:"-"`

	CreatedAt time.Time `gorm:"not null" json:"createdAt"`
	UpdatedAt time.Time `gorm:"not null;index" json:"updatedAt"`
}

func (product *Product) BeforeCreate(*gorm.DB) error {
	if product.ID != uuid.Nil {
		return nil
	}
	id, err := uuid.NewV7()
	if err != nil {
		return err
	}
	product.ID = id
	return nil
}

func (product *Product) BeforeSave(*gorm.DB) error {
	if product.PartnerSKU == "" {
		product.PartnerSKU = product.SKU
	}
	return nil
}
