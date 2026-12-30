package matrix

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

func (c *capture) conversation(record *evidenceRecord) (*evidenceRecord, string, string) {
	if key, value := pair(record.Attrs, conversationKeys...); value != "" {
		return record, key, value
	}
	for _, parent := range c.ancestors(record) {
		if key, value := pair(parent.Attrs, conversationKeys...); value != "" {
			return parent, key, value
		}
	}
	return nil, "", ""
}

func evaluateConversation(c *capture) outcome {
	total, missing := 0, 0
	var first, gap *evidenceRecord
	firstKey := ""
	values := map[string]string{}
	var split outcome
	c.each(func(record *evidenceRecord) {
		if !isModel(record) && !isTool(record) {
			return
		}
		total++
		holder, key, value := c.conversation(record)
		if holder == nil {
			missing++
			if gap == nil {
				gap = record
			}
			return
		}
		if first == nil {
			first, firstKey = holder, key
		}
		if previous, seen := values[key]; seen && previous != value && split.verdict == "" {
			split = fail(holder, "one conversation was run, but "+key+" has more than one value", key)
		}
		values[key] = value
	})
	switch {
	case total == 0 && c.controlled():
		return fail(nil, "telemetry has no recognizable model or tool records").lacks(attrGenAIConversation)
	case total == 0:
		return skip("no model or tool records were found in this capture")
	case missing > 0:
		return fail(gap, fmt.Sprintf("%d of %d model and tool records have no conversation identifier, for example %s", missing, total, label(gap))).lacks(attrGenAIConversation)
	case c.controlled() && split.verdict != "":
		return split
	}
	o := pass(first, fmt.Sprintf("all %d model and tool records carry or inherit a conversation identifier (%s)", total, firstKey), firstKey)
	seen := map[string]bool{first.Kind + first.Name: true}
	c.each(func(record *evidenceRecord) {
		if (isModel(record) || isTool(record)) && !seen[record.Kind+record.Name] && len(o.more) < excerptAttrLimit {
			seen[record.Kind+record.Name] = true
			if key, _ := pair(record.Attrs, conversationKeys...); key != "" {
				o = o.also(record, key)
			}
		}
	})
	return o
}

var (
	attemptKeys = []string{"attempt", "attempt.number", "attempt_number", "attempts", "num_attempts", "gen_ai.request.attempt"}
	retryKeys   = []string{"http.request.resend_count", "retry.attempt", "retry_attempt", "retry.count", "retry_count", "retries", "num_retries", "gen_ai.request.retries"}
)

func positive(attrs map[string]string, floor int, keys []string) (string, string) {
	for _, key := range keys {
		n, err := strconv.Atoi(attrs[key])
		if err == nil && n > floor {
			return key, attrs[key]
		}
	}
	return "", ""
}

func retryMarker(record *evidenceRecord) outcome {
	attrs := ownAttrs(record)
	if key, value := positive(attrs, 0, retryKeys); value != "" {
		return pass(record, "the retry is recorded as "+quote(key, value), key)
	}
	// Some agents count attempts from 0 and others from 1, so only values above 1 are unambiguous.
	if key, value := positive(attrs, 1, attemptKeys); value != "" {
		return pass(record, "the model call records more than one attempt ("+quote(key, value)+")", key)
	}
	attempts := 0
	for i := range record.Events {
		event := &record.Events[i]
		if strings.Contains(event.Name, "attempt") {
			attempts++
		}
		if key, value := positive(event.Attrs, 0, retryKeys); value != "" {
			return pass(record, "the retry is recorded as "+quote(key, value)+" in an event on "+label(record), eventKey(event, key))
		}
	}
	if attempts > 1 {
		return pass(record, fmt.Sprintf("%s records %d attempts", label(record), attempts))
	}
	return outcome{}
}

type link struct{ id, field string }

func (c *capture) correlation(record *evidenceRecord) []link {
	var ids []link
	for _, key := range turnKeys {
		if value := record.Attrs[key]; value != "" {
			ids = append(ids, link{key + "=" + value, key})
		}
	}
	if record.Kind == kindSpan && record.ParentID != "" {
		ids = append(ids, link{"parent=" + record.ParentID, fieldParentID})
	}
	if record.Kind == kindLog && record.SpanID != "" {
		ids = append(ids, link{"span=" + record.SpanID, fieldSpanID})
	}
	if holder, key, value := c.conversation(record); value != "" {
		if holder != record {
			key = fieldParentID
			if record.Kind == kindLog {
				key = fieldSpanID
			}
		}
		ids = append(ids, link{"conversation=" + value, key})
	}
	return ids
}

func distance(a, b *evidenceRecord) int {
	switch {
	case a.Kind == b.Kind && a.Name == b.Name:
		return 0
	case a.Kind == b.Kind:
		return 1
	default:
		return viewsNeeded
	}
}

