package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"math/rand/v2"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xuri/excelize/v2"

	"backend/internal/factory"
)

func runUploadSimulator(arguments []string) {
	flagSet := flag.NewFlagSet("upload", flag.ExitOnError)
	baseURL := flagSet.String("url", "http://localhost:8080", "CDMS base URL")
	rowCount := flagSet.Int("rows", 1000, "number of product rows in the file")
	uploadCount := flagSet.Int("n", 1, "number of uploads")
	concurrency := flagSet.Int("c", 1, "number of concurrent uploads")
	invalidRatio := flagSet.Float64("invalid", 0.05, "ratio of invalid rows (0-1)")
	outputPath := flagSet.String("out", "", "save the Excel file to this path (default: temp file, deleted after the run)")
	flagSet.Parse(arguments)

	excelPath := *outputPath
	if excelPath == "" {
		tempFile, err := os.CreateTemp("", "cdms-sim-*.xlsx")
		if err != nil {
			exitWithError(err)
		}
		tempFile.Close()
		excelPath = tempFile.Name()
		defer os.Remove(excelPath)
	}

	startedAt := time.Now()
	if err := writeProductsExcel(excelPath, *rowCount, *invalidRatio); err != nil {
		exitWithError(err)
	}
	fileInfo, _ := os.Stat(excelPath)
	fmt.Printf("generated %s: %d rows, %d KB in %s\n",
		excelPath, *rowCount, fileInfo.Size()>>10, time.Since(startedAt).Round(time.Millisecond))

	requestBody, contentType, err := buildMultipartBody(excelPath)
	if err != nil {
		exitWithError(err)
	}

	endpoint := strings.TrimRight(*baseURL, "/") + "/api/v1/products/uploads"
	httpClient := newHTTPClient(*concurrency)
	fmt.Printf("uploading %d times to %s (concurrency %d)\n", *uploadCount, endpoint, *concurrency)

	results, elapsed := runConcurrently(*uploadCount, *concurrency, func(index int) requestResult {
		startedAt := time.Now()
		response, err := httpClient.Post(endpoint, contentType, bytes.NewReader(requestBody))
		if err != nil {
			return requestResult{err: err, duration: time.Since(startedAt)}
		}
		responseBody, _ := io.ReadAll(response.Body)
		response.Body.Close()
		fmt.Printf("  #%d %d %s\n", index, response.StatusCode, bytes.TrimSpace(responseBody))
		return requestResult{statusCode: response.StatusCode, duration: time.Since(startedAt)}
	})
	printReport("upload", results, elapsed)
	fmt.Println("per-file results: see the server log ([upload <jobId>] ...) or GET /api/v1/products/uploads/<jobId>")
}

func writeProductsExcel(excelPath string, rowCount int, invalidRatio float64) error {
	excelFile := excelize.NewFile()
	defer excelFile.Close()
	streamWriter, err := excelFile.NewStreamWriter("Sheet1")
	if err != nil {
		return err
	}

	header := []any{"productId", "sku", "partnerSKU", "productName", "description", "color", "size", "isActive"}
	if err := streamWriter.SetRow("A1", header); err != nil {
		return err
	}

	var previousProductID string
	for index := range rowCount {
		fakeProduct := factory.Product()
		row := []any{*fakeProduct.ProductID, fakeProduct.SKU, fakeProduct.PartnerSKU, fakeProduct.ProductName,
			fakeProduct.Description, fakeProduct.Color, fakeProduct.Size, rand.IntN(10) > 0}

		if rand.Float64() < invalidRatio {
			switch rand.IntN(4) {
			case 0:
				row[1] = ""
			case 1:
				row[3] = ""
			case 2:
				row[7] = "maybe"
			case 3:
				if previousProductID != "" {
					row[0] = previousProductID
				}
			}
		}
		previousProductID = fmt.Sprint(row[0])

		rowCell, _ := excelize.CoordinatesToCellName(1, index+2)
		if err := streamWriter.SetRow(rowCell, row); err != nil {
			return err
		}
	}
	if err := streamWriter.Flush(); err != nil {
		return err
	}
	return excelFile.SaveAs(excelPath)
}

func buildMultipartBody(excelPath string) ([]byte, string, error) {
	var buffer bytes.Buffer
	multipartWriter := multipart.NewWriter(&buffer)
	filePart, err := multipartWriter.CreateFormFile("file", filepath.Base(excelPath))
	if err != nil {
		return nil, "", err
	}
	excelFile, err := os.Open(excelPath)
	if err != nil {
		return nil, "", err
	}
	defer excelFile.Close()
	if _, err := io.Copy(filePart, excelFile); err != nil {
		return nil, "", err
	}
	if err := multipartWriter.Close(); err != nil {
		return nil, "", err
	}
	return buffer.Bytes(), multipartWriter.FormDataContentType(), nil
}
