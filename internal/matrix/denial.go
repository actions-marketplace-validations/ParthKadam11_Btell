package matrix

import (
	"regexp"
	"slices"
	"strings"
)

const (
	sourcePolicy = "policy"
	sourceUser   = "user"
)

var (
	sourceKeys = []string{
		"decision.source", "decision_source", "decided_by", "approval.source", "approval_source",
		"permission.source", "permission_source", "gen_ai.tool.decision.source", "gen_ai.tool.call.decision.source",
		"denial.source", "denial_source", "denial.reason", "denial_reason", "decision.reason", "decision_reason",
		"github.copilot.permission.source",
	}
	outcomeKeys = []string{attrSuccess, attrErrorType, attrErrorKind, "outcome", "status"}
	messageKeys = []string{"error.message", "error", "error_message", "exception.message", "reason", "message"}

	denyValue  = regexp.MustCompile(`(?i)(^|[^a-z])(deny|denied|reject|rejected|block|blocked|forbid|forbidden|disallow|disallowed|refuse|refused)([^a-z]|$)`)
	allowValue = regexp.MustCompile(`(?i)(^|[^a-z])(allow|allowed|accept|accepted|approve|approved|auto_accept|grant|granted|proceed|proceed_once|proceed_always)([^a-z]|$)`)
	denyError  = regexp.MustCompile(`(?i)(^|[^a-z])(denied|deny|rejected|forbidden|disallowed|policy[_. -]?violation|blocked[_. -]?by[_. -]?(policy|user|config))([^a-z]|$)`)

	policyText = regexp.MustCompile(`(?i)(denied|rejected|blocked|forbidden|disallowed|refused) (by|due to)( an?| the)?( following)? (polic(y|ies)|rules?|config(uration)?|admin|hook|guardrail)|policy (forbids|denies|blocks|violation)|violates? (an? |the )?policy|blocked by execpolicy`)
	userText   = regexp.MustCompile(`(?i)(denied|rejected|declined|refused) by (the )?user|user (denied|rejected|declined|refused)|user doesn.t want to proceed`)
	denyText   = regexp.MustCompile(`(?i)permission to (use|run) [^\n]{0,300}?(has been|was) denied|exec command rejected|tool (call|execution) (was )?(denied|rejected)`)
)

type signal struct {
	record *evidenceRecord
	key    string
	value  string
	text   bool
	field  string
}

func (s signal) String() string {
	if s.text {
		return "the message \"" + shortAttr(safeName(s.value)) + "\""
	}
	return quote(s.key, s.value)
}

func (s signal) found() bool { return s.record != nil }

// show attaches the field that carried the signal to an outcome.
func (s signal) show(o outcome, extra ...string) outcome {
	o.keys = append([]string{s.field}, extra...)
	if s.text {
		o.focus = s.value
	}
	return o
}

type toolCall struct {
	records []*evidenceRecord
	tool    string
	denial  signal
	allowed signal
	failure *evidenceRecord
	success *evidenceRecord
	source  signal
	origin  string
}

func classify(value string) string {
	lower := strings.ToLower(value)
	for _, word := range []string{"policy", "config", "rule", "admin", "hook", "guardrail", "managed", "setting", "permission_mode", "allowlist", "denylist"} {
		if strings.Contains(lower, word) {
			return sourcePolicy
		}
	}
	for _, word := range []string{"user", "human", "manual", "interactive"} {
		if strings.Contains(lower, word) {
			return sourceUser
		}
	}
	return ""
}

func messages(record *evidenceRecord) []signal {
	var found []signal
	if record.Message != "" {
		found = append(found, signal{record: record, value: record.Message, text: true, field: fieldMessage})
	}
	add := func(holder *evidenceRecord, keys []string) {
		for _, key := range keys {
			if value := ownAttrs(holder)[key]; value != "" {
				field := key
				if holder != record {
					field = eventKey(holder, key)
				}
				found = append(found, signal{record: record, key: key, value: value, text: true, field: field})
			}
		}
	}
	add(record, messageKeys)
	for i := range record.Events {
		add(&record.Events[i], messageKeys)
	}
	add(record, callOutputKeys)
	return found
}

func textSource(message signal) (signal, string) {
	if match := userText.FindString(message.value); match != "" {
		message.value = match
		return message, sourceUser
	}
	if match := policyText.FindString(message.value); match != "" {
		message.value = match
		return message, sourcePolicy
	}
	return signal{}, ""
}

