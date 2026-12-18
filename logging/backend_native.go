//go:build !js || !wasm

package logging

import (
	"context"
	"encoding/json"
	"fmt"
)

// writeStructuredContext writes one JSON-encoded structured log record to active sinks or stdout.
func writeStructuredContext(parseLogContext context.Context, parseLogLevel, parseLogScope, parseLogMessage string, parseLogFields map[string]any) {
	if emitToActiveSink(parseLogContext, parseLogLevel, parseLogScope, parseLogMessage, parseLogFields) {
		return
	}
	parseRecord := buildLogRecord(parseLogContext, parseLogLevel, parseLogScope, parseLogMessage, parseLogFields)
	emitDefaultStructuredRecord(parseRecord, parseLogLevel, parseLogMessage)
}

func emitDefaultStructuredRecord(record map[string]any, logLevel, logMessage string) {
	_ = logLevel
	_ = logMessage
	encodedRecord, err := json.Marshal(record)
	if err != nil {
		fmt.Printf("{\"level\":\"error\",\"message\":\"logging marshal failed\",\"error\":%q}\n", err.Error())
		return
	}
	fmt.Println(string(encodedRecord))
}
