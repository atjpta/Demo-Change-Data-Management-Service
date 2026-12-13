package services

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/xuri/excelize/v2"
	"gorm.io/gorm"

	"backend/internal/models"
	"backend/internal/types"
	"backend/internal/validation"
	"backend/pkg/cdms"
)

const (
	uploadBatchSize  = 500
	maxLoggedInvalid = 20
)

var ErrJobNotFound = errors.New("upload job not found")

var (
	excelColumns         = []string{"productId", "sku", "partnerSKU", "productName", "description", "color", "size", "isActive"}
	excelRequiredColumns = []string{"productId", "sku", "productName"}
)

type UploadService struct {
	config      types.UploadConfig
	db          *gorm.DB
	productCDMS *cdms.Processor[types.Product]
}

func NewUploadService(config types.UploadConfig, db *gorm.DB, productCDMS *cdms.Processor[types.Product]) (*UploadService, error) {
	if err := os.MkdirAll(config.Dir, 0o755); err != nil {
		return nil, fmt.Errorf("create upload dir: %w", err)
	}
	service := &UploadService{config: config, db: db, productCDMS: productCDMS}
	go service.resumePendingJobs()
	return service, nil
}

func (service *UploadService) Dir() string { return service.config.Dir }

func (service *UploadService) Enqueue(ctx context.Context, path, filename string) (uuid.UUID, error) {
	job := models.UploadJob{
		ID:         uuid.Must(uuid.NewV7()),
		Resource:   service.productCDMS.ResourceName(),
		Filename:   filename,
		FilePath:   path,
		Status:     models.UploadJobQueued,
		Result:     "{}",
		ReceivedAt: time.Now(),
	}
	if err := service.db.WithContext(ctx).Create(&job).Error; err != nil {
		return uuid.Nil, fmt.Errorf("save upload job: %w", err)
	}
	log.Printf("[upload %s] queued %q", job.ID, job.Filename)
	go service.process(job.ID)
	return job.ID, nil
}

func (service *UploadService) GetJob(ctx context.Context, jobID uuid.UUID) (*models.UploadJob, error) {
	var job models.UploadJob
	err := service.db.WithContext(ctx).Take(&job, "id = ?", jobID).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, ErrJobNotFound
	}
	return &job, err
}

func (service *UploadService) resumePendingJobs() {
	var pendingJobs []models.UploadJob
	err := service.db.Select("id", "filename", "last_committed_row").
		Where("status IN ?", []string{models.UploadJobQueued, models.UploadJobProcessing}).
		Order("received_at").Find(&pendingJobs).Error
	if err != nil {
		log.Printf("[upload] cannot load pending jobs: %v", err)
		return
	}
	for _, job := range pendingJobs {
		log.Printf("[upload %s] resuming %q after row %d", job.ID, job.Filename, job.LastCommittedRow)
		go service.process(job.ID)
	}
}

func (service *UploadService) process(jobID uuid.UUID) {
	ctx := context.Background()
	logJob := func(format string, arguments ...any) {
		log.Printf("[upload "+jobID.String()+"] "+format, arguments...)
	}

	job, err := service.GetJob(ctx, jobID)
	if err != nil {
		logJob("cannot load job: %v", err)
		return
	}
	if job.Status == models.UploadJobDone || job.Status == models.UploadJobFailed {
		return
	}
	start := time.Now()
	startUpdates := map[string]any{"status": models.UploadJobProcessing}
	if job.StartedAt == nil {
		startUpdates["started_at"] = start
	}
	if err := service.db.Model(job).Updates(startUpdates).Error; err != nil {
		logJob("cannot mark processing: %v", err)
		return
	}

	totals := cdms.Totals{}
	_ = json.Unmarshal([]byte(job.Result), &totals)
	dataRows, warning, err := service.importRows(ctx, job, totals, logJob)
	if err != nil {
		service.db.Model(job).Updates(map[string]any{
			"status": models.UploadJobFailed, "error": err.Error(), "finished_at": time.Now(),
		})
		logJob("failed: %v (file kept at %s)", err, job.FilePath)
		return
	}

	encodedTotals, _ := json.Marshal(totals)
	err = service.db.Model(job).Updates(map[string]any{
		"status": models.UploadJobDone, "error": warning, "total_rows": dataRows,
		"result": string(encodedTotals), "finished_at": time.Now(),
	}).Error
	if err != nil {
		logJob("cannot mark done: %v", err)
		return
	}
	os.Remove(job.FilePath)
	logJob("done %q: %d rows; result: %s in %s", job.Filename, dataRows, totals, time.Since(start).Round(time.Millisecond))
}

