package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/google/uuid"

	"backend/internal/factory"
)

func runWebhookSimulator(arguments []string) {
	flagSet := flag.NewFlagSet("webhook", flag.ExitOnError)
	baseURL := flagSet.String("url", "http://localhost:8080", "CDMS base URL")
	eventCount := flagSet.Int("n", 100, "number of events")
	concurrency := flagSet.Int("c", 10, "number of concurrent requests")
	invalidRatio := flagSet.Float64("invalid", 0.1, "ratio of invalid events (0-1)")
	verbose := flagSet.Bool("v", false, "print the response of each failed event")
	flagSet.Parse(arguments)

	endpoint := strings.TrimRight(*baseURL, "/") + "/api/v1/products/webhooks"
	requestBodies := make([][]byte, *eventCount)
	for index := range requestBodies {
		requestBodies[index], _ = json.Marshal(buildWebhookEvent(rand.Float64() < *invalidRatio))
	}

	httpClient := newHTTPClient(*concurrency)
	fmt.Printf("sending %d webhook events to %s (concurrency %d, ~%.0f%% invalid)\n",
		*eventCount, endpoint, *concurrency, *invalidRatio*100)

	results, elapsed := runConcurrently(*eventCount, *concurrency, func(index int) requestResult {
		startedAt := time.Now()
		response, err := httpClient.Post(endpoint, "application/json", bytes.NewReader(requestBodies[index]))
		if err != nil {
			return requestResult{err: err, duration: time.Since(startedAt)}
		}
		responseBody, _ := io.ReadAll(response.Body)
		response.Body.Close()
		if *verbose && response.StatusCode >= 400 {
			fmt.Printf("  #%d %d %s\n", index, response.StatusCode, responseBody)
		}
		return requestResult{statusCode: response.StatusCode, duration: time.Since(startedAt)}
	})
	printReport("webhook", results, elapsed)
}

func buildWebhookEvent(invalid bool) map[string]any {
	fakeProduct := factory.Product()

	var productID any = *fakeProduct.ProductID
	if rand.IntN(5) == 0 {
		productID = rand.IntN(1_000_000) + 1
	}
	data := map[string]any{
		"productId":   productID,
		"sku":         fakeProduct.SKU,
		"partnerSKU":  fakeProduct.PartnerSKU,
		"productName": fakeProduct.ProductName,
		"description": fakeProduct.Description,
		"color":       fakeProduct.Color,
		"size":        fakeProduct.Size,
		"isActive":    rand.IntN(10) > 0,
	}
	event := map[string]any{
		"eventId":    uuid.NewString(),
		"event":      []string{"product.created", "product.updated"}[rand.IntN(2)],
		"occurredAt": time.Now().UTC(),
		"data":       data,
	}

	if invalid {
		switch rand.IntN(6) {
		case 0:
			delete(data, "sku")
		case 1:
			delete(data, "productId")
		case 2:
			event["event"] = "product.deleted"
		case 3:
			event["occurredAt"] = time.Now().Add(time.Hour)
		case 4:
			data["productName"] = strings.Repeat("x", 600)
		case 5:
			delete(data, "isActive")
		}
	}
	return event
}
