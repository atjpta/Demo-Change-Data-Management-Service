package cdms

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"hash/fnv"
	"slices"
	"strconv"
	"strings"
	"time"

	"gorm.io/gorm"
)

const (
	maxAttempts    = 3
	retryBaseDelay = 200 * time.Millisecond
	changeLogBatch = 500
	timePrecision  = time.Microsecond
)

type Processor[T any] struct {
	db       *gorm.DB
	resource Resource[T]
}

func NewProcessor[T any](db *gorm.DB, resource Resource[T]) *Processor[T] {
	return &Processor[T]{db: db, resource: resource}
}

func (processor *Processor[T]) ResourceName() string { return processor.resource.Name() }

func (processor *Processor[T]) Process(ctx context.Context, records []Record[T]) (Report, error) {
	report := Report{Outcomes: make([]Outcome, len(records))}
	if len(records) == 0 {
		return report, nil
	}
	items, rejectedLogs := processor.prepare(records, report.Outcomes)

	var err error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		err = processor.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
			return processor.persist(tx, items, rejectedLogs, report.Outcomes)
		})
		if err == nil || ctx.Err() != nil || attempt == maxAttempts {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(retryBaseDelay * time.Duration(attempt)):
		}
	}
	if err == nil {
		return report, nil
	}

	failedLogs := slices.Clone(rejectedLogs)
	for _, item := range items {
		errorMessages := []string{err.Error()}
		report.Outcomes[item.position] = Outcome{Key: item.Key, Action: ActionFailed, Errors: errorMessages}
		failedLogs = append(failedLogs, newChangeLog(processor.resource.Name(), item.Key, item.Record, ActionFailed, errorMessages))
	}
	_ = processor.db.WithContext(context.WithoutCancel(ctx)).CreateInBatches(failedLogs, changeLogBatch).Error
	return report, err
}

func (processor *Processor[T]) prepare(records []Record[T], outcomes []Outcome) ([]Item[T], []ChangeLog) {
	resourceName := processor.resource.Name()
	items := make([]Item[T], 0, len(records))
	itemIndexByKey := make(map[string]int, len(records))
	var rejectedLogs []ChangeLog

	reject := func(position int, key string, record Record[T], action Action, errorMessages []string) {
		outcomes[position] = Outcome{Key: key, Action: action, Errors: errorMessages}
		rejectedLogs = append(rejectedLogs, newChangeLog(resourceName, key, record, action, errorMessages))
	}

	for position, record := range records {
		record.Data = processor.resource.Normalize(record.Data)
		if record.ChangedAt.IsZero() {
			record.ChangedAt = time.Now()
		}
		record.ChangedAt = record.ChangedAt.UTC().Truncate(timePrecision)
		key := processor.resource.Key(record.Data)

		validationErrors := uniqueMessages(slices.Concat(record.SourceErrors, processor.resource.Validate(record.Data)))
		if len(validationErrors) > 0 {
			reject(position, key, record, ActionInvalid, validationErrors)
			continue
		}
		contentHash, err := hashContent(record.Data)
		if err != nil {
			reject(position, key, record, ActionInvalid, []string{"cannot hash data: " + err.Error()})
			continue
		}

		item := Item[T]{Record: record, Key: key, Hash: contentHash, position: position}
		existingIndex, duplicated := itemIndexByKey[key]
		if !duplicated {
			itemIndexByKey[key] = len(items)
			items = append(items, item)
			continue
		}
		existing := items[existingIndex]
		if item.ChangedAt.Before(existing.ChangedAt) {
			reject(position, key, record, ActionDuplicate, []string{"newer record with same key in batch"})
			continue
		}
		reject(existing.position, key, existing.Record, ActionDuplicate, []string{"newer record with same key in batch"})
		items[existingIndex] = item
	}
	return items, rejectedLogs
}

func (processor *Processor[T]) persist(tx *gorm.DB, items []Item[T], rejectedLogs []ChangeLog, outcomes []Outcome) error {
	resourceName := processor.resource.Name()
	changeLogs := make([]ChangeLog, 0, len(rejectedLogs)+len(items))
	changeLogs = append(changeLogs, rejectedLogs...)

	if len(items) > 0 {
		keys := make([]string, len(items))
		for index, item := range items {
			keys[index] = item.Key
		}
		if err := lockKeys(tx, resourceName, keys); err != nil {
			return err
		}
		states, err := processor.resource.FindStates(tx, keys)
		if err != nil {
			return err
		}

		var toCreate, toUpdate []Item[T]
		for _, item := range items {
			state, exists := states[item.Key]
			var action Action
			switch {
			case !exists:
				action = ActionCreated
				toCreate = append(toCreate, item)
			case item.ChangedAt.Before(state.ChangedAt):
				action = ActionStale
			case item.Hash == state.Hash:
				action = ActionUnchanged
				if item.ChangedAt.After(state.ChangedAt) {
					toUpdate = append(toUpdate, item)
				}
			default:
				action = ActionUpdated
				toUpdate = append(toUpdate, item)
			}
			outcomes[item.position] = Outcome{Key: item.Key, Action: action}
			changeLogs = append(changeLogs, newChangeLog(resourceName, item.Key, item.Record, action, nil))
		}

		if len(toCreate) > 0 {
			if err := processor.resource.Create(tx, toCreate); err != nil {
				return err
			}
		}
		if len(toUpdate) > 0 {
			if err := processor.resource.Update(tx, toUpdate); err != nil {
				return err
			}
		}
	}

	if len(changeLogs) == 0 {
		return nil
	}
	return tx.CreateInBatches(changeLogs, changeLogBatch).Error
}

func uniqueMessages(messages []string) []string {
	seen := make(map[string]bool, len(messages))
	unique := messages[:0]
	for _, message := range messages {
		if !seen[message] {
			seen[message] = true
			unique = append(unique, message)
		}
	}
	return unique
}

func hashContent(data any) (string, error) {
	encoded, err := json.Marshal(data)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func lockKeys(tx *gorm.DB, resourceName string, keys []string) error {
	lockIDs := make([]int64, len(keys))
	for index, key := range keys {
		hasher := fnv.New64a()
		hasher.Write([]byte(resourceName + ":" + key))
		lockIDs[index] = int64(hasher.Sum64())
	}
	slices.Sort(lockIDs)
	lockIDs = slices.Compact(lockIDs)

	lockIDTexts := make([]string, len(lockIDs))
	for index, lockID := range lockIDs {
		lockIDTexts[index] = strconv.FormatInt(lockID, 10)
	}
	arrayLiteral := "{" + strings.Join(lockIDTexts, ",") + "}"
	return tx.Exec(`SELECT pg_advisory_xact_lock(lock_id)
		FROM unnest(CAST(? AS text)::bigint[]) WITH ORDINALITY AS locks(lock_id, position)
		ORDER BY position`, arrayLiteral).Error
}
