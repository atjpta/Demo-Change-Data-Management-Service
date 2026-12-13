package cdms

import (
	"context"
	"errors"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type Checkpoint struct {
	Resource      string    `gorm:"size:50;primaryKey"`
	Source        string    `gorm:"size:20;primaryKey"`
	LastChangedAt time.Time `gorm:"not null"`
	UpdatedAt     time.Time `gorm:"not null"`
}

func (Checkpoint) TableName() string { return "cdms_checkpoints" }

func LoadCheckpoint(ctx context.Context, db *gorm.DB, resourceName string, source Source) (time.Time, error) {
	var checkpoint Checkpoint
	err := db.WithContext(ctx).
		Where("resource = ? AND source = ?", resourceName, string(source)).
		Take(&checkpoint).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return time.Time{}, nil
	}
	return checkpoint.LastChangedAt, err
}

func SaveCheckpoint(ctx context.Context, db *gorm.DB, resourceName string, source Source, lastChangedAt time.Time) error {
	checkpoint := Checkpoint{Resource: resourceName, Source: string(source), LastChangedAt: lastChangedAt.UTC()}
	return db.WithContext(ctx).Clauses(clause.OnConflict{
		Columns: []clause.Column{{Name: "resource"}, {Name: "source"}},
		DoUpdates: clause.Assignments(map[string]any{
			"last_changed_at": gorm.Expr("GREATEST(cdms_checkpoints.last_changed_at, EXCLUDED.last_changed_at)"),
			"updated_at":      gorm.Expr("EXCLUDED.updated_at"),
		}),
	}).Create(&checkpoint).Error
}

func Models() []any {
	return []any{&ChangeLog{}, &Checkpoint{}}
}
