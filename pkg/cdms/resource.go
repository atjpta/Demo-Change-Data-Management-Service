package cdms

import (
	"time"

	"gorm.io/gorm"
)

type Resource[T any] interface {
	Name() string

	Normalize(data T) T
	Validate(data T) []string
	Key(data T) string

	FindStates(tx *gorm.DB, keys []string) (map[string]State, error)
	Create(tx *gorm.DB, items []Item[T]) error
	Update(tx *gorm.DB, items []Item[T]) error
}

type State struct {
	ChangedAt time.Time
	Hash      string
}

type Item[T any] struct {
	Record[T]
	Key  string
	Hash string

	position int
}
