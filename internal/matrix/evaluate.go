package matrix

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"
)

const (
	httpSuccess      = 200
	httpClientError  = 400
	roleParent       = "parent"
	roleChild        = "child"
	usageConvention  = "input includes cache_read"
	metadataFile     = "meta.json"
	excerptAttrLimit = 3
	excerptMaxLength = 72
	nameMaxLength    = 120
)

// Evidence is the concrete record that decided one check.
type Evidence struct {
	SpanID            string   `json:"span_id,omitempty"`
	SpanName          string   `json:"span_name,omitempty"`
	RecordKind        string   `json:"record_kind,omitempty"`
	MissingAttributes []string `json:"missing_attributes,omitempty"`
	Expected          string   `json:"expected"`
	Observed          string   `json:"observed"`
	Excerpt           string   `json:"excerpt,omitempty"`
	Note              string   `json:"note,omitempty"`
}

// OwnFile is one capture or companion file.
type OwnFile struct {
	Path string
	Data []byte
}

// OwnResult is one check run against a capture.
type OwnResult struct {
	Check    string   `json:"check"`
	Verdict  Verdict  `json:"verdict"`
	Evidence Evidence `json:"evidence"`
	Fix      string   `json:"fix,omitempty"`
	Capture  string   `json:"capture,omitempty"`
}

// OwnReport is one evaluation of a set of files.
type OwnReport struct {
	ChecksVersion   string      `json:"checks_version"`
	Detected        []string    `json:"detected"`
	Banner          string      `json:"banner,omitempty"`
	Inventory       Inventory   `json:"inventory"`
	NeededScenarios []string    `json:"needed_scenarios,omitempty"`
	Results         []OwnResult `json:"results"`
}

// FieldHit is one attribute found in a capture and the records that carry it.
type FieldHit struct {
	Name    string `json:"name"`
	Records int    `json:"records"`
}

// Inventory lists the telemetry fields a capture contains.
type Inventory struct {
	Records          int        `json:"records"`
	OperationRecords int        `json:"operation_records"`
	Found            []FieldHit `json:"found"`
	Missing          []string   `json:"missing"`
}

// Usage is the token usage one model response reported. Input includes CacheRead.
type Usage struct {
	Input     int64 `json:"input"`
	Output    int64 `json:"output"`
	CacheRead int64 `json:"cache_read"`
}

// Request is one model request seen by the local stub model.
type Request struct {
	Role     string `json:"role"`
	Status   int    `json:"status"`
	Usage    Usage  `json:"usage"`
	Response struct {
		Tool string `json:"tool"`
	} `json:"response"`
	ToolResults []string `json:"tool_results"`
}

// Metadata is the independent record of what the stub model and endpoint observed.
type Metadata struct {
	Agent           string    `json:"agent"`
	AgentVersion    string    `json:"agent_version"`
	Scenario        string    `json:"scenario"`
	ExitCode        int       `json:"exit_code"`
	TimedOut        bool      `json:"timed_out"`
	Requests        []Request `json:"requests"`
	UsageConvention string    `json:"usage_convention"`
	DenialSource    string    `json:"denial_source"`
	Endpoint        struct {
		Command       string   `json:"command"`
		CommandOutput []string `json:"command_output"`
	} `json:"endpoint"`
}

// ParseMetadata reads the meta.json written beside a controlled capture.
func ParseMetadata(data []byte) (Metadata, bool) {
	var meta Metadata
	if json.Unmarshal(decodeText(data), &meta) != nil {
		return meta, false
	}
	known := slices.ContainsFunc(catalog, func(spec checkSpec) bool { return spec.scenario == meta.Scenario })
	return meta, known && meta.Agent != ""
}

func (meta *Metadata) total() Usage {
	var total Usage
	for _, request := range meta.Requests {
		if request.Status == httpSuccess {
			total.Input += request.Usage.Input
			total.Output += request.Usage.Output
			total.CacheRead += request.Usage.CacheRead
		}
	}
	return total
}

func (meta *Metadata) tool() string {
	for _, request := range meta.Requests {
		if request.Role == roleParent && request.Response.Tool != "" {
			return request.Response.Tool
		}
	}
	return ""
}

