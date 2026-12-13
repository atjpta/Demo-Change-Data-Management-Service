package main

import (
	"cmp"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"math/rand/v2"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"backend/internal/factory"
)

func runVietfulMockServer(arguments []string) {
	flagSet := flag.NewFlagSet("vietful", flag.ExitOnError)
	listenAddress := flagSet.String("addr", ":9090", "listen address")
	initialProductCount := flagSet.Int("products", 200, "initial number of products")
	tickInterval := flagSet.Duration("tick", 15*time.Second, "interval between data changes")
	newPerTick := flagSet.Int("new", 5, "new products per tick")
	changedPerTick := flagSet.Int("change", 10, "changed products per tick")
	invalidRatio := flagSet.Float64("invalid", 0.03, "ratio of invalid products (0-1)")
	clientID := flagSet.String("client-id", "demo", "accepted client_id")
	clientSecret := flagSet.String("client-secret", "demo-secret", "accepted client_secret")
	tokenLifetime := flagSet.Duration("token-ttl", 5*time.Minute, "access token lifetime")
	evolveFor := flagSet.Duration("evolve-for", 0, "stop changing data after this duration (0 = never stop)")
	flagSet.Parse(arguments)

	mockServer := &vietfulMockServer{
		clientID: *clientID, clientSecret: *clientSecret, tokenLifetime: *tokenLifetime,
		invalidRatio: *invalidRatio, tokenExpiries: map[string]time.Time{},
	}
	mockServer.addProducts(*initialProductCount)
	go mockServer.simulateChanges(*tickInterval, *evolveFor, *newPerTick, *changedPerTick)

	serveMux := http.NewServeMux()
	serveMux.HandleFunc("POST /auth/realms/{realm}/protocol/openid-connect/token", mockServer.handleToken)
	serveMux.HandleFunc("GET /api/v1/Products", mockServer.handleListProducts)
	serveMux.HandleFunc("GET /debug/products", mockServer.handleDumpProducts)

	log.Printf("[vietful] listening on %s with %d products (+%d new, %d changed every %s)",
		*listenAddress, *initialProductCount, *newPerTick, *changedPerTick, *tickInterval)
	log.Printf("[vietful] client_id=%s client_secret=%s", *clientID, *clientSecret)
	if err := http.ListenAndServe(*listenAddress, serveMux); err != nil {
		log.Fatal(err)
	}
}

