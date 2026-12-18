//go:build js && wasm

package logging

import (
	"context"
	"encoding/json"
	"fmt"
	"syscall/js"
)

// writeStructuredContext writes one structured log object to active sinks, the browser console, or fallback output.
func writeStructuredContext(parseLogContext context.Context, parseLogLevel, parseLogScope, parseLogMessage string, parseLogFields map[string]interface{}) {
	if emitToActiveSink(parseLogContext, parseLogLevel, parseLogScope, parseLogMessage, parseLogFields) {
		return
	}
	parseRecord := buildLogRecord(parseLogContext, parseLogLevel, parseLogScope, parseLogMessage, parseLogFields)
	emitDefaultStructuredRecord(parseRecord, parseLogLevel, parseLogMessage)
}

func emitDefaultStructuredRecord(record map[string]interface{}, logLevel, logMessage string) {
	console := js.Global().Get("console")
	if console.Truthy() {
		methodName := buildLogLevelDetails(logLevel).consoleMethod
		method := console.Get(methodName)
		if method.Type() != js.TypeFunction {
			method = console.Get("log")
		}
		if method.Type() == js.TypeFunction {
			// Lead with the message string: the structured record is a JS
			// object whose console preview shows only a few properties in
			// nondeterministic (Go map iteration) order, so without this the
			// message may be invisible in console text — unreadable in
			// devtools and unmatchable by browser-test log assertions.
			if logMessage != "" {
				method.Invoke(js.ValueOf(logMessage), js.ValueOf(record))
			} else {
				method.Invoke(js.ValueOf(record))
			}
			return
		}
	}

	encodedRecord, err := json.Marshal(record)
	if err != nil {
		fmt.Printf("{\"level\":\"error\",\"message\":\"logging marshal failed\",\"error\":%q}\n", err.Error())
		return
	}
	fmt.Println(string(encodedRecord))
}
