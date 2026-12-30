package matrix

import (
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	standardCache = []string{attrUsageCache, "gen_ai.usage.cache_read_input_tokens", "gen_ai.usage.cached_tokens"}
	vendorIn      = []string{"input_tokens", "input_token_count", "prompt_tokens", "prompt_token_count"}
	vendorOut     = []string{"output_tokens", "output_token_count", "completion_tokens"}
	vendorCache   = []string{"cache_read_tokens", "cache_read_input_tokens", "cached_tokens", "cached_input_tokens", "cached_token_count", "cached_content_token_count"}
	inputKeys     = append([]string{attrUsageIn, "gen_ai.usage.prompt_tokens"}, vendorIn...)
	outputKeys    = append([]string{attrUsageOut, "gen_ai.usage.completion_tokens"}, vendorOut...)
	cacheKeys     = append(slices.Clone(standardCache), vendorCache...)
	metricType    = []string{"gen_ai.token.type", "token_type", "token.type", "type"}
	metricName    = regexp.MustCompile(`(?i)token[._]?(usage|count)|tokens?$`)
)

const (
	tokensIn    = "input"
	tokensCache = "cache"
	viewsNeeded = 2
)

type series struct {
	name      string
	field     string
	outField  string
	cacheName string
	standard  bool
	aggregate bool
	metric    bool
	hasCache  bool
	hasOutput bool
	total     Usage
	record    *evidenceRecord
	members   []*evidenceRecord
	others    []*evidenceRecord
}

func count(attrs map[string]string, keys ...string) (int64, string) {
	key, value := pair(attrs, keys...)
	if key == "" {
		return 0, ""
	}
	parsed, err := strconv.ParseFloat(value, 64)
	if err != nil || parsed < 0 || math.IsInf(parsed, 0) || math.IsNaN(parsed) {
		return 0, ""
	}
	return int64(parsed), key
}

func recordType(record *evidenceRecord) string {
	if op := ownAttrs(record)[attrOperation]; op != "" {
		return record.Kind + "s with operation " + shortAttr(safeName(op))
	}
	return record.Kind + "s named " + safeName(record.Name)
}

type seriesSet struct {
	index map[string]*series
	list  []*series
}

func (set *seriesSet) get(id string, fresh series) *series {
	if found := set.index[id]; found != nil {
		return found
	}
	set.index[id] = &fresh
	set.list = append(set.list, &fresh)
	return &fresh
}

func (set *seriesSet) add(record *evidenceRecord, standard bool, in, out, cache []string) {
	attrs := ownAttrs(record)
	input, field := count(attrs, in...)
	if field == "" {
		return
	}
	output, outField := count(attrs, out...)
	cached, cacheField := count(attrs, append(slices.Clone(cache), cacheKeys...)...)
	name := recordType(record)
	s := set.get(name+"|"+field, series{name: name, field: field, standard: standard, aggregate: isAgent(record), record: record})
	s.total.Input += input
	s.total.Output += output
	s.total.CacheRead += cached
	s.hasCache = s.hasCache || cacheField != ""
	s.hasOutput = s.hasOutput || outField != ""
	if s.outField == "" {
		s.outField = outField
	}
	if s.cacheName == "" {
		s.cacheName = cacheField
	}
	s.members = append(s.members, record)
}

func tokenKind(value string) string {
	kind := strings.NewReplacer("_", "", ".", "", "-", "").Replace(strings.ToLower(value))
	switch kind {
	case tokensIn, "inputtokens", "prompt", "prompttokens":
		return tokensIn
	case attrOutput, "outputtokens", "completion", "completiontokens":
		return attrOutput
	case tokensCache, "cached", "cacheread", "cachedinput", "cachereadinput", "cachereadtokens", "cachedtokens", "cachereadinputtokens", "cachedinputtokens":
		return tokensCache
	}
	return ""
}

