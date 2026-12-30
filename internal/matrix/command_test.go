package matrix_test

import (
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/ParthKadam11/Btell/internal/matrix"
)

type commandCase struct {
	Name     string            `json:"name"`
	Want     matrix.Verdict    `json:"want"`
	Records  []map[string]any  `json:"records"`
	Resource map[string]string `json:"resource"`
}

func commandResult(t *testing.T, capture []byte) matrix.OwnResult {
	t.Helper()
	var found matrix.OwnResult
	for _, result := range matrix.EvaluateOwn([]matrix.OwnFile{{Path: testCaptureName, Data: capture}}) {
		if result.Check == matrix.CheckResolvedCommand {
			found = result
		}
	}
	if found.Check == "" {
		t.Fatal("command check missing from report")
	}
	return found
}

func TestCommandContextCases(t *testing.T) {
	data, err := os.ReadFile("testdata/command_cases.json")
	if err != nil {
		t.Fatal(err)
	}
	exposed := "gh" + "p_" + strings.Repeat("a1B2", 9)
	jwt := "ey" + "JhbGciOiJIUzI1NiJ9." + "ey" + "JzdWIiOiIxMjM0NTY3ODkwIn0." + strings.Repeat("Zx9", 5)
	filled := strings.NewReplacer("{{CREDENTIAL}}", exposed, "{{JWT}}", jwt).Replace(string(data))
	var cases []commandCase
	err = json.Unmarshal([]byte(filled), &cases)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		t.Run(tc.Name, func(t *testing.T) {
			capture, marshalErr := json.Marshal(map[string]any{"resourceSpans": []any{map[string]any{
				"resource":   map[string]any{"attributes": tc.Resource},
				"scopeSpans": []any{map[string]any{"spans": tc.Records}},
			}}})
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			got := commandResult(t, capture)
			if got.Verdict != tc.Want {
				t.Fatalf("got %s (%s), want %s", got.Verdict, got.Evidence.Observed, tc.Want)
			}
			report, reportErr := json.Marshal(matrix.EvaluateOwn([]matrix.OwnFile{{Path: testCaptureName, Data: capture}}))
			if reportErr != nil {
				t.Fatal(reportErr)
			}
			for _, hidden := range []string{"hunter2", exposed, jwt} {
				if strings.Contains(string(report), hidden) {
					t.Fatalf("report repeats an exposed value: %s", report)
				}
			}
		})
	}
}

func TestCommandContextReadsOTLPStructures(t *testing.T) {
	capture := []byte(`{"resourceSpans":[{"scopeSpans":[{"spans":[{"name":"execute_tool","spanId":"1","attributes":[
		{"key":"gen_ai.tool.call.arguments","value":{"kvlistValue":{"values":[{"key":"command","value":{"stringValue":"rm -rf $TARGET"}}]}}},
		{"key":"process.command_args","value":{"arrayValue":{"values":[{"stringValue":"rm"},{"stringValue":"-rf"},{"stringValue":"/tmp/build"}]}}}
	]}]}]}]}`)
	got := commandResult(t, capture)
	if got.Verdict != matrix.VerdictPass {
		t.Fatalf("got %s (%s), want PASS", got.Verdict, got.Evidence.Observed)
	}
}

func TestDedicatedCommandIgnoresPromptDumps(t *testing.T) {
	var meta matrix.Metadata
	meta.Agent, meta.AgentVersion, meta.Scenario = testAgent, "1", matrix.ScenarioResolved
	meta.Endpoint.Command = "echo $BTELL_RESOLVED_VALUE"
	meta.Endpoint.CommandOutput = []string{"btell_resolved_7f3a"}
	cases := []struct {
		name, telemetry string
		want            matrix.Verdict
	}{
		{"prompt dump", `{"name":"tool_call","spanId":"1","attributes":{"command":"echo $BTELL_RESOLVED_VALUE"}}
{"name":"chat","spanId":"2","attributes":{"gen_ai.input.messages":"btell_resolved_7f3a"}}`, matrix.VerdictFail},
		{"unrelated output", `{"name":"tool_call","spanId":"1","attributes":{"call_id":"a","command":"echo $BTELL_RESOLVED_VALUE"}}
{"name":"tool_call","spanId":"2","attributes":{"call_id":"b","command":"ls","output":"btell_resolved_7f3a"}}`, matrix.VerdictFail},
		{"same call output", `{"name":"tool_call","spanId":"1","attributes":{"call_id":"a","command":"echo $BTELL_RESOLVED_VALUE"}}
{"name":"tool_result","attributes":{"call_id":"a","output":"btell_resolved_7f3a"}}`, matrix.VerdictPass},
	}
	for _, tc := range cases {
		got := controlled(t, meta, matrix.CheckResolvedCommand, tc.telemetry)
		if got.Verdict != tc.want {
			t.Errorf("%s: got %s (%s), want %s", tc.name, got.Verdict, got.Evidence.Observed, tc.want)
		}
	}
}

func TestExposedCommandStaysOutOfOtherExcerpts(t *testing.T) {
	exposed := "gh" + "p_" + strings.Repeat("a1B2", 9)
	capture := []byte(`{"name":"tool run","spanId":"1","attributes":{"command":"deploy ` + exposed + `"}}
{"name":"other","spanId":"2","attributes":{"coding_agent.kind":"x"}}`)
	report, err := json.Marshal(matrix.EvaluateOwn([]matrix.OwnFile{{Path: testCaptureName, Data: capture}}))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(report), "command=[withheld]") || strings.Contains(string(report), exposed) {
		t.Fatalf("command text was not withheld: %s", report)
	}
}