type mockProduct struct {
	ProductID   int       `json:"productId"`
	SKU         string    `json:"sku"`
	PartnerSKU  string    `json:"partnerSKU"`
	ProductName string    `json:"productName"`
	Description string    `json:"description"`
	Color       string    `json:"color"`
	Size        string    `json:"size"`
	IsActive    bool      `json:"isActive"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

type vietfulMockServer struct {
	clientID, clientSecret string
	tokenLifetime          time.Duration
	invalidRatio           float64

	mutex         sync.RWMutex
	products      []mockProduct
	lastProductID int
	tokenExpiries map[string]time.Time
}

func (mockServer *vietfulMockServer) addProducts(count int) {
	mockServer.mutex.Lock()
	defer mockServer.mutex.Unlock()
	now := time.Now().UTC().Truncate(time.Microsecond)
	for range count {
		mockServer.lastProductID++
		fakeProduct := factory.Product()
		product := mockProduct{
			ProductID: mockServer.lastProductID, SKU: fakeProduct.SKU, PartnerSKU: fakeProduct.PartnerSKU,
			ProductName: fakeProduct.ProductName, Description: fakeProduct.Description,
			Color: fakeProduct.Color, Size: fakeProduct.Size, IsActive: true,
			CreatedAt: now, UpdatedAt: now,
		}
		if rand.Float64() < mockServer.invalidRatio {
			product.SKU = ""
		}
		mockServer.products = append(mockServer.products, product)
	}
}

func (mockServer *vietfulMockServer) changeProducts(count int) {
	mockServer.mutex.Lock()
	defer mockServer.mutex.Unlock()
	now := time.Now().UTC().Truncate(time.Microsecond) // như API thật: không trả tới nano giây
	for changed := 0; changed < count && len(mockServer.products) > 0; changed++ {
		product := &mockServer.products[rand.IntN(len(mockServer.products))]
		fakeProduct := factory.Product()
		switch rand.IntN(4) {
		case 0:
			product.ProductName = fakeProduct.ProductName
		case 1:
			product.Color = fakeProduct.Color
		case 2:
			product.Size = fakeProduct.Size
		case 3:
			product.IsActive = !product.IsActive
		}
		product.UpdatedAt = now
	}
}

func (mockServer *vietfulMockServer) simulateChanges(tickInterval, evolveFor time.Duration, newPerTick, changedPerTick int) {
	startedAt := time.Now()
	for range time.Tick(tickInterval) {
		if evolveFor > 0 && time.Since(startedAt) > evolveFor {
			log.Printf("[vietful] stopped evolving after %s", evolveFor)
			return
		}
		mockServer.addProducts(newPerTick)
		mockServer.changeProducts(changedPerTick)
		mockServer.mutex.RLock()
		totalProducts := len(mockServer.products)
		mockServer.mutex.RUnlock()
		log.Printf("[vietful] tick: +%d new, %d changed, total %d", newPerTick, changedPerTick, totalProducts)
	}
}

func (mockServer *vietfulMockServer) handleToken(writer http.ResponseWriter, request *http.Request) {
	if err := request.ParseForm(); err != nil || request.PostForm.Get("grant_type") != "client_credentials" {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "unsupported_grant_type"})
		return
	}
	if request.PostForm.Get("client_id") != mockServer.clientID || request.PostForm.Get("client_secret") != mockServer.clientSecret {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"error": "invalid_client"})
		return
	}

	accessToken := uuid.NewString()
	mockServer.mutex.Lock()
	mockServer.tokenExpiries[accessToken] = time.Now().Add(mockServer.tokenLifetime)
	mockServer.mutex.Unlock()
	log.Printf("[vietful] issued token for realm %s", request.PathValue("realm"))

	writeJSON(writer, http.StatusOK, map[string]any{
		"access_token": accessToken,
		"expires_in":   int(mockServer.tokenLifetime.Seconds()),
		"token_type":   "bearer",
	})
}

func (mockServer *vietfulMockServer) handleListProducts(writer http.ResponseWriter, request *http.Request) {
	accessToken := strings.TrimPrefix(request.Header.Get("Authorization"), "Bearer ")
	mockServer.mutex.RLock()
	expiresAt, found := mockServer.tokenExpiries[accessToken]
	mockServer.mutex.RUnlock()
	if !found || time.Now().After(expiresAt) {
		writer.WriteHeader(http.StatusUnauthorized)
		return
	}

	pageIndex := queryIntOrDefault(request, "PageIndex", 0)
	pageSize := queryIntOrDefault(request, "PageSize", 10)
	if pageIndex < 0 || pageSize < 1 || pageSize > 1000 {
		writeJSON(writer, http.StatusBadRequest, map[string]string{"message": "invalid PageIndex/PageSize"})
		return
	}
	var updatedAfter time.Time
	if rawUpdatedAfter := request.URL.Query().Get("UpdatedAfter"); rawUpdatedAfter != "" {
		parsedTime, err := time.Parse(time.RFC3339Nano, rawUpdatedAfter)
		if err != nil {
			writeJSON(writer, http.StatusBadRequest, map[string]string{"message": "invalid UpdatedAfter (RFC3339)"})
			return
		}
		updatedAfter = parsedTime
	}
	afterProductID := queryIntOrDefault(request, "AfterProductId", 0)
	useCursor := afterProductID > 0

	mockServer.mutex.RLock()
	matchedProducts := make([]mockProduct, 0, len(mockServer.products))
	for _, product := range mockServer.products {
		afterCursor := product.UpdatedAt.After(updatedAfter) ||
			(useCursor && product.UpdatedAt.Equal(updatedAfter) && product.ProductID > afterProductID)
		if afterCursor {
			matchedProducts = append(matchedProducts, product)
		}
	}
	mockServer.mutex.RUnlock()

	slices.SortFunc(matchedProducts, func(left, right mockProduct) int {
		if byUpdatedAt := left.UpdatedAt.Compare(right.UpdatedAt); byUpdatedAt != 0 {
			return byUpdatedAt
		}
		return cmp.Compare(left.ProductID, right.ProductID)
	})
	if useCursor {
		pageIndex = 0
	}
	startIndex := min(pageIndex*pageSize, len(matchedProducts))
	endIndex := min(startIndex+pageSize, len(matchedProducts))

	writeJSON(writer, http.StatusOK, matchedProducts[startIndex:endIndex])
}

func (mockServer *vietfulMockServer) handleDumpProducts(writer http.ResponseWriter, request *http.Request) {
	mockServer.mutex.RLock()
	products := slices.Clone(mockServer.products)
	mockServer.mutex.RUnlock()
	writeJSON(writer, http.StatusOK, products)
}

func queryIntOrDefault(request *http.Request, key string, defaultValue int) int {
	value, err := strconv.Atoi(request.URL.Query().Get(key))
	if err != nil {
		return defaultValue
	}
	return value
}

func writeJSON(writer http.ResponseWriter, statusCode int, body any) {
	writer.Header().Set("Content-Type", "application/json")
	writer.WriteHeader(statusCode)
	if err := json.NewEncoder(writer).Encode(body); err != nil {
		fmt.Println("write response:", err)
	}
}
