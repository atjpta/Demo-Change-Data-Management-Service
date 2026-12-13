package main

import (
	"fmt"
	"os"
)

func main() {
	if len(os.Args) < 2 {
		printUsageAndExit()
	}
	arguments := os.Args[2:]
	switch os.Args[1] {
	case "webhook":
		runWebhookSimulator(arguments)
	case "upload":
		runUploadSimulator(arguments)
	case "vietful":
		runVietfulMockServer(arguments)
	default:
		printUsageAndExit()
	}
}

func printUsageAndExit() {
	fmt.Fprintln(os.Stderr, `usage: go run ./cmd/simulator <command> [flags]

commands:
  webhook   send webhook events to CDMS
  upload    generate an Excel file and upload it to CDMS
  vietful   run a mock Vietful API for the CDMS scheduled fetch job

flags: go run ./cmd/simulator <command> -h`)
	os.Exit(2)
}

func exitWithError(err error) {
	fmt.Fprintln(os.Stderr, "error:", err)
	os.Exit(1)
}