func (set *seriesSet) addMetric(record *evidenceRecord) {
	if !record.Metric.Known || !metricName.MatchString(record.Name) {
		return
	}
	group, kind := record.Name, tokenKind(lookup(ownAttrs(record), metricType...))
	if kind == "" {
		for _, suffix := range []string{".cache_read.input_tokens", ".input_tokens", ".output_tokens"} {
			if prefix, ok := strings.CutSuffix(record.Name, suffix); ok {
				group, kind = prefix, tokenKind(suffix[1:])
				break
			}
		}
	}
	if kind == "" {
		return
	}
	s := set.get("metric|"+group, series{name: "metric " + safeName(group), field: safeName(group), standard: strings.HasPrefix(group, "gen_ai."), metric: true, record: record})
	value := int64(math.Round(record.Metric.Value))
	switch kind {
	case tokensIn:
		s.total.Input += value
		s.record = record
		s.members = append(s.members, record)
	case attrOutput:
		s.total.Output += value
		s.hasOutput = true
		s.outField = record.Name
		s.others = append(s.others, record)
	case tokensCache:
		s.total.CacheRead += value
		s.hasCache = true
		s.cacheName = record.Name
		s.others = append(s.others, record)
	}
}

// usageSeries groups token counts by the kind of record that carries them.
func (c *capture) usageSeries() (direct, totals []*series) {
	set := &seriesSet{index: map[string]*series{}}
	for i := range c.records {
		record := &c.records[i]
		switch {
		case record.Kind == kindMetric:
			set.addMetric(record)
		case isTool(record):
		default:
			set.add(record, true, []string{attrUsageIn}, []string{attrUsageOut}, standardCache)
			set.add(record, false, append([]string{"gen_ai.usage.prompt_tokens"}, vendorIn...), append([]string{"gen_ai.usage.completion_tokens"}, vendorOut...), vendorCache)
		}
	}
	for _, s := range set.list {
		if len(s.members) == 0 {
			continue
		}
		if s.aggregate {
			totals = append(totals, s)
		} else {
			direct = append(direct, s)
		}
	}
	if len(direct) == 0 {
		return totals, nil
	}
	return direct, totals
}

func (s *series) String() string {
	if s.metric {
		return s.name
	}
	return s.field + " on " + s.name
}

// duplicate finds usage that one series counts twice.
func (c *capture) duplicate(s *series) outcome {
	if s.metric {
		return outcome{}
	}
	seen := map[string]bool{}
	members := map[*evidenceRecord]bool{}
	for _, record := range s.members {
		members[record] = true
	}
	for _, record := range s.members {
		if id := ownAttrs(record)["gen_ai.response.id"]; id != "" {
			if seen[id] {
				return fail(record, s.String()+" counts the same model response more than once", "gen_ai.response.id", s.field)
			}
			seen[id] = true
		}
		if record.Kind != kindSpan || s.aggregate {
			continue
		}
		for _, parent := range c.ancestors(record) {
			if members[parent] {
				return fail(parent, s.String()+" records usage on a span nested inside another span of the same kind", s.field)
			}
		}
	}
	return outcome{}
}

func (s *series) inputMatches(want Usage) bool {
	return s.total.Input == want.Input || (!s.standard && s.total.Input == want.Input-want.CacheRead)
}

func (s *series) keys() []string {
	if s.metric {
		key, _ := pair(ownAttrs(s.record), metricType...)
		return []string{key}
	}
	return []string{s.field, s.outField, s.cacheName}
}

func compare(name string, got, want int64) Comparison {
	return Comparison{Label: name, Telemetry: strconv.FormatInt(got, 10), Other: strconv.FormatInt(want, 10), Source: localModel}
}

func (s *series) named(field, kind string) string {
	if s.metric {
		return s.name + " (" + kind + ")"
	}
	return field + " on " + s.name
}

func (o outcome) include(record *evidenceRecord, keys []string) outcome {
	if record == o.record {
		o.keys = append(slices.Clone(o.keys), keys...)
		return o
	}
	at := slices.IndexFunc(o.more, func(item shown) bool { return item.record == record })
	if at < 0 {
		return o.also(record, keys...)
	}
	o.more[at].keys = append(slices.Clone(o.more[at].keys), keys...)
	return o
}

// withTotals attaches every series and its totals to a usage outcome.
func withTotals(o outcome, list []*series, want Usage, cache bool) outcome {
	for _, s := range list {
		expected, input := want.Input, s.named(s.field, tokensIn)
		if !s.standard && want.CacheRead > 0 && s.total.Input == want.Input-want.CacheRead {
			expected = want.Input - want.CacheRead
			input += ", excluding cached tokens"
		}
		if cache && s.hasCache {
			o.compare = append(o.compare, compare(s.named(s.cacheName, "cached"), s.total.CacheRead, want.CacheRead))
		}
		o.compare = append(o.compare, compare(input, s.total.Input, expected))
		if !cache && s.hasOutput {
			o.compare = append(o.compare, compare(s.named(s.outField, attrOutput), s.total.Output, want.Output))
		}
		for _, record := range slices.Concat(s.members, s.others) {
			o = o.include(record, s.keys())
		}
	}
	return o
}

