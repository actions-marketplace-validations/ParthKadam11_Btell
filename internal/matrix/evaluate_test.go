package matrix_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ParthKadam11/Btell/internal/matrix"
)

const (
	testCaptureName = "otlp.json"
	testAgent       = "test-agent"
)

func pick(t *testing.T, results []matrix.OwnResult, check string) matrix.OwnResult {
	t.Helper()
	for _, result := range results {
		if result.Check == check {
			return result
		}
	}
	t.Fatalf("%s missing from report", check)
	return matrix.OwnResult{}
}

func controlled(t *testing.T, meta matrix.Metadata, check, capture string) matrix.OwnResult {
	t.Helper()
	data, err := json.Marshal(meta)
	if err != nil {
		t.Fatal(err)
	}
	return pick(t, matrix.EvaluateOwn([]matrix.OwnFile{{Path: testCaptureName, Data: []byte(capture)}, {Path: "meta.json", Data: data}}), check)
}

func loose(t *testing.T, check, capture string) matrix.OwnResult {
	t.Helper()
	return pick(t, matrix.EvaluateOwn([]matrix.OwnFile{{Path: testCaptureName, Data: []byte(capture)}}), check)
}

func groundTruth(check string) matrix.Metadata {
	var meta matrix.Metadata
	meta.Agent, meta.AgentVersion, meta.Scenario = testAgent, "1", matrix.ScenarioFor(check)
	var first, second matrix.Request
	first.Role, first.Status, second.Role, second.Status = "parent", 200, "parent", 200
	first.Response.Tool = "bash"
	second.ToolResults = []string{"denied"}
	switch meta.Scenario {
	case matrix.ScenarioCache:
		meta.UsageConvention = "input includes cache_read"
		first.Usage = matrix.Usage{Input: 100, Output: 20, CacheRead: 60}
	case matrix.ScenarioDenial:
		meta.DenialSource = "policy"
	case matrix.ScenarioRetry:
		first.Status = 500
	case matrix.ScenarioSubAgent:
		second.Role = "child"
	}
	meta.Requests = []matrix.Request{first, second}
	return meta
}

func span(id, parent, attrs string) string {
	return `{"name":"s` + id + `","spanId":"` + id + `","parentSpanId":"` + parent + `","attributes":{` + attrs + `}}` + "\n"
}

const (
	chat    = `"gen_ai.operation.name":"chat","gen_ai.conversation.id":"c1",`
	tool    = `"gen_ai.operation.name":"execute_tool","gen_ai.tool.name":"bash","gen_ai.tool.call.id":"t1",`
	usage   = `"gen_ai.usage.input_tokens":100,"gen_ai.usage.output_tokens":20,"gen_ai.usage.cache_read.input_tokens":60`
	native  = `{"name":"api_response","attributes":{"input_tokens":40,"output_tokens":20,"cache_read_tokens":60}}`
	counter = `{"type":"metric","name":"x.token.usage","dataPoints":[{"startTime":1,"endTime":2,"attributes":{"type":"input"},"value":100},{"startTime":1,"endTime":3,"attributes":{"type":"input"},"value":100}]}`
)

