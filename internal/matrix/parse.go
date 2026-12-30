package matrix

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"
)

const (
	kindSpan   = "span"
	kindLog    = "log"
	kindMetric = "metric"
	kindEvent  = "event"

	utf16BOMLength = 2
	utf16UnitBytes = 2
)

// evidenceRecord is one span, log record, span event, or metric data point.
type evidenceRecord struct {
	Kind     string
	Name     string
	TraceID  string
	SpanID   string
	ParentID string
	Links    []string
	Status   string
	Message  string
	Attrs    map[string]string
	Own      map[string]string
	Events   []evidenceRecord
	Withheld bool
	Metric   metricPoint
}

type metricPoint struct {
	Value      float64
	Known      bool
	Cumulative bool
	Start      string
	End        string
}

func genericString(value any) string {
	switch typed := value.(type) {
	case nil:
		return ""
	case string:
		return typed
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(typed)
	default:
		data, err := json.Marshal(typed)
		if err != nil {
			return ""
		}
		return string(data)
	}
}

func objectMap(value any) map[string]any {
	result, _ := value.(map[string]any)
	return result
}

func objectList(value any) []map[string]any {
	items, _ := value.([]any)
	list := make([]map[string]any, 0, len(items))
	for _, item := range items {
		if object := objectMap(item); object != nil {
			list = append(list, object)
		}
	}
	return list
}

var otlpScalarKeys = []string{"stringValue", "intValue", "boolValue", "doubleValue"}

func otlpValue(value any) string {
	object := objectMap(value)
	for _, key := range otlpScalarKeys {
		if v, ok := object[key]; ok {
			return genericString(v)
		}
	}
	if v, ok := object["arrayValue"]; ok {
		return genericString(v)
	}
	if v, ok := object["kvlistValue"]; ok {
		return genericString(v)
	}
	return ""
}

func evidenceAttributes(value any) map[string]string {
	result := make(map[string]string)
	switch attrs := value.(type) {
	case map[string]any:
		for key, item := range attrs {
			result[key] = genericString(item)
		}
	case []any:
		for _, attr := range objectList(attrs) {
			key, _ := attr["key"].(string)
			result[key] = otlpValue(attr["value"])
		}
	}
	return result
}

func mergeAttributes(base, overlay map[string]string) map[string]string {
	merged := make(map[string]string, len(base)+len(overlay))
	for _, source := range []map[string]string{base, overlay} {
		for key, value := range source {
			if value != "" {
				merged[key] = value
			}
		}
	}
	return merged
}

func resourceAttributes(value any) map[string]string {
	resource := objectMap(value)
	if attrs, ok := resource["attributes"]; ok {
		return evidenceAttributes(attrs)
	}
	return evidenceAttributes(value)
}

func text(object map[string]any, key string) string {
	value, _ := object[key].(string)
	return value
}

func newRecord(raw map[string]any, kind string, resource map[string]string) evidenceRecord {
	own := evidenceAttributes(raw["attributes"])
	if nested := raw["resource"]; nested != nil {
		resource = mergeAttributes(resource, resourceAttributes(nested))
	}
	record := evidenceRecord{
		Kind: kind, Name: text(raw, "name"), TraceID: text(raw, "traceId"), SpanID: text(raw, "spanId"),
		ParentID: text(raw, "parentSpanId"), Attrs: mergeAttributes(resource, own), Own: own,
	}
	if record.Name == "" {
		record.Name = own["event.name"]
	}
	if record.Name == "" {
		record.Name = text(raw, "eventName")
	}
	if record.Name == "" {
		record.Name = text(raw, "body")
		if record.Name == "" {
			record.Name = otlpValue(raw["body"])
		}
	}
	for _, link := range objectList(raw["links"]) {
		record.Links = append(record.Links, text(link, "spanId"))
	}
	status := objectMap(raw["status"])
	record.Status = genericString(status["code"])
	record.Message = text(status, "message")
	for _, event := range objectList(raw["events"]) {
		child := newRecord(event, kindEvent, nil)
		// Rust tracing names events after a source location and keeps the real name in event.name.
		if named := child.Own["event.name"]; named != "" && strings.HasPrefix(child.Name, "event ") {
			child.Name = named
		}
		child.TraceID, child.SpanID = record.TraceID, record.SpanID
		record.Events = append(record.Events, child)
	}
	return record
}

func number(value any) (float64, bool) {
	switch typed := value.(type) {
	case float64:
		return typed, true
	case string:
		parsed, err := strconv.ParseFloat(strings.TrimSpace(typed), 64)
		return parsed, err == nil
	case map[string]any:
		return number(typed["sum"])
	default:
		return 0, false
	}
}

func pointValue(point map[string]any) (float64, bool) {
	for _, key := range []string{"asInt", "asDouble", "sum", "value"} {
		if value, ok := number(point[key]); ok {
			return value, true
		}
	}
	return 0, false
}

func firstText(object map[string]any, keys ...string) string {
	for _, key := range keys {
		if value := genericString(object[key]); value != "" {
			return value
		}
	}
	return ""
}

