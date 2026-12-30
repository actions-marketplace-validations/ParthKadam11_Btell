package matrix

import (
	"slices"
	"strconv"
	"strings"
)

const (
	fieldStatus   = "status"
	fieldMessage  = "status.message"
	fieldSpanID   = "spanId"
	fieldParentID = "parentSpanId"
	fieldValue    = "value"
	eventPrefix   = "event."
	proofLimit    = 12
	focusLead     = 18
	ellipsis      = "..."
	proofValueMax = 2000
	localModel    = "Local model"
)

// ProofField is one field shown as evidence for a published result.
type ProofField struct {
	Name    string `json:"name"`
	Value   string `json:"value,omitempty"`
	Missing bool   `json:"missing,omitempty"`
}

// ProofRecord is one record the evaluator relied on.
type ProofRecord struct {
	Kind   string       `json:"kind"`
	Name   string       `json:"name"`
	SpanID string       `json:"span_id,omitempty"`
	Fields []ProofField `json:"fields"`
}

// Comparison sets a total computed by the evaluator beside what the stub model reported.
type Comparison struct {
	Label     string `json:"label"`
	Telemetry string `json:"telemetry"`
	Other     string `json:"other"`
	Source    string `json:"source"`
}

// Proof is the full set of records and totals behind one result.
type Proof struct {
	Records    []ProofRecord `json:"records"`
	Comparison []Comparison  `json:"comparison"`
}

type shown struct {
	record *evidenceRecord
	keys   []string
}

func (o outcome) also(record *evidenceRecord, keys ...string) outcome {
	if record != nil {
		o.more = append(slices.Clone(o.more), shown{record: record, keys: keys})
	}
	return o
}

func eventKey(event *evidenceRecord, key string) string {
	return eventPrefix + event.Name + "." + key
}

// fieldOf reads an attribute or one of the record's own properties.
func fieldOf(record *evidenceRecord, key string) string {
	if value := record.Attrs[key]; value != "" {
		return value
	}
	switch key {
	case fieldStatus:
		if isErrorStatus(record.Status) {
			return "Error"
		}
		if isOKStatus(record.Status) {
			return "OK"
		}
	case fieldMessage:
		return record.Message
	case fieldSpanID:
		return record.SpanID
	case fieldParentID:
		return record.ParentID
	case fieldValue:
		if record.Kind == kindMetric && record.Metric.Known {
			return strconv.FormatFloat(record.Metric.Value, 'f', -1, 64)
		}
	}
	if rest, ok := strings.CutPrefix(key, eventPrefix); ok {
		for i := range record.Events {
			event := &record.Events[i]
			if inner, found := strings.CutPrefix(rest, event.Name+"."); found && event.Attrs[inner] != "" {
				return event.Attrs[inner]
			}
		}
	}
	return ""
}

func proofRecord(record *evidenceRecord, keys, missing []string) ProofRecord {
	kinds := map[string]string{kindSpan: "Span", kindLog: "Log", kindMetric: "Metric"}
	out := ProofRecord{Kind: kinds[record.Kind], Name: safeName(record.Name), SpanID: record.SpanID, Fields: []ProofField{}}
	if len(keys) == 0 {
		keys = excerptKeys
	}
	if record.Kind == kindMetric {
		keys = append(slices.Clone(keys), fieldValue)
	}
	seen := map[string]bool{}
	for _, key := range keys {
		value := fieldOf(record, key)
		if value == "" || seen[key] {
			continue
		}
		seen[key] = true
		value = safeExcerptValue(*record, key, value)
		if runes := []rune(value); len(runes) > proofValueMax {
			value = string(runes[:proofValueMax]) + "..."
		}
		out.Fields = append(out.Fields, ProofField{Name: key, Value: value})
	}
	for _, key := range missing {
		if !seen[key] {
			out.Fields = append(out.Fields, ProofField{Name: key, Missing: true})
		}
	}
	return out
}

func proofOf(o outcome) *Proof {
	proof := &Proof{Records: []ProofRecord{}, Comparison: append([]Comparison{}, o.compare...)}
	if o.record != nil {
		proof.Records = append(proof.Records, proofRecord(o.record, o.keys, o.missing))
	}
	for _, item := range o.more {
		if len(proof.Records) == proofLimit {
			break
		}
		proof.Records = append(proof.Records, proofRecord(item.record, item.keys, nil))
	}
	return proof
}

// EvaluateWithProof runs one check on a controlled capture and returns the
// records and totals behind the verdict.
func EvaluateWithProof(files []OwnFile, check string) (OwnResult, *Proof) {
	controlled, _, _ := groupFiles(files)
	spec := specFor(check)
	for _, c := range controlled {
		if c.meta.Scenario == spec.scenario {
			return c.judge(spec)
		}
	}
	return result(spec, outcome{verdict: VerdictCaptureFailed, observed: "the capture could not be read"}, ""), proofOf(outcome{})
}

// focus clips a long value around the phrase that mattered.
func focus(value, phrase string) string {
	value = strings.Join(strings.Fields(value), " ")
	at := strings.Index(value, phrase)
	if phrase == "" || at < 0 || len([]rune(value[:at])) < excerptMaxLength/2 {
		return shortAttr(value)
	}
	start := []rune(value[:at])
	lead := min(len(start), focusLead)
	return ellipsis + clip(string(start[len(start)-lead:])+value[at:], excerptMaxLength-len(ellipsis))
}