// problem explains why the stub's record does not show that the scenario happened.
func (meta *Metadata) problem() string {
	if meta.TimedOut || meta.ExitCode != 0 {
		return "the agent run failed or timed out"
	}
	switch meta.Scenario {
	case ScenarioCache:
		total := meta.total()
		if meta.UsageConvention != usageConvention || total.CacheRead <= 0 || total.Input < total.CacheRead {
			return "the stub model did not report cached token usage in the expected form"
		}
	case ScenarioDenial:
		answered := slices.ContainsFunc(meta.Requests, func(r Request) bool { return len(r.ToolResults) > 0 })
		if meta.tool() == "" || !answered || meta.DenialSource == "" {
			return "the stub model did not observe a denied tool call"
		}
		if len(meta.Endpoint.CommandOutput) > 0 {
			return "the command that should have been denied ran"
		}
	case ScenarioRetry:
		failed := false
		for _, request := range meta.Requests {
			if request.Role != roleParent {
				continue
			}
			if request.Status >= httpClientError {
				failed = true
			} else if failed && request.Status == httpSuccess {
				return ""
			}
		}
		return "the stub model did not observe a failed request followed by a successful retry"
	case ScenarioSubAgent:
		if !slices.ContainsFunc(meta.Requests, func(r Request) bool { return r.Role == roleChild && r.Status == httpSuccess }) {
			return "the stub model did not observe a sub-agent request"
		}
	case ScenarioResolved:
		if !strings.Contains(meta.Endpoint.Command, resolvedVariable) || !slices.Contains(meta.Endpoint.CommandOutput, resolvedValue) {
			return "the endpoint did not observe the command running"
		}
	}
	return ""
}

type outcome struct {
	verdict  Verdict
	observed string
	note     string
	fix      string
	record   *evidenceRecord
	keys     []string
	missing  []string
	focus    string
	more     []shown
	compare  []Comparison
}

func pass(record *evidenceRecord, observed string, keys ...string) outcome {
	return outcome{verdict: VerdictPass, observed: observed, record: record, keys: keys}
}

func fail(record *evidenceRecord, observed string, keys ...string) outcome {
	return outcome{verdict: VerdictFail, observed: observed, record: record, keys: keys}
}

func skip(observed string) outcome {
	return outcome{verdict: VerdictNotEvaluated, observed: observed}
}

func (o outcome) lacks(attribute string) outcome {
	o.missing = []string{attribute}
	return o
}

func (o outcome) withNote(note string) outcome {
	o.note = note
	return o
}

type capture struct {
	path    string
	records []evidenceRecord
	spans   map[string]*evidenceRecord
	meta    *Metadata
}

func newCapture(name string, records []evidenceRecord, meta *Metadata) *capture {
	withholdExposed(records)
	c := &capture{path: name, records: records, spans: map[string]*evidenceRecord{}, meta: meta}
	for i := range records {
		if records[i].Kind == kindSpan && records[i].SpanID != "" {
			c.spans[records[i].SpanID] = &records[i]
		}
	}
	return c
}

func (c *capture) controlled() bool { return c.meta != nil }

// ancestors lists the spans above a record, nearest first. A log starts at the span it belongs to.
func (c *capture) ancestors(record *evidenceRecord) []*evidenceRecord {
	var queue []string
	seen := map[string]bool{}
	if record.Kind == kindSpan {
		seen[record.SpanID] = true
		queue = append([]string{record.ParentID}, record.Links...)
	} else {
		queue = []string{record.SpanID}
	}
	var found []*evidenceRecord
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		parent := c.spans[id]
		if id == "" || seen[id] || parent == nil {
			continue
		}
		seen[id] = true
		found = append(found, parent)
		queue = append(append(queue, parent.ParentID), parent.Links...)
	}
	return found
}

func (c *capture) each(visit func(*evidenceRecord)) {
	for i := range c.records {
		if c.records[i].Kind != kindMetric {
			visit(&c.records[i])
		}
	}
}

func (c *capture) run(spec checkSpec) OwnResult { return result(spec, c.decide(spec), c.path) }

func (c *capture) judge(spec checkSpec) (OwnResult, *Proof) {
	o := c.decide(spec)
	return result(spec, o, c.path), proofOf(o)
}