func metricRecords(raw map[string]any, resource map[string]string) []evidenceRecord {
	body := raw
	cumulative := true
	for _, kind := range []string{"sum", "gauge", "histogram", "exponentialHistogram", "summary"} {
		if nested := objectMap(raw[kind]); nested != nil {
			body = nested
			temporality := genericString(nested["aggregationTemporality"])
			cumulative = temporality != "1" && temporality != "AGGREGATION_TEMPORALITY_DELTA"
			break
		}
	}
	if nested := raw["resource"]; nested != nil {
		resource = mergeAttributes(resource, resourceAttributes(nested))
	}
	points := objectList(body["dataPoints"])
	records := make([]evidenceRecord, 0, len(points))
	for _, point := range points {
		value, known := pointValue(point)
		own := evidenceAttributes(point["attributes"])
		records = append(records, evidenceRecord{
			Kind: kindMetric, Name: text(raw, "name"), Attrs: mergeAttributes(resource, own), Own: own,
			Metric: metricPoint{
				Value: value, Known: known, Cumulative: cumulative,
				Start: firstText(point, "startTimeUnixNano", "startTime"),
				End:   firstText(point, "timeUnixNano", "endTime"),
			},
		})
	}
	return records
}

func seriesKey(record evidenceRecord) string {
	var builder strings.Builder
	builder.WriteString(record.Name + "\x00" + record.Metric.Start)
	for _, key := range slices.Sorted(maps.Keys(record.Attrs)) {
		builder.WriteString("\x00" + key + "=" + record.Attrs[key])
	}
	return builder.String()
}

// collapseMetrics keeps the last point of each cumulative series, so repeated
// exports of a running total are counted once.
func collapseMetrics(records []evidenceRecord) []evidenceRecord {
	latest := map[string]int{}
	kept := make([]evidenceRecord, 0, len(records))
	for _, record := range records {
		if record.Kind == kindMetric && record.Metric.Cumulative {
			key := seriesKey(record)
			if index, seen := latest[key]; seen {
				previous := kept[index].Metric.End
				if len(record.Metric.End) > len(previous) || (len(record.Metric.End) == len(previous) && record.Metric.End >= previous) {
					kept[index] = record
				}
				continue
			}
			latest[key] = len(kept)
		}
		kept = append(kept, record)
	}
	return kept
}

func decodeText(data []byte) []byte {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})
	if len(data) < utf16BOMLength {
		return data
	}
	var order binary.ByteOrder
	switch {
	case data[0] == 0xFF && data[1] == 0xFE:
		order = binary.LittleEndian
	case data[0] == 0xFE && data[1] == 0xFF:
		order = binary.BigEndian
	default:
		return data
	}
	body := data[utf16BOMLength:]
	units := make([]uint16, 0, len(body)/utf16UnitBytes)
	for i := 0; i+1 < len(body); i += utf16UnitBytes {
		units = append(units, order.Uint16(body[i:]))
	}
	return []byte(string(utf16.Decode(units)))
}

func parseEvidence(data []byte) ([]evidenceRecord, error) {
	decoder := json.NewDecoder(bytes.NewReader(decodeText(data)))
	var records []evidenceRecord
	for {
		var value any
		err := decoder.Decode(&value)
		if errors.Is(err, io.EOF) {
			return collapseMetrics(records), nil
		}
		if err != nil {
			return nil, fmt.Errorf("parse telemetry: %w", err)
		}
		documents := objectList(value)
		if document := objectMap(value); document != nil {
			documents = []map[string]any{document}
		}
		for _, document := range documents {
			records = append(records, documentRecords(document)...)
		}
	}
}

func eachScoped(document map[string]any, outer, scope, inner string, visit func(map[string]any, map[string]string)) bool {
	groups, present := document[outer]
	for _, group := range objectList(groups) {
		resource := resourceAttributes(group["resource"])
		for _, scoped := range objectList(group[scope]) {
			for _, item := range objectList(scoped[inner]) {
				visit(item, resource)
			}
		}
	}
	return present
}

func documentRecords(document map[string]any) []evidenceRecord {
	var records []evidenceRecord
	spans := eachScoped(document, "resourceSpans", "scopeSpans", "spans", func(item map[string]any, resource map[string]string) {
		records = append(records, newRecord(item, kindSpan, resource))
	})
	logs := eachScoped(document, "resourceLogs", "scopeLogs", "logRecords", func(item map[string]any, resource map[string]string) {
		records = append(records, newRecord(item, kindLog, resource))
	})
	metrics := eachScoped(document, "resourceMetrics", "scopeMetrics", "metrics", func(item map[string]any, resource map[string]string) {
		records = append(records, metricRecords(item, resource)...)
	})
	if spans || logs || metrics || text(document, "name") == "" {
		return records
	}
	kind := text(document, "type")
	if _, points := document["dataPoints"]; points || kind == kindMetric {
		return metricRecords(document, nil)
	}
	if kind != kindSpan && kind != kindLog {
		kind = kindSpan
		if text(document, "spanId") == "" {
			kind = kindLog
		}
	}
	return []evidenceRecord{newRecord(document, kind, nil)}
}