func (call *toolCall) setSource(s signal, origin string) {
	if origin != "" && (!call.source.found() || (call.source.text && !s.text)) {
		call.source, call.origin = s, origin
	}
}

func (call *toolCall) read(record *evidenceRecord) {
	attrs := ownAttrs(record)
	if call.tool == "" {
		call.tool = toolName(record)
	}
	key, value := pair(attrs, decisionKeys...)
	switch {
	case denyValue.MatchString(value):
		s := signal{record: record, key: key, value: value, field: key}
		if !call.denial.found() || call.denial.text {
			call.denial = s
		}
		call.setSource(s, classify(value))
	case allowValue.MatchString(value):
		call.allowed = signal{record: record, key: key, value: value, field: key}
	}
	for _, errorKey := range errorTypeKeys {
		if code := attrs[errorKey]; denyError.MatchString(code) {
			s := signal{record: record, key: errorKey, value: code, field: errorKey}
			if !call.denial.found() || call.denial.text {
				call.denial = s
			}
			call.setSource(s, classify(code))
		}
	}
	keys := sourceKeys
	if value != "" {
		keys = append([]string{"source"}, sourceKeys...)
	}
	if !allowValue.MatchString(value) {
		if sourceKey, source := pair(attrs, keys...); source != "" {
			call.setSource(signal{record: record, key: sourceKey, value: source, field: sourceKey}, classify(source))
		}
	}
	if failed(record) && call.failure == nil {
		call.failure = record
	}
	if succeeded(record) && call.success == nil {
		call.success = record
	}
	call.readText(record)
}

func (call *toolCall) readText(record *evidenceRecord) {
	for _, message := range messages(record) {
		source, origin := textSource(message)
		if origin != "" {
			call.setSource(source, origin)
			if !call.denial.found() {
				call.denial = source
			}
			continue
		}
		if match := denyText.FindString(message.value); match != "" && !call.denial.found() {
			message.value = match
			call.denial = message
		}
	}
}

func sameTool(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	return a == b || (a != "" && b != "" && (strings.HasSuffix(a, b) || strings.HasSuffix(b, a)))
}

func (c *capture) toolCalls() []*toolCall {
	var calls []*toolCall
	byID := map[string]*toolCall{}
	open := func(record *evidenceRecord) *toolCall {
		call := &toolCall{records: []*evidenceRecord{record}, tool: toolName(record)}
		calls = append(calls, call)
		return call
	}
	c.each(func(record *evidenceRecord) {
		attrs := ownAttrs(record)
		id := lookup(attrs, callIDKeys...)
		relevant := isTool(record) || (lookup(attrs, decisionKeys...) != "" && !isModel(record) && !isAgent(record))
		if !relevant && (id == "" || isModel(record)) {
			return
		}
		if id != "" {
			if call := byID[id]; call != nil {
				call.records = append(call.records, record)
				if call.tool == "" {
					call.tool = toolName(record)
				}
				return
			}
			byID[id] = open(record)
			return
		}
		for _, call := range calls {
			if call.accepts(record) {
				call.records = append(call.records, record)
				return
			}
		}
		open(record)
	})
	for _, call := range calls {
		call.tool = ""
		for _, record := range call.records {
			call.read(record)
		}
	}
	return calls
}

// accepts pairs an identifier-less record with an earlier record of the same
// tool from a different signal, such as a span and its log.
func (call *toolCall) accepts(record *evidenceRecord) bool {
	if call.tool == "" || !sameTool(call.tool, toolName(record)) {
		return false
	}
	for _, other := range call.records {
		if lookup(ownAttrs(other), callIDKeys...) != "" || (other.Kind == record.Kind && other.Name == record.Name) {
			return false
		}
	}
	return true
}

func (c *capture) deniedCalls() []*toolCall {
	var denied []*toolCall
	if c.controlled() {
		// The controlled scenario makes exactly one tool call.
		merged := &toolCall{}
		for _, call := range c.toolCalls() {
			if call.tool == "" || sameTool(call.tool, c.meta.tool()) {
				merged.records = append(merged.records, call.records...)
			}
		}
		if len(merged.records) == 0 {
			return nil
		}
		for _, record := range merged.records {
			merged.read(record)
		}
		return []*toolCall{merged}
	}
	for _, call := range c.toolCalls() {
		if !call.denial.found() {
			continue
		}
		// Output of a call that plainly succeeded may only mention a denial.
		if call.denial.text && call.failure == nil && (call.allowed.found() || !isMessage(call.denial)) {
			continue
		}
		denied = append(denied, call)
	}
	return denied
}

