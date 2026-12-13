package models

import (
	"time"

	"github.com/google/uuid"
)

const (
	UploadJobQueued     = "queued"
	UploadJobProcessing = "processing"
	UploadJobDone       = "done"
	UploadJobFailed     = "failed"
)

type UploadJob struct {
	ID       uuid.UUID `gorm:"type:uuid;primaryKey"`
	Resource string    `gorm:"size:50;not null"`
	Filename string    `gorm:"size:255;not null"`
	FilePath string    `gorm:"size:500;not null"`
	Status   string    `gorm:"size:20;not null;index"`

	LastCommittedRow int    `gorm:"not null;default:0"`
	TotalRows        int    `gorm:"not null;default:0"`
	Result           string `gorm:"type:jsonb;not null;default:'{}'"`
	Error            string `gorm:"type:text;not null;default:''"`

	ReceivedAt time.Time `gorm:"not null"`
	StartedAt  *time.Time
	FinishedAt *time.Time
	CreatedAt  time.Time `gorm:"not null"`
	UpdatedAt  time.Time `gorm:"not null"`
}
