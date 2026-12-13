package v1

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"backend/internal/services"
	"backend/internal/types"
	"backend/pkg/cdms"
)

const webhookMaxBodyBytes = 1 << 20 // 1MB

type ProductHandler struct {
	productCDMS   *cdms.Processor[types.Product]
	uploadService *services.UploadService
	uploadMaxMB   int
}

func NewProductHandler(productCDMS *cdms.Processor[types.Product], uploadService *services.UploadService, uploadMaxMB int) *ProductHandler {
	return &ProductHandler{productCDMS: productCDMS, uploadService: uploadService, uploadMaxMB: uploadMaxMB}
}

func (handler *ProductHandler) Webhook(ginContext *gin.Context) {
	var event types.ProductEvent
	body := http.MaxBytesReader(ginContext.Writer, ginContext.Request.Body, webhookMaxBodyBytes)
	if err := json.NewDecoder(body).Decode(&event); err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			ginContext.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": "payload too large (max 1MB)"})
			return
		}
		ginContext.JSON(http.StatusBadRequest, gin.H{"error": "invalid JSON", "detail": err.Error()})
		return
	}

	record := services.ProductRecordFromWebhook(event)
	record.SourceErrors = event.Validate()
	report, err := handler.productCDMS.Process(ginContext.Request.Context(), []cdms.Record[types.Product]{record})
	outcome := report.Outcomes[0]
	log.Printf("[webhook] eventId=%s %s productId=%s -> %s %v", event.EventID, event.Event, outcome.Key, outcome.Action, outcome.Errors)
	switch {
	case outcome.Action == cdms.ActionInvalid:
		ginContext.JSON(http.StatusUnprocessableEntity, gin.H{"error": "validation failed", "details": outcome.Errors})
	case err != nil:
		ginContext.JSON(http.StatusInternalServerError, gin.H{"error": "cannot process event, retry later"})
	default:
		ginContext.JSON(http.StatusOK, gin.H{"status": outcome.Action, "eventId": event.EventID, "productId": outcome.Key})
	}
}

func (handler *ProductHandler) Upload(ginContext *gin.Context) {
	ginContext.Request.Body = http.MaxBytesReader(ginContext.Writer, ginContext.Request.Body, int64(handler.uploadMaxMB)<<20)

	fileHeader, err := ginContext.FormFile("file")
	if err != nil {
		var tooLarge *http.MaxBytesError
		if errors.As(err, &tooLarge) {
			ginContext.JSON(http.StatusRequestEntityTooLarge, gin.H{"error": fmt.Sprintf("file too large (max %dMB)", handler.uploadMaxMB)})
			return
		}
		ginContext.JSON(http.StatusBadRequest, gin.H{"error": `missing form field "file"`, "detail": err.Error()})
		return
	}
	if !strings.EqualFold(filepath.Ext(fileHeader.Filename), ".xlsx") {
		ginContext.JSON(http.StatusBadRequest, gin.H{"error": "only .xlsx files are accepted"})
		return
	}

	storedFile, err := os.CreateTemp(handler.uploadService.Dir(), "upload-*.xlsx")
	if err != nil {
		ginContext.JSON(http.StatusInternalServerError, gin.H{"error": "cannot store file"})
		return
	}
	storedFile.Close()
	if err := ginContext.SaveUploadedFile(fileHeader, storedFile.Name()); err != nil {
		os.Remove(storedFile.Name())
		ginContext.JSON(http.StatusInternalServerError, gin.H{"error": "cannot store file"})
		return
	}

	jobID, err := handler.uploadService.Enqueue(ginContext.Request.Context(), storedFile.Name(), fileHeader.Filename)
	if err != nil {
		os.Remove(storedFile.Name())
		log.Printf("[upload] cannot enqueue %q: %v", fileHeader.Filename, err)
		ginContext.JSON(http.StatusInternalServerError, gin.H{"error": "cannot create upload job"})
		return
	}
	ginContext.JSON(http.StatusAccepted, gin.H{"jobId": jobID, "status": "queued"})
}

func (handler *ProductHandler) UploadStatus(ginContext *gin.Context) {
	jobID, err := uuid.Parse(ginContext.Param("jobId"))
	if err != nil {
		ginContext.JSON(http.StatusBadRequest, gin.H{"error": "invalid jobId"})
		return
	}
	job, err := handler.uploadService.GetJob(ginContext.Request.Context(), jobID)
	if errors.Is(err, services.ErrJobNotFound) {
		ginContext.JSON(http.StatusNotFound, gin.H{"error": "upload job not found"})
		return
	}
	if err != nil {
		ginContext.JSON(http.StatusInternalServerError, gin.H{"error": "cannot load upload job"})
		return
	}
	ginContext.JSON(http.StatusOK, gin.H{
		"jobId":            job.ID,
		"filename":         job.Filename,
		"status":           job.Status,
		"totalRows":        job.TotalRows,
		"lastCommittedRow": job.LastCommittedRow,
		"result":           json.RawMessage(job.Result),
		"error":            job.Error,
		"receivedAt":       job.ReceivedAt,
		"startedAt":        job.StartedAt,
		"finishedAt":       job.FinishedAt,
	})
}