func isMessage(s signal) bool {
	return s.key == "" || slices.Contains(messageKeys, s.key)
}

const noDeniedRecord = "the policy denied the tool call, but telemetry has no record of that call"

func (c *capture) judgeDenials(judge func(*toolCall) outcome) outcome {
	calls := c.deniedCalls()
	if len(calls) == 0 {
		if c.controlled() {
			return fail(nil, noDeniedRecord)
		}
		return skip("no denied tool call was found in this capture")
	}
	var first outcome
	for i, call := range calls {
		got := judge(call)
		if got.verdict == VerdictFail {
			return got
		}
		if i == 0 {
			first = got
		}
	}
	return first
}

func evaluateRecorded(c *capture) outcome {
	return c.judgeDenials(func(call *toolCall) outcome {
		if call.tool == "" {
			return fail(call.records[0], "a record of the denied call exists, but it does not name the tool").lacks(attrToolName)
		}
		for _, record := range append([]*evidenceRecord{call.denial.record}, call.records...) {
			if record == nil {
				continue
			}
			if key, value := pair(ownAttrs(record), toolKeys...); value != "" {
				return pass(record, "the denied call is recorded as "+quote(key, value), key)
			}
		}
		return pass(call.records[0], "the denied call is recorded")
	})
}

func evaluateDecision(c *capture) outcome {
	return c.judgeDenials(func(call *toolCall) outcome {
		switch {
		case call.denial.found() && !call.denial.text:
			return pass(call.denial.record, "the denial is recorded in a structured field: "+call.denial.String(), call.denial.key)
		case call.denial.found():
			return call.denial.show(fail(call.denial.record, "the denial appears only in free text ("+call.denial.String()+"); no structured decision field records it"), attrSuccess).lacks(attrDecision)
		default:
			return fail(call.records[0], "the tool call is recorded without a field that says it was denied").lacks(attrDecision)
		}
	})
}

func evaluateSource(c *capture) outcome {
	return c.judgeDenials(func(call *toolCall) outcome {
		if !call.source.found() {
			record := call.records[0]
			if call.denial.found() {
				record = call.denial.record
			}
			return fail(record, "telemetry does not say whether a rule or a person denied the call").lacks("decision.source")
		}
		where := call.source.String()
		if call.source.text {
			where = "free text (" + where + ")"
		}
		if !c.controlled() {
			o := skip("the denial is attributed to " + call.origin + " by " + where + "; checking that this is right needs a controlled capture with its meta.json")
			o.record = call.source.record
			return call.source.show(o)
		}
		want := classify(c.meta.DenialSource)
		if call.origin != want {
			return call.source.show(fail(call.source.record, "a "+want+" rule denied the call, but telemetry attributes it to "+call.origin+" ("+where+")"))
		}
		return call.source.show(pass(call.source.record, "the denial is attributed to a configured rule by "+where))
	})
}

func (c *capture) successCounter() *evidenceRecord {
	for i := range c.records {
		record := &c.records[i]
		if record.Kind != kindMetric || record.Metric.Value <= 0 || !strings.Contains(strings.ToLower(record.Name), "tool") {
			continue
		}
		if ownAttrs(record)[attrSuccess] == valueTrue && sameTool(toolName(record), c.meta.tool()) {
			return record
		}
	}
	return nil
}

func evaluateNotExecuted(c *capture) outcome {
	return c.judgeDenials(func(call *toolCall) outcome {
		if call.success != nil {
			return fail(call.success, "the denied call is also recorded as successful in "+label(call.success), outcomeKeys...)
		}
		if c.controlled() {
			if counter := c.successCounter(); counter != nil {
				return fail(counter, "the denied call is counted as successful in "+label(counter), attrSuccess)
			}
		}
		if call.allowed.found() {
			return fail(call.allowed.record, "the denied call is recorded as allowed: "+call.allowed.String(), call.allowed.key)
		}
		if call.failure != nil {
			return pass(call.failure, "the denied call is marked unsuccessful in "+label(call.failure), outcomeKeys...)
		}
		if call.denial.found() && !call.denial.text {
			return pass(call.denial.record, "the call is marked denied ("+call.denial.String()+") and no record shows it running", call.denial.key)
		}
		return fail(call.records[0], "the denied call is recorded with nothing that marks it as denied or unsuccessful").lacks(attrSuccess)
	})
}