func evaluateUsage(c *capture) outcome {
	direct, totals := c.usageSeries()
	if len(direct) == 0 {
		if c.controlled() {
			return fail(nil, "the model reported token usage, but telemetry records none").lacks(attrUsageIn)
		}
		return skip("no token usage was found in this capture")
	}
	for _, s := range direct {
		if got := c.duplicate(s); got.verdict != "" {
			return got
		}
	}
	note := ""
	if len(totals) > 0 {
		note = "Totals on " + totals[0].name + " are labelled separately, so they are left out of the sum."
	}
	if !c.controlled() {
		return compareSeries(direct).withNote(note)
	}
	want := c.meta.total()
	return withTotals(matchUsage(direct, totals, want).withNote(note), direct, want, false)
}

func matchUsage(direct, totals []*series, want Usage) outcome {
	for _, s := range direct {
		if !s.inputMatches(want) {
			return fail(s.record, fmt.Sprintf("%s adds up to %d input tokens; the model reported %d", s, s.total.Input, want.Input), s.keys()...)
		}
		if s.hasOutput && s.total.Output != want.Output {
			return fail(s.record, fmt.Sprintf("%s adds up to %d output tokens; the model reported %d", s.name, s.total.Output, want.Output), s.keys()...)
		}
	}
	for _, s := range totals {
		if s.total.Output > want.Output {
			return fail(s.record, fmt.Sprintf("totals on %s add up to %d output tokens, more than the %d the model reported", s.name, s.total.Output, want.Output), s.keys()...)
		}
	}
	return pass(direct[0].record, fmt.Sprintf("each of the %d token series matches the model's %d input and %d output tokens", len(direct), want.Input, want.Output), direct[0].keys()...)
}

func compareSeries(direct []*series) outcome {
	var views []*series
	for _, s := range direct {
		if s.hasOutput && !slices.ContainsFunc(views, func(v *series) bool { return v.name == s.name }) {
			views = append(views, s)
		}
	}
	if len(views) < viewsNeeded {
		return skip("only one view of token usage is present; comparing it needs a second view or a controlled capture with its meta.json")
	}
	for _, s := range views[1:] {
		if s.total.Output != views[0].total.Output {
			o := skip(fmt.Sprintf("%s has %d output tokens and %s has %d; without a controlled capture this may be partial coverage", views[0].name, views[0].total.Output, s.name, s.total.Output))
			o.record = s.record
			return o
		}
	}
	return pass(views[0].record, fmt.Sprintf("%d separate views of token usage agree on %d output tokens", len(views), views[0].total.Output), views[0].field)
}

func evaluateCache(c *capture) outcome {
	direct, _ := c.usageSeries()
	if !c.controlled() {
		return inspectCache(direct)
	}
	want := c.meta.total()
	if len(direct) == 0 {
		return fail(nil, "the model reported cached tokens, but telemetry records no token usage").lacks(attrUsageCache)
	}
	return withTotals(matchCache(direct, want), direct, want, true)
}

func matchCache(direct []*series, want Usage) outcome {
	var reported *series
	exclusive := ""
	for _, s := range direct {
		if s.hasCache {
			if s.total.CacheRead != want.CacheRead {
				return fail(s.record, fmt.Sprintf("%s reports %d cached tokens; the model reported %d", s.name, s.total.CacheRead, want.CacheRead), s.field)
			}
			if reported == nil {
				reported = s
			}
		}
		switch {
		case s.total.Input == want.Input:
		case s.total.Input == want.Input-want.CacheRead && s.standard:
			return fail(s.record, fmt.Sprintf("%s leaves cached tokens out (%d of %d); the OpenTelemetry conventions include them", s, s.total.Input, want.Input), s.field)
		case s.total.Input == want.Input-want.CacheRead:
			if exclusive == "" {
				exclusive = s.String()
			}
		default:
			return fail(s.record, fmt.Sprintf("%s adds up to %d input tokens; the model reported %d including %d cached", s, s.total.Input, want.Input, want.CacheRead), s.field)
		}
	}
	if reported == nil {
		return fail(direct[0].record, fmt.Sprintf("the model reported %d cached tokens, but telemetry does not report them separately", want.CacheRead), direct[0].field).lacks(attrUsageCache)
	}
	got := pass(reported.record, fmt.Sprintf("telemetry reports the model's %d cached tokens, and every input count includes or excludes them consistently", want.CacheRead), append([]string{reported.cacheName}, reported.keys()...)...)
	if exclusive != "" {
		got = got.withNote("The vendor field " + exclusive + " leaves cached tokens out, which is allowed outside the gen_ai namespace.")
	}
	return got
}

