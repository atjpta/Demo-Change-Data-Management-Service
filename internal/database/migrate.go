package database

import (
	"gorm.io/gorm"

	"backend/internal/models"
	"backend/pkg/cdms"
)

func Models() []any {
	return append([]any{
		&models.Product{},
		&models.UploadJob{},
	}, cdms.Models()...)
}

func AutoMigrate(db *gorm.DB) error {
	return db.AutoMigrate(Models()...)
}

func DropAll(db *gorm.DB) error {
	return db.Migrator().DropTable(Models()...)
}