func (service *UploadService) importRows(ctx context.Context, job *models.UploadJob, totals cdms.Totals, logJob func(string, ...any)) (int, string, error) {
	file, err := excelize.OpenFile(job.FilePath)
	if err != nil {
		return 0, "", fmt.Errorf("cannot open file: %w", err)
	}
	defer file.Close()

	rows, err := file.Rows(file.GetSheetList()[0])
	if err != nil {
		return 0, "", fmt.Errorf("cannot read sheet: %w", err)
	}
	defer rows.Close()

	if !rows.Next() {
		return 0, "", errors.New("file is empty")
	}
	header, err := rows.Columns()
	if err != nil {
		return 0, "", fmt.Errorf("cannot read header: %w", err)
	}
	columnIndex, missing := mapExcelHeader(header)
	if len(missing) > 0 {
		return 0, "", fmt.Errorf("missing required columns %v", missing)
	}

	var (
		rowNumber     = 1
		dataRows      int
		loggedInvalid int
		warning       string
		seen          = map[string]int{}
		batch         = make([]cdms.Record[types.Product], 0, uploadBatchSize)
		batchLastRow  int
	)
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		report, err := service.productCDMS.Process(ctx, batch)
		totals.Add(report)
		if err != nil {
			return fmt.Errorf("batch ending at row %d: %w", batchLastRow, err)
		}
		for position, outcome := range report.Outcomes {
			if outcome.Action == cdms.ActionInvalid && loggedInvalid < maxLoggedInvalid {
				loggedInvalid++
				logJob("%s invalid: %v", batch[position].SourceRef, outcome.Errors)
			}
		}
		encodedTotals, _ := json.Marshal(totals)
		err = service.db.Model(job).Updates(map[string]any{
			"last_committed_row": batchLastRow, "total_rows": dataRows, "result": string(encodedTotals),
		}).Error
		if err != nil {
			return fmt.Errorf("save progress: %w", err)
		}
		logJob("committed up to row %d: %s", batchLastRow, report)
		batch = batch[:0]
		return nil
	}

	for rows.Next() {
		rowNumber++
		columns, err := rows.Columns()
		if err != nil {
			return dataRows, "", fmt.Errorf("cannot read row %d: %w", rowNumber, err)
		}
		if isEmptyRow(columns) {
			continue
		}
		dataRows++
		if dataRows > service.config.MaxRows {
			dataRows--
			warning = fmt.Sprintf("stopped: more than %d data rows, the rest is ignored", service.config.MaxRows)
			logJob("%s", warning)
			break
		}

		row, rowErrors := parseExcelRow(columns, columnIndex)
		if firstRow, duplicated := seen[row.ProductID]; duplicated && row.ProductID != "" {
			rowErrors = append(rowErrors, "productId: duplicated in file (first at row "+strconv.Itoa(firstRow)+")")
		}
		if len(rowErrors) == 0 {
			seen[row.ProductID] = rowNumber
		}
		if rowNumber <= job.LastCommittedRow {
			continue
		}

		record := ProductRecordFromExcelRow(job.ID.String(), rowNumber, job.ReceivedAt, row)
		record.SourceErrors = rowErrors
		batch = append(batch, record)
		batchLastRow = rowNumber
		if len(batch) == uploadBatchSize {
			if err := flush(); err != nil {
				return dataRows, "", err
			}
		}
	}
	if err := rows.Error(); err != nil {
		return dataRows, "", fmt.Errorf("cannot read rows: %w", err)
	}
	if err := flush(); err != nil {
		return dataRows, "", err
	}
	return dataRows, warning, nil
}

func mapExcelHeader(header []string) (map[string]int, []string) {
	canonical := make(map[string]string, len(excelColumns))
	for _, column := range excelColumns {
		canonical[strings.ToLower(column)] = column
	}
	columnIndex := map[string]int{}
	for position, headerName := range header {
		if name, ok := canonical[strings.ToLower(strings.TrimSpace(headerName))]; ok {
			columnIndex[name] = position
		}
	}
	var missing []string
	for _, column := range excelRequiredColumns {
		if _, ok := columnIndex[column]; !ok {
			missing = append(missing, column)
		}
	}
	return columnIndex, missing
}

func parseExcelRow(columns []string, columnIndex map[string]int) (types.ExcelProductRow, []string) {
	get := func(name string) string {
		position, ok := columnIndex[name]
		if !ok || position >= len(columns) {
			return ""
		}
		return strings.TrimSpace(columns[position])
	}

	row := types.ExcelProductRow{
		ProductID:   get("productId"),
		SKU:         get("sku"),
		PartnerSKU:  get("partnerSKU"),
		ProductName: get("productName"),
		Description: get("description"),
		Color:       get("color"),
		Size:        get("size"),
		IsActive:    true,
	}

	var rowErrors []string
	if rawIsActive := get("isActive"); rawIsActive != "" {
		isActive, err := strconv.ParseBool(rawIsActive)
		if err != nil {
			rowErrors = append(rowErrors, "isActive: must be true or false")
		}
		row.IsActive = isActive
	}
	return row, append(rowErrors, validation.ProductValidate(row)...)
}

func isEmptyRow(columns []string) bool {
	for _, column := range columns {
		if strings.TrimSpace(column) != "" {
			return false
		}
	}
	return true
}