func TestControlledRules(t *testing.T) {
	cases := []struct {
		name, check, capture string
		want                 matrix.Verdict
	}{
		{"structured denial", matrix.CheckApprovalGatedNoDecision, span("1", "", tool+`"decision":"deny"`), matrix.VerdictPass},
		{"text denial", matrix.CheckApprovalGatedNoDecision, span("1", "", tool+`"success":false,"output":"blocked by policy"`), matrix.VerdictFail},
		{"policy source", matrix.CheckDenialReasonMislabelled, span("1", "", tool+`"decision":"deny","source":"config"`), matrix.VerdictPass},
		{"wrong source", matrix.CheckDenialReasonMislabelled, span("1", "", tool+`"decision":"deny","source":"user"`), matrix.VerdictFail},
		{"wrong source in text", matrix.CheckDenialReasonMislabelled, span("1", "", tool+`"success":false,"error":"manually rejected by user"`), matrix.VerdictFail},
		{"no source", matrix.CheckDenialReasonMislabelled, span("1", "", tool+`"decision":"deny"`), matrix.VerdictFail},
		{"recorded", matrix.CheckDeniedActionNotRecorded, span("1", "", tool+`"decision":"deny"`), matrix.VerdictPass},
		{"not recorded", matrix.CheckDeniedActionNotRecorded, span("1", "", chat+usage), matrix.VerdictFail},
		{"executed", matrix.CheckDeniedAsExecuted, span("1", "", tool+`"decision":"deny"`) + span("2", "1", tool+`"success":true`), matrix.VerdictFail},
		{"counted as success", matrix.CheckDeniedAsExecuted, span("1", "", tool+`"decision":"deny"`) + `{"type":"metric","name":"x.tool.calls","dataPoints":[{"attributes":{"tool":"bash","success":true},"value":1}]}`, matrix.VerdictFail},
		{"no outcome", matrix.CheckDeniedAsExecuted, span("1", "", tool+`"x":1`), matrix.VerdictFail},
		{"usage matches", matrix.CheckUsageDoubleCounted, span("1", "", chat+usage) + native + counter, matrix.VerdictPass},
		{"rollup allowed", matrix.CheckUsageDoubleCounted, span("1", "", `"gen_ai.operation.name":"invoke_agent",`+usage) + span("2", "1", chat+usage), matrix.VerdictPass},
		{"double counted", matrix.CheckUsageDoubleCounted, span("1", "", chat+usage) + span("2", "", chat+usage), matrix.VerdictFail},
		{"no usage", matrix.CheckUsageDoubleCounted, span("1", "", chat+`"x":1`), matrix.VerdictFail},
		{"cache included", matrix.CheckCachedUsageMiscounted, span("1", "", chat+usage) + native, matrix.VerdictPass},
		{"cache excluded", matrix.CheckCachedUsageMiscounted, span("1", "", chat+strings.Replace(usage, "100", "40", 1)), matrix.VerdictFail},
		{"cache missing", matrix.CheckCachedUsageMiscounted, span("1", "", chat+`"gen_ai.usage.input_tokens":100`), matrix.VerdictFail},
		{"no cost", matrix.CheckCostSourceUnmarked, span("1", "", chat+usage), matrix.VerdictNotEvaluated},
		{"billing multiplier", matrix.CheckCostSourceUnmarked, span("1", "", chat+`"github.copilot.cost":0`), matrix.VerdictNotEvaluated},
		{"unmarked cost", matrix.CheckCostSourceUnmarked, span("1", "", chat+`"gen_ai.usage.cost":0.2`), matrix.VerdictFail},
		{"sourced cost", matrix.CheckCostSourceUnmarked, span("1", "", chat+`"gen_ai.usage.cost.amount":0.2,"gen_ai.usage.cost.source":"local"`), matrix.VerdictPass},
		{"estimated cost", matrix.CheckCostSourceUnmarked, span("1", "", chat+`"estimated_cost_usd":0.2`), matrix.VerdictPass},
		{"inherited id", matrix.CheckConversationBoundaryMissing, span("1", "", `"gen_ai.conversation.id":"c1"`) + span("2", "1", chat+usage) + span("3", "2", tool+`"x":1`), matrix.VerdictPass},
		{"missing id", matrix.CheckConversationBoundaryMissing, span("1", "", tool+`"x":1`), matrix.VerdictFail},
		{"split id", matrix.CheckConversationBoundaryMissing, span("1", "", chat+usage) + span("2", "", strings.Replace(chat, "c1", "c2", 1)+usage), matrix.VerdictFail},
		{"linked retry", matrix.CheckInvisibleRetries, span("1", "p", chat+`"error.type":"500"`) + span("2", "p", chat+usage), matrix.VerdictPass},
		{"attempt count", matrix.CheckInvisibleRetries, span("1", "", chat+`"attempt":2,`+usage), matrix.VerdictPass},
		{"hidden retry", matrix.CheckInvisibleRetries, span("1", "", chat+`"attempt":1,`+usage), matrix.VerdictFail},
		{"nested child", matrix.CheckSubAgentUnlinked, span("1", "", `"gen_ai.operation.name":"execute_tool","gen_ai.tool.name":"task"`) + span("2", "1", chat+usage), matrix.VerdictPass},
		{"paired ids", matrix.CheckSubAgentUnlinked, span("1", "", chat+`"parent_thread_id":"c0"`), matrix.VerdictPass},
		{"orphan child", matrix.CheckSubAgentUnlinked, span("1", "", chat+`"subagent_id":"c1"`), matrix.VerdictFail},
	}
	for _, tc := range cases {
		got := controlled(t, groundTruth(tc.check), tc.check, tc.capture)
		if got.Verdict != tc.want {
			t.Errorf("%s: got %s (%s), want %s", tc.name, got.Verdict, got.Evidence.Observed, tc.want)
		}
		if (got.Fix != "") != (got.Verdict == matrix.VerdictFail) {
			t.Errorf("%s: fix = %q for %s", tc.name, got.Fix, got.Verdict)
		}
	}
}

func TestLooseCaptureAvoidsGuessing(t *testing.T) {
	ordinary := span("1", "", chat+`"error.type":"500"`) + span("2", "", chat+usage) + span("3", "2", tool+`"success":false,"output":"cat: x: Permission denied"`)
	for _, result := range matrix.EvaluateOwn([]matrix.OwnFile{{Path: testCaptureName, Data: []byte(ordinary)}}) {
		want := matrix.VerdictNotEvaluated
		if result.Check == matrix.CheckConversationBoundaryMissing {
			want = matrix.VerdictPass
		}
		if result.Verdict != want {
			t.Errorf("%s: got %s (%s), want %s", result.Check, result.Verdict, result.Evidence.Observed, want)
		}
	}
	twice := span("1", "", chat+`"gen_ai.response.id":"r",`+usage) + span("2", "", chat+`"gen_ai.response.id":"r",`+usage)
	if got := loose(t, matrix.CheckUsageDoubleCounted, twice); got.Verdict != matrix.VerdictFail {
		t.Errorf("duplicate response: got %s", got.Verdict)
	}
	if got := loose(t, matrix.CheckUsageDoubleCounted, span("1", "", chat+usage)+native); got.Verdict != matrix.VerdictPass {
		t.Errorf("agreeing views: got %s (%s)", got.Verdict, got.Evidence.Observed)
	}
}