func evaluateRetry(c *capture) outcome {
	var failures, successes []*evidenceRecord
	var marked outcome
	c.each(func(record *evidenceRecord) {
		if isTool(record) {
			return
		}
		if marked.verdict == "" && (isModel(record) || (c.controlled() && positiveFound(record))) {
			marked = retryMarker(record)
		}
		if !isModel(record) {
			return
		}
		switch {
		case failed(record):
			failures = append(failures, record)
		case hasUsage(record) || succeeded(record) || httpStatus(record) == httpSuccess:
			successes = append(successes, record)
		}
	})
	if !c.controlled() {
		if marked.verdict != "" {
			return marked
		}
		return skip("no retry marker was found; telling a retry from an unrelated later request needs a controlled capture with its meta.json")
	}
	for _, failure := range failures {
		ids := c.correlation(failure)
		ordered := slices.Clone(successes)
		// Prefer a retry recorded in the same form as the failure.
		slices.SortStableFunc(ordered, func(a, b *evidenceRecord) int { return distance(failure, a) - distance(failure, b) })
		for _, success := range ordered {
			theirs := c.correlation(success)
			for _, ours := range ids {
				at := slices.IndexFunc(theirs, func(other link) bool { return other.id == ours.id })
				if at < 0 {
					continue
				}
				status, _ := pair(ownAttrs(failure), statusKeys...)
				later, _ := pair(ownAttrs(success), statusKeys...)
				used, _ := pair(ownAttrs(success), inputKeys...)
				o := pass(failure, "the failed attempt ("+label(failure)+") and the successful retry share an identifier", status, attrErrorType, fieldStatus, "attempt", ours.field)
				return o.also(success, later, used, "attempt", theirs[at].field)
			}
		}
	}
	if marked.verdict != "" {
		return marked
	}
	if len(failures) > 0 {
		return fail(failures[0], "the failed attempt is recorded, but nothing connects it to the successful retry")
	}
	if len(successes) > 0 {
		return fail(successes[0], "the model request was retried, but telemetry shows only one successful attempt").lacks("attempt")
	}
	return fail(nil, "the model request was retried, but telemetry has no record of it").lacks("attempt")
}

func positiveFound(record *evidenceRecord) bool {
	for i := range record.Events {
		if _, value := positive(record.Events[i].Attrs, 0, retryKeys); value != "" {
			return true
		}
	}
	return false
}

var (
	childIDKeys  = []string{"child_thread_id", "child.thread.id", "child_conversation_id", "child.conversation.id", "child_session_id", "child.session.id", "subagent.id", "subagent_id", "sub_agent_id"}
	parentIDKeys = []string{"parent_thread_id", "root_thread_id", "parent.thread.id", "parent_conversation_id", "parent.conversation.id", "parent_session_id", "parent.session.id", "gen_ai.parent.conversation.id", "parent_agent_id", "parent.agent.id"}
	spawnTool    = regexp.MustCompile(`(?i)^(agent|task|delegate|delegate_task|new_task)$|spawn_agent$|invoke_agent$|sub_?agent`)
	childName    = regexp.MustCompile(`(?i)sub[_-]?agent`)
	childRole    = regexp.MustCompile(`(?i)^sub[_-]?agent$`)
)

func isSpawn(record *evidenceRecord) bool {
	return isTool(record) && (spawnTool.MatchString(toolName(record)) || ownAttrs(record)["gen_ai.transfer.target.name"] != "")
}

func isChild(record *evidenceRecord) bool {
	attrs := ownAttrs(record)
	if isTool(record) {
		return false
	}
	return attrs["agent_id"] != "" || lookup(attrs, childIDKeys...) != "" || lookup(attrs, parentIDKeys...) != "" ||
		childRole.MatchString(lookup(attrs, "role", "github.copilot.initiator", "initiator")) ||
		childName.MatchString(record.Name)
}

func (c *capture) explicitLink(record, holder *evidenceRecord) outcome {
	attrs := ownAttrs(record)
	parentKey, parent := pair(attrs, parentIDKeys...)
	childKey, child := pair(attrs, childIDKeys...)
	_, ownKey, own := c.conversation(holder)
	if child != "" && parent == "" {
		parent = own
	}
	if parent != "" && child == "" {
		child = own
	}
	if parent == "" || child == "" || parent == child {
		return outcome{}
	}
	key := childKey
	if key == "" {
		key = parentKey
	}
	keys := []string{childKey, parentKey}
	if childKey == "" || parentKey == "" {
		keys = append(keys, ownKey)
	}
	if record != holder {
		for i, name := range keys[:2] {
			if name != "" {
				keys[i] = eventKey(record, name)
			}
		}
	}
	return pass(holder, key+" connects the sub-agent to the work that started it", keys...)
}

func spawnedID(record *evidenceRecord) (string, string) {
	for _, key := range append([]string{"metadata"}, callOutputKeys...) {
		object := objectMap(parseStructured(ownAttrs(record)[key]))
		if id := firstText(object, "agent_id", "agentId", "thread_id", "subagent_id", "session_id"); id != "" {
			return key, id
		}
	}
	return "", ""
}