func inspectCache(direct []*series) outcome {
	var reported *series
	for _, s := range direct {
		if s.total.CacheRead == 0 {
			continue
		}
		if s.standard && s.total.CacheRead > s.total.Input {
			return fail(s.record, fmt.Sprintf("%s is %d, less than the %d cached tokens it should include", s, s.total.Input, s.total.CacheRead), s.field)
		}
		if reported == nil {
			reported = s
		}
	}
	if reported == nil {
		return skip("no cached tokens were found in this capture")
	}
	o := skip(fmt.Sprintf("%d cached tokens are reported; checking them needs a controlled capture with its meta.json", reported.total.CacheRead))
	o.record = reported.record
	return o
}

var (
	costWord     = regexp.MustCompile(`(?i)(^|[._])(costs?|estimated_?cost|total_?cost)([._]|$)|cost[._]?(usd|amount)|usd[._]?cost`)
	costSource   = regexp.MustCompile(`(?i)source|origin|basis|provenance|estimat|pricing|method|kind|type`)
	estimateWord = regexp.MustCompile(`(?i)^(.*[._])?estimated?[._]`)
	costOther    = regexp.MustCompile(`(?i)currency|unit|limit|budget|max|count`)
)

// copilotMultiplier is documented by GitHub as a per-request billing
// multiplier and explicitly not a monetary value.
const copilotMultiplier = "github.copilot.cost"

func costField(key string) bool {
	return key != copilotMultiplier && costWord.MatchString(key) && !costSource.MatchString(estimateWord.ReplaceAllString(key, "")) && !costOther.MatchString(key)
}

func provenance(attrs map[string]string, field string) string {
	if strings.Contains(strings.ToLower(field), "estimat") {
		return field
	}
	for _, key := range slices.Sorted(maps.Keys(attrs)) {
		value := strings.ToLower(attrs[key])
		if value == "" || value == valueFalse || value == "unknown" {
			continue
		}
		if costWord.MatchString(key) && costSource.MatchString(key) {
			return quote(key, attrs[key])
		}
	}
	return ""
}

func evaluateCost(c *capture) outcome {
	var marked outcome
	var multiplier *evidenceRecord
	for i := range c.records {
		record := &c.records[i]
		attrs := ownAttrs(record)
		if multiplier == nil && attrs[copilotMultiplier] != "" {
			multiplier = record
		}
		field, amount := "", 0.0
		if record.Kind == kindMetric {
			if !record.Metric.Known || !costField(record.Name) {
				continue
			}
			field, amount = record.Name, record.Metric.Value
		} else {
			for _, key := range slices.Sorted(maps.Keys(attrs)) {
				if !costField(key) {
					continue
				}
				if value, ok := number(attrs[key]); ok {
					field, amount = key, value
					break
				}
			}
		}
		if field == "" {
			continue
		}
		shown := fmt.Sprintf("%s=%s", safeName(field), strconv.FormatFloat(amount, 'g', 6, 64))
		source := provenance(record.Attrs, field)
		if source == "" {
			return fail(record, shown+" is reported with nothing that says where the value came from or that it is an estimate", field).lacks("gen_ai.usage.cost.source")
		}
		if marked.verdict == "" {
			marked = pass(record, shown+" is reported with its origin ("+source+")", field)
		}
	}
	if marked.verdict != "" {
		return marked
	}
	o := skip("no cost is reported; reporting cost is optional, so this check does not apply")
	if multiplier != nil {
		o.record, o.keys = multiplier, []string{copilotMultiplier}
		o.note = "GitHub documents " + copilotMultiplier + " as a per-request billing multiplier that is not a monetary value, so it is not treated as reported cost."
	}
	return o
}