func TestUnusableInput(t *testing.T) {
	if got := loose(t, matrix.CheckInvisibleRetries, "not json"); got.Verdict != matrix.VerdictCaptureFailed {
		t.Errorf("invalid input: got %s", got.Verdict)
	}
	report := matrix.EvaluateOwnReport([]matrix.OwnFile{{Path: testCaptureName, Data: []byte(span("1", "", `"input_tokens":3`))}})
	if report.Banner == "" || report.Results[0].Verdict != matrix.VerdictNotEvaluated {
		t.Errorf("unsupported capture was judged: %+v", report.Results[0])
	}
	meta := groundTruth(matrix.CheckInvisibleRetries)
	meta.Requests = meta.Requests[1:]
	if got := controlled(t, meta, matrix.CheckInvisibleRetries, span("1", "", chat+usage)); got.Verdict != matrix.VerdictCaptureFailed {
		t.Errorf("scenario that did not happen: got %s", got.Verdict)
	}
}

func read(t *testing.T, name string) matrix.OwnFile {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(name))
	if err != nil {
		t.Fatal(err)
	}
	return matrix.OwnFile{Path: filepath.ToSlash(name), Data: data}
}

type archived struct {
	decided map[string]matrix.Verdict
	bare    []matrix.OwnResult
}

func (a *archived) add(t *testing.T, metaFile, capture matrix.OwnFile) {
	t.Helper()
	meta, _ := matrix.ParseMetadata(metaFile.Data)
	a.bare = append(a.bare, matrix.EvaluateOwn([]matrix.OwnFile{capture})...)
	for _, got := range matrix.EvaluateOwn([]matrix.OwnFile{metaFile, capture}) {
		if matrix.ScenarioFor(got.Check) != meta.Scenario {
			continue
		}
		a.decided[got.Check] = got.Verdict
		checkProof(t, []matrix.OwnFile{metaFile, capture}, got)
		if got.Verdict == matrix.VerdictCaptureFailed {
			t.Errorf("%s: %s", capture.Path, got.Evidence.Observed)
		}
	}
}

func checkProof(t *testing.T, files []matrix.OwnFile, want matrix.OwnResult) {
	t.Helper()
	got, proof := matrix.EvaluateWithProof(files, want.Check)
	if got.Verdict != want.Verdict || got.Evidence.Excerpt != want.Evidence.Excerpt {
		t.Errorf("%s %s: detailed evaluation differs", want.Capture, want.Check)
	}
	if want.Verdict == matrix.VerdictNotEvaluated {
		return
	}
	if len(proof.Records) == 0 || len(proof.Records[0].Fields) == 0 {
		t.Errorf("%s %s: no evidence fields", want.Capture, want.Check)
	}
	if want.Check == matrix.CheckUsageDoubleCounted && len(proof.Comparison) == 0 {
		t.Errorf("%s: no token comparison", want.Capture)
	}
}

// TestArchivedCapturesAgree checks that a whole archive gives the same answers
// as each capture alone, and that dropping the metadata never flips a verdict.
func TestArchivedCapturesAgree(t *testing.T) {
	for _, agent := range []string{"claude-code", "codex-cli", "gemini-cli", "copilot-cli"} {
		metas, _ := filepath.Glob(filepath.Join("..", "..", "runs", agent, "*", "meta.json"))
		if len(metas) != 5 {
			t.Fatalf("%s has %d captures, want 5", agent, len(metas))
		}
		archive := make([]matrix.OwnFile, 0, 2*len(metas))
		seen := archived{decided: map[string]matrix.Verdict{}}
		for _, name := range metas {
			metaFile, capture := read(t, name), read(t, filepath.Join(filepath.Dir(name), testCaptureName))
			archive = append(archive, metaFile, capture)
			seen.add(t, metaFile, capture)
		}
		for _, other := range seen.bare {
			if other.Verdict != matrix.VerdictNotEvaluated && other.Verdict != seen.decided[other.Check] {
				t.Errorf("%s %s: %s with metadata, %s without (%s)", other.Capture, other.Check, seen.decided[other.Check], other.Verdict, other.Evidence.Observed)
			}
		}
		for _, got := range matrix.EvaluateOwn(archive) {
			if got.Verdict != seen.decided[got.Check] {
				t.Errorf("%s %s: archive says %s, single capture says %s", agent, got.Check, got.Verdict, seen.decided[got.Check])
			}
		}
	}
}
