package cdms

import (
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

type ChangeLog struct {
	ID              uuid.UUID `gorm:"type:uuid;primaryKey"`
	Resource        string    `gorm:"size:50;not null;index:idx_cdms_change_logs_resource_key,priority:1"`
	ResourceKey     string    `gorm:"size:100;not null;index:idx_cdms_change_logs_resource_key,priority:2"`
	Action          string    `gorm:"size:20;not null;index"`
	Source          string    `gorm:"size:20;not null"`
	SourceRef       string    `gorm:"size:200;not null;index"`
	SourceChangedAt time.Time `gorm:"not null"`
	Data            string    `gorm:"type:jsonb;not null"`
	Errors          string    `gorm:"type:jsonb;not null;default:'[]'"`
	CreatedAt       time.Time `gorm:"not null;index"`
}

func (ChangeLog) TableName() string { return "cdms_change_logs" }

func newChangeLog[T any](resourceName, key string, record Record[T], action Action, errors []string) ChangeLog {
	data, err := json.Marshal(record.Data)
	if err != nil {
		data = []byte("null")
	}
	if errors == nil {
		errors = []string{}
	}
	encodedErrors, _ := json.Marshal(errors)
	return ChangeLog{
		ID:              uuid.Must(uuid.NewV7()),
		Resource:        resourceName,
		ResourceKey:     key,
		Action:          string(action),
		Source:          string(record.Source),
		SourceRef:       record.SourceRef,
		SourceChangedAt: record.ChangedAt,
		Data:            string(data),
		Errors:          string(encodedErrors),
	}
}