func (c *capture) subAgentContext() (map[string]bool, map[string]bool) {
	parentTurns := map[string]bool{}
	known := map[string]bool{}
	c.each(func(record *evidenceRecord) {
		if id := conversationID(*record); id != "" {
			known[id] = true
		}
		if id := ownAttrs(record)["agent_id"]; id != "" {
			known[id] = true
		}
		if !isChild(record) && (isModel(record) || isTool(record)) {
			if key, value := pair(record.Attrs, turnKeys...); value != "" {
				parentTurns[key+"="+value] = true
			}
		}
	})
	return parentTurns, known
}

func (c *capture) nested(record *evidenceRecord) outcome {
	if !isModel(record) && !isAgent(record) && !isChild(record) {
		return outcome{}
	}
	ancestors := c.ancestors(record)
	at := slices.IndexFunc(ancestors, func(a *evidenceRecord) bool { return isSpawn(a) || (isAgent(a) && isAgent(record)) })
	if at < 0 {
		return outcome{}
	}
	up := fieldParentID
	if record.Kind == kindLog {
		up = fieldSpanID
	}
	o := pass(record, label(record)+" from the sub-agent is nested under the work that started it", "agent_id", "gen_ai.agent.name", up)
	for _, parent := range ancestors[:at+1] {
		name, _ := pair(ownAttrs(parent), toolKeys...)
		o = o.also(parent, name, fieldSpanID, fieldParentID)
	}
	return o
}

func evaluateSubAgent(c *capture) outcome {
	var linked outcome
	var orphan, spawn *evidenceRecord
	parentTurns, known := c.subAgentContext()
	keep := func(o outcome) {
		if linked.verdict == "" {
			linked = o
		}
	}
	c.each(func(record *evidenceRecord) {
		keep(c.explicitLink(record, record))
		for i := range record.Events {
			keep(c.explicitLink(&record.Events[i], record))
		}
		if isSpawn(record) {
			if spawn == nil && !failed(record) {
				spawn = record
			}
			if key, id := spawnedID(record); id != "" && id != conversationID(*record) && known[id] {
				keep(pass(record, "the delegating tool call records the identifier of the sub-agent it started", key))
			}
			return
		}
		if o := c.nested(record); o.verdict != "" {
			keep(o)
			return
		}
		if !isChild(record) {
			return
		}
		if key, value := pair(record.Attrs, turnKeys...); value != "" && parentTurns[key+"="+value] {
			keep(pass(record, "the sub-agent record shares "+key+" with the work that started it", key))
			return
		}
		if orphan == nil {
			orphan = record
		}
	})
	switch {
	case linked.verdict != "":
		return linked
	case orphan != nil && c.controlled():
		return fail(orphan, "sub-agent work is recorded, but nothing connects it to the work that started it")
	case c.controlled():
		return fail(spawn, "a sub-agent ran, but telemetry has no identifiable record of its work")
	case orphan != nil || spawn != nil:
		return skip("possible sub-agent work was found without a link; confirming that needs a controlled capture with its meta.json")
	}
	return skip("no sub-agent work was found in this capture")
}

func evaluateCommand(c *capture) outcome {
	if !c.controlled() {
		return scoreResolved(c.records)
	}
	verdict, observed, record := traceResolved(c.records)
	o := outcome{verdict: verdict, observed: observed, record: record, focus: resolvedValue}
	if record == nil {
		return o
	}
	o.keys = commandFields(record)
	if verdict == VerdictPass {
		id := callKey(record)
		c.each(func(other *evidenceRecord) {
			if other != record && id != "" && callKey(other) == id {
				if keys := commandFields(other); len(keys) > 0 {
					o = o.also(other, keys...)
				}
			}
		})
		return o
	}
	o = o.lacks(attrToolCallResult)
	c.each(func(other *evidenceRecord) {
		if o.note != "" || !isModel(other) {
			return
		}
		for _, key := range slices.Sorted(maps.Keys(ownAttrs(other))) {
			if strings.Contains(ownAttrs(other)[key], resolvedValue) {
				o.note = "The value does appear in " + safeName(key) + " on a later model request (" + label(other) + "). This check reads only the tool call record, because that copy depends on prompt logging and on another request being sent."
				return
			}
		}
	})
	return o
}

func commandFields(record *evidenceRecord) []string {
	var keys []string
	for _, key := range slices.Concat(originalCommandKeys, resolvedCommandKeys, argumentKeys, callOutputKeys) {
		value := ownAttrs(record)[key]
		if strings.Contains(value, resolvedVariable) || strings.Contains(value, resolvedValue) {
			keys = append(keys, key)
		}
	}
	for i := range record.Events {
		for _, key := range eventOutputKeys {
			if strings.Contains(record.Events[i].Attrs[key], resolvedValue) {
				keys = append(keys, eventKey(&record.Events[i], key))
			}
		}
	}
	return keys
}
