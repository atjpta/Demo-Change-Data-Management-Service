package router

import (
	"net/http"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"

	v1 "backend/internal/delivery/api/v1"
)

func New(appEnvironment string, db *gorm.DB, productHandler *v1.ProductHandler) *gin.Engine {
	if appEnvironment == "production" {
		gin.SetMode(gin.ReleaseMode)
	}
	engine := gin.Default()
	_ = engine.SetTrustedProxies(nil)
	engine.MaxMultipartMemory = 8 << 20

	engine.GET("/health", func(ginContext *gin.Context) {
		sqlDatabase, err := db.DB()
		if err == nil {
			err = sqlDatabase.PingContext(ginContext)
		}
		if err != nil {
			ginContext.JSON(http.StatusServiceUnavailable, gin.H{"status": "error", "database": "down"})
			return
		}
		ginContext.JSON(http.StatusOK, gin.H{"status": "ok", "database": "up"})
	})

	api := engine.Group("/api/v1")
	api.POST("/products/webhooks", productHandler.Webhook)
	api.POST("/products/uploads", productHandler.Upload)
	api.GET("/products/uploads/:jobId", productHandler.UploadStatus)

	return engine
}