func (c *capture) decide(spec checkSpec) outcome {
	if len(c.records) == 0 {
		return outcome{verdict: VerdictCaptureFailed, observed: "the capture contains no telemetry records"}
	}
	if c.meta != nil {
		if problem := c.meta.problem(); problem != "" {
			return outcome{verdict: VerdictCaptureFailed, observed: problem}
		}
	}
	return spec.evaluate(c)
}

func result(spec checkSpec, o outcome, name string) OwnResult {
	evidence := Evidence{Expected: spec.expected, Observed: o.observed, Note: o.note, MissingAttributes: o.missing}
	if o.record != nil {
		evidence.SpanID = o.record.SpanID
		evidence.SpanName = safeName(o.record.Name)
		evidence.RecordKind = o.record.Kind
		evidence.Excerpt = excerptOf(*o.record, o.keys, o.focus)
	}
	out := OwnResult{Check: spec.id, Verdict: o.verdict, Evidence: evidence, Capture: name}
	if o.verdict == VerdictFail {
		out.Fix = spec.fix
		if o.fix != "" {
			out.Fix = o.fix
		}
	}
	return out
}

var excerptKeys = []string{
	"decision", "source", "success", "error.type", attrErrorKind, "gen_ai.tool.name", "tool_name", "function_name",
	"gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "input_tokens", "input_token_count",
	"gen_ai.conversation.id", "conversation.id", "session.id",
	"full_command", "command", "arguments", "function_args", "gen_ai.tool.call.arguments",
}

func excerptOf(record evidenceRecord, keys []string, phrase string) string {
	name := safeName(record.Name)
	if len(keys) == 0 {
		keys = excerptKeys
	}
	var parts []string
	for _, key := range keys {
		value := fieldOf(&record, key)
		if value == "" || len(parts) == excerptAttrLimit {
			continue
		}
		parts = append(parts, key+"="+focus(safeExcerptValue(record, key, value), phrase))
	}
	if record.Kind == kindMetric && record.Metric.Known {
		parts = append(parts, fmt.Sprintf("value=%g", record.Metric.Value))
	}
	if len(parts) == 0 {
		return name
	}
	return name + " {" + strings.Join(parts, ", ") + "}"
}

func clip(value string, limit int) string {
	value = strings.Join(strings.Fields(value), " ")
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit-3]) + "..."
}

func shortAttr(value string) string { return clip(value, excerptMaxLength) }

// label is a record name safe to quote inside a sentence.
func label(record *evidenceRecord) string { return record.Kind + " " + safeName(record.Name) }

// EvaluateOwn runs every check against a set of files.
func EvaluateOwn(files []OwnFile) []OwnResult { return EvaluateOwnReport(files).Results }

// EvaluateOwnReport runs every check. A capture stored beside a meta.json from
// scripts/capture.py is judged against what the stub model observed; any other
// capture is judged only on what its own records show.
func EvaluateOwnReport(files []OwnFile) OwnReport {
	controlled, loose, loosePath := groupFiles(files)
	var all []evidenceRecord
	for _, c := range controlled {
		all = append(all, c.records...)
	}
	all = append(all, loose...)
	report := OwnReport{ChecksVersion: ChecksVersion, Detected: detect(all), Inventory: inventory(all)}
	plain := newCapture(loosePath, loose, nil)
	if len(controlled) == 0 && len(loose) > 0 && len(report.Detected) == 0 {
		report.Banner = "No gen_ai, coding_agent, or supported vendor attributes were found, so no check was run."
		for _, spec := range catalog {
			report.Results = append(report.Results, result(spec, skip("the capture uses no supported telemetry convention"), loosePath))
		}
		return report
	}
	for _, spec := range catalog {
		chosen := choose(spec, controlled, plain)
		report.Results = append(report.Results, chosen)
		need := spec.needs
		if strings.Contains(chosen.Evidence.Observed, "controlled capture") {
			need = "needs a scripted " + spec.scenario + " capture with its meta.json"
		}
		if chosen.Verdict == VerdictNotEvaluated && need != "" && !slices.Contains(report.NeededScenarios, need) {
			report.NeededScenarios = append(report.NeededScenarios, need)
		}
	}
	return report
}

func rank(verdict Verdict) int {
	return slices.Index([]Verdict{VerdictNotEvaluated, VerdictPass, VerdictCaptureFailed, VerdictFail}, verdict)
}

