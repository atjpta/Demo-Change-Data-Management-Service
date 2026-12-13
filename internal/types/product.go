package types

import (
	"encoding/json"
	"fmt"
	"time"

	"backend/internal/validation"
)

type ProductEvent struct {
	EventID    string      `json:"eventId" validate:"required,max=100"`
	Event      string      `json:"event" validate:"required,oneof=product.created product.updated"`
	OccurredAt time.Time   `json:"occurredAt" validate:"required"`
	Data       ProductData `json:"data" validate:"required"`
}

type ProductData struct {
	ProductID   FlexString `json:"productId" validate:"required,max=100"`
	SKU         string     `json:"sku" validate:"required,max=100"`
	PartnerSKU  string     `json:"partnerSKU" validate:"max=100"`
	ProductName string     `json:"productName" validate:"required,max=500"`
	Description string     `json:"description" validate:"max=5000"`
	Color       string     `json:"color" validate:"max=100"`
	Size        string     `json:"size" validate:"max=100"`
	IsActive    *bool      `json:"isActive" validate:"required"`
}

func (event *ProductEvent) Validate() []string {
	validationErrors := validation.ProductValidate(event)
	if event.OccurredAt.After(time.Now().Add(5 * time.Minute)) {
		validationErrors = append(validationErrors, "occurredAt: must not be in the future")
	}
	return validationErrors
}

// Product là cấu trúc chuẩn hoá chung của sản phẩm: dữ liệu từ webhook, upload
// và cron job fetch đều được đưa về đây trước khi qua pipeline của pkg/cdms.
type Product struct {
	ProductID   string `json:"productId" validate:"required,max=100"`
	SKU         string `json:"sku" validate:"required,max=100"`
	PartnerSKU  string `json:"partnerSKU" validate:"required,max=100"`
	ProductName string `json:"productName" validate:"required,max=500"`
	Description string `json:"description" validate:"max=5000"`
	Color       string `json:"color" validate:"max=100"`
	Size        string `json:"size" validate:"max=100"`
	IsActive    bool   `json:"isActive"`
}

type ExcelProductRow struct {
	ProductID   string `json:"productId" validate:"required,max=100"`
	SKU         string `json:"sku" validate:"required,max=100"`
	PartnerSKU  string `json:"partnerSKU" validate:"max=100"`
	ProductName string `json:"productName" validate:"required,max=500"`
	Description string `json:"description" validate:"max=5000"`
	Color       string `json:"color" validate:"max=100"`
	Size        string `json:"size" validate:"max=100"`
	IsActive    bool   `json:"isActive"`
}

type VietfulProduct struct {
	ProductID   int       `json:"productId" validate:"required,gt=0"`
	SKU         string    `json:"sku" validate:"required,max=100"`
	PartnerSKU  string    `json:"partnerSKU" validate:"max=100"`
	ProductName string    `json:"productName" validate:"required,max=500"`
	Description string    `json:"description" validate:"max=5000"`
	Color       string    `json:"color" validate:"max=100"`
	Size        string    `json:"size" validate:"max=100"`
	IsActive    bool      `json:"isActive"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type VietfulProductQuery struct {
	PageIndex      int
	PageSize       int
	UpdatedAfter   time.Time
	AfterProductID int
}

type FlexString string

func (flexString *FlexString) UnmarshalJSON(raw []byte) error {
	if string(raw) == "null" {
		*flexString = ""
		return nil
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		*flexString = FlexString(text)
		return nil
	}
	var number json.Number
	if err := json.Unmarshal(raw, &number); err != nil {
		return fmt.Errorf("must be a string or a number")
	}
	*flexString = FlexString(number.String())
	return nil
}
