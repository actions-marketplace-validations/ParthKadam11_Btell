//go:build js && wasm

// Command wasm exposes the same evaluator the CLI uses to the browser.
package main

import (
	"encoding/json"
	"syscall/js"

	"github.com/ParthKadam11/Btell/internal/matrix"
)

type input struct {
	Path string `json:"path"`
	Text string `json:"text"`
}

func evaluate(_ js.Value, args []js.Value) any {
	if len(args) != 1 {
		return ""
	}
	var inputs []input
	if json.Unmarshal([]byte(args[0].String()), &inputs) != nil {
		return ""
	}
	files := make([]matrix.OwnFile, 0, len(inputs))
	for _, item := range inputs {
		files = append(files, matrix.OwnFile{Path: item.Path, Data: []byte(item.Text)})
	}
	report, err := json.Marshal(matrix.EvaluateOwnReport(files))
	if err != nil {
		return ""
	}
	return string(report)
}

func main() {
	js.Global().Set("btellEvaluate", js.FuncOf(evaluate))
	select {}
}