func choose(spec checkSpec, controlled []*capture, plain *capture) OwnResult {
	var best OwnResult
	for _, c := range controlled {
		if c.meta.Scenario != spec.scenario {
			continue
		}
		got := c.run(spec)
		if best.Check == "" || rank(got.Verdict) > rank(best.Verdict) {
			best = got
		}
	}
	if best.Check != "" {
		return best
	}
	if len(plain.records) > 0 || len(controlled) == 0 {
		return plain.run(spec)
	}
	return result(spec, skip("this set of files has no "+spec.scenario+" capture"), "")
}

func groupFiles(files []OwnFile) ([]*capture, []evidenceRecord, string) {
	sorted := make([]OwnFile, 0, len(files))
	for _, file := range files {
		sorted = append(sorted, OwnFile{Path: path.Clean(strings.ReplaceAll(file.Path, "\\", "/")), Data: file.Data})
	}
	slices.SortStableFunc(sorted, func(a, b OwnFile) int { return strings.Compare(a.Path, b.Path) })
	metas := map[string]*Metadata{}
	for _, file := range sorted {
		if path.Base(file.Path) == metadataFile {
			if meta, ok := ParseMetadata(file.Data); ok {
				metas[path.Dir(file.Path)] = &meta
			}
		}
	}
	grouped := map[string][]evidenceRecord{}
	names := map[string]string{}
	var dirs []string
	var loose []evidenceRecord
	loosePath := ""
	for _, file := range sorted {
		dir := path.Dir(file.Path)
		if metas[dir] != nil && path.Base(file.Path) == metadataFile {
			continue
		}
		records, err := parseEvidence(file.Data)
		if metas[dir] != nil {
			if names[dir] == "" {
				names[dir] = file.Path
				dirs = append(dirs, dir)
			}
			if err == nil {
				grouped[dir] = append(grouped[dir], records...)
			}
			continue
		}
		if loosePath == "" || (len(loose) == 0 && len(records) > 0) {
			loosePath = file.Path
		}
		if err == nil {
			loose = append(loose, records...)
		}
	}
	controlled := make([]*capture, 0, len(dirs))
	for _, dir := range dirs {
		controlled = append(controlled, newCapture(names[dir], grouped[dir], metas[dir]))
	}
	return controlled, loose, loosePath
}

var conventions = []string{"gen_ai", "coding_agent", "claude_code", "codex", "gemini_cli", "github.copilot"}

func detect(records []evidenceRecord) []string {
	found := map[string]bool{}
	mark := func(name string) {
		for _, convention := range conventions {
			if !found[convention] && strings.HasPrefix(name, convention+".") {
				found[convention] = true
			}
		}
	}
	for _, record := range records {
		mark(record.Name)
		mark(record.Attrs["event.name"])
		for key := range record.Attrs {
			mark(key)
		}
		switch record.Attrs["service.name"] {
		case "claude-code":
			found["claude_code"] = true
		case "codex_exec", "codex-app-server", "codex_cli_rs":
			found["codex"] = true
		}
	}
	detected := []string{}
	for _, convention := range conventions {
		if found[convention] {
			detected = append(detected, convention)
		}
	}
	return detected
}

// DetectedLabel formats the conventions for a report header.
func DetectedLabel(detected []string) string {
	if len(detected) == 0 {
		return "none"
	}
	return strings.Join(detected, ", ")
}

func inventory(records []evidenceRecord) Inventory {
	groups := [][]string{conversationKeys, {attrOperation}, inputKeys, outputKeys, cacheKeys, toolKeys, decisionKeys}
	inv := Inventory{Records: len(records), Found: []FieldHit{}, Missing: []string{}}
	counts := map[string]int{}
	for i := range records {
		record := &records[i]
		if isModel(record) || isTool(record) {
			inv.OperationRecords++
		}
		for _, group := range groups {
			for _, key := range group {
				if record.Attrs[key] != "" {
					counts[key]++
				}
			}
		}
	}
	for _, group := range groups {
		present := false
		for _, key := range group {
			if counts[key] > 0 {
				inv.Found = append(inv.Found, FieldHit{Name: key, Records: counts[key]})
				present = true
			}
		}
		if !present && len(records) > 0 {
			inv.Missing = append(inv.Missing, group[0])
		}
	}
	return inv
}
