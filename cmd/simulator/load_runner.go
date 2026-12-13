package main

import (
	"fmt"
	"net/http"
	"slices"
	"sync"
	"time"
)

type requestResult struct {
	statusCode int
	duration   time.Duration
	err        error
}

func newHTTPClient(concurrency int) *http.Client {
	return &http.Client{
		Timeout:   60 * time.Second,
		Transport: &http.Transport{MaxIdleConnsPerHost: concurrency},
	}
}

func runConcurrently(requestCount, concurrency int, sendRequest func(index int) requestResult) ([]requestResult, time.Duration) {
	results := make([]requestResult, requestCount)
	indexQueue := make(chan int)
	var waitGroup sync.WaitGroup
	startedAt := time.Now()
	for range concurrency {
		waitGroup.Go(func() {
			for index := range indexQueue {
				results[index] = sendRequest(index)
			}
		})
	}
	for index := range requestCount {
		indexQueue <- index
	}
	close(indexQueue)
	waitGroup.Wait()
	return results, time.Since(startedAt)
}

func printReport(name string, results []requestResult, elapsed time.Duration) {
	countByStatus := map[int]int{}
	var sampleErrors []error
	durations := make([]time.Duration, 0, len(results))
	for _, result := range results {
		countByStatus[result.statusCode]++
		if result.err != nil && len(sampleErrors) < 3 {
			sampleErrors = append(sampleErrors, result.err)
		}
		durations = append(durations, result.duration)
	}
	slices.Sort(durations)
	percentile := func(ratio float64) time.Duration {
		if len(durations) == 0 {
			return 0
		}
		return durations[int(float64(len(durations)-1)*ratio)].Round(time.Millisecond)
	}

	fmt.Printf("\n=== %s: %d requests in %s (%.0f req/s)\n",
		name, len(results), elapsed.Round(time.Millisecond), float64(len(results))/elapsed.Seconds())
	statusCodes := make([]int, 0, len(countByStatus))
	for statusCode := range countByStatus {
		statusCodes = append(statusCodes, statusCode)
	}
	slices.Sort(statusCodes)
	for _, statusCode := range statusCodes {
		statusLabel := http.StatusText(statusCode)
		if statusCode == 0 {
			statusLabel = "connection error"
		}
		fmt.Printf("  %3d %-24s %d\n", statusCode, statusLabel, countByStatus[statusCode])
	}
	fmt.Printf("  latency p50=%s p95=%s p99=%s max=%s\n",
		percentile(0.50), percentile(0.95), percentile(0.99), percentile(1))
	for _, err := range sampleErrors {
		fmt.Println("  error:", err)
	}
}
