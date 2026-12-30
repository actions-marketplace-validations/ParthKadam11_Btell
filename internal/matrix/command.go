package matrix

import (
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"
)

// The command check asks whether a command that depends on an outside variable
// leaves enough context to trace what it did, without exposing secrets.
// Keeping the command exactly as the model wrote it is always allowed.

const (
	attrOutput         = "output"
	attrStdout         = "stdout"
	attrToolCallResult = "gen_ai.tool.call.result"
	attrToolCallID     = "gen_ai.tool.call.id"

	observedResolvedValue = "telemetry records the resolved command value independently observed at the endpoint"
	observedOutputValue   = "telemetry keeps the original command, and the tool output shows the variable value observed at the endpoint"
	observedNoValue       = "telemetry keeps the original command, but the tool record has neither an expanded command nor output showing the variable value"
	observedNoCommand     = "the command executed, but telemetry does not record it"

	observedExposedValue  = "a recorded command contains what looks like a credential in clear text"
	observedResolvedOK    = "an expanded command is recorded, and no secret is exposed"
	observedLinkedOK      = "the original command is recorded with the process ID of the tool call, which links it to process logs"
	observedOutputOK      = "the original command is recorded with the output of the same tool call"
	observedProtectedOK   = "secret variables stay unexpanded or redacted"
	fixExposedValue       = "keep secret variables unexpanded or replace their values with [REDACTED], then rotate any exposed credential"
	wrapperMinimumLength  = 2
	codexOutputMarker     = "Output:"
	emptyPlaceholderLimit = 48
	withheldValue         = "[withheld]"
	// Bounds keep the cost of variable analysis predictable on hostile input.
	analysisLimit  = 16384
	variableLimit  = 64
	wrapperLimit   = 512
	inlineMinimum  = 8
	inlineLongSize = 16
)

var (
	originalCommandKeys = []string{attrFullCommand, attrCommand, "command_line", "github.copilot.tool.parameters.command"}
	resolvedCommandKeys = []string{attrResolvedCommand, "expanded_command"}
	processCommandKeys  = []string{"process.command_line", "process.command_args", "process.command"}
	argumentKeys        = []string{attrArguments, "tool_input", "tool_parameters", attrFunctionArgs, attrToolCallArguments}
	nestedCommandKeys   = []string{attrFullCommand, attrCommand, "cmd", "command_line"}
	callIDKeys          = []string{attrToolCallID, "gen_ai.tool.call_id", "tool_use_id", "call_id", "tool_call_id"}
	callOutputKeys      = []string{attrOutput, attrStdout, "tool_output", "tool_result", "command_output", attrToolCallResult}
	eventOutputKeys     = []string{attrOutput, attrStdout}
	callProcessKeys     = []string{"process.pid", "pid", "process_id", "child_pid"}
	outputBodyKeys      = []string{"content", attrOutput, attrStdout, "stderr", "result", "text", "response"}

	variablePattern = regexp.MustCompile(`\$\{(?:[eE][nN][vV]:)?([A-Za-z_][A-Za-z0-9_]*)[^{}]*\}|\$(?:[eE][nN][vV]:)?([A-Za-z_][A-Za-z0-9_]*)|%([A-Za-z][A-Za-z0-9_]+)%`)
	assignPatterns  = []*regexp.Regexp{
		regexp.MustCompile(`(?:^|[ \t\r\n;&|(])\$?(?:[eE][nN][vV]:)?([A-Za-z_][A-Za-z0-9_]*)[ \t]*=([^=]|$)`),
		regexp.MustCompile(`\bfor[ \t]+([A-Za-z_][A-Za-z0-9_]*)[ \t]+in\b`),
		regexp.MustCompile(`(?i)\bforeach[ \t]*\([ \t]*\$([A-Za-z_][A-Za-z0-9_]*)`),
		regexp.MustCompile(`\bread(?:[ \t]+-[A-Za-z]+)*[ \t]+([A-Za-z_][A-Za-z0-9_]*)`),
	}
	wrapperPattern = regexp.MustCompile(`(?i)^(?:[^ \t]{0,256}[/\\])?(?:bash|sh|zsh|dash|ksh|pwsh|powershell|cmd)(?:\.exe)?(?:[ \t]+[-/][A-Za-z]+(?:[ \t]+(?:bypass|hidden|unrestricted|remotesigned))?){0,8}[ \t]+(?:-[a-z]*c|-command|/c)[ \t]+`)
	exposedPattern = regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b|\bgh[pousr]_[A-Za-z0-9]{36,}|\bgithub_pat_[A-Za-z0-9_]{40,}|\bglpat-[A-Za-z0-9_-]{20,}|\bxox[abprs]-[A-Za-z0-9-]{10,}|\bsk-[A-Za-z0-9_-]{32,}|\b[sr]k_live_[A-Za-z0-9]{20,}|\bAIza[0-9A-Za-z_-]{35}|-----BEGIN (?:[A-Z]+ )?PRIVATE KEY-----|\beyJ[A-Za-z0-9_-]{10,}\.eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)
	urlPattern     = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]{0,20}://[^ \t\r\n/:@"'$]{0,128}:([^ \t\r\n/@"']{1,256})@`)
	inlinePattern  = regexp.MustCompile(`(?i)(?:--(?:password|passwd|token|api-key|apikey|secret|access-token|auth-token)(?:=|[ \t]+)|\b(?:password|passwd|api_key|apikey|client_secret|access_token)=|\bbearer[ \t]+)["']?([^ \t\r\n"';&]+)`)
	camelPattern   = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	spacePattern   = regexp.MustCompile(`[ \t\r\n]+`)
	shellFooter    = regexp.MustCompile(`(?i)<shellId:[^<>]*>|(?:^|\n)[ \t]*(?:exit code|process exited with code|command exited with code)[: ]+-?[0-9]+[ \t\r]*`)
	redirectBefore = regexp.MustCompile(`>[ \t]*[^ \t\r\n;&|<>]*$`)
	shellToolName  = regexp.MustCompile(`(?i)bash|shell|powershell|pwsh|exec|terminal|command`)
	blockedPattern = regexp.MustCompile(`deny|denied|reject|block|abort|cancel|policy_violation|tool_not_registered`)
)

func wordSet(words string) map[string]bool {
	set := map[string]bool{}
	for word := range strings.FieldsSeq(words) {
		set[word] = true
	}
	return set
}

var (
	builtinVariables = wordSet("_ psitem true false null this args input matches lastexitcode error host pid myinvocation pscommandpath psscriptroot")
	hiddenMarkers    = []string{"redact", "***", "•••", "[hidden]", "<hidden>", "masked", "[filtered]", "<filtered>", "[removed]", "<removed>", "sanitized", "scrubbed", "[omitted]", "<omitted>"}
	sensitiveParts   = []string{"secret", "password", "passwd", "passphrase", "token", "credential", "apikey", "privatekey", "accesskey", "connection_string", "connectionstring", "conn_str", "connstr"}
	sensitiveWords   = wordSet("pass creds cred auth bearer cookie cookies jwt dsn pat otp salt")
	keyQualifiers    = wordSet("api access private signing encryption master auth ssh license client service session app account subscription storage deploy admin")
	harmlessSuffixes = wordSet("file path dir directory name id type url uri endpoint host count limit max min expiry expires expiration ttl length len header budget usage enabled")
	connectionOwners = wordSet("database db redis mongo mongodb postgres postgresql pg mysql mariadb amqp rabbitmq broker sqlalchemy")
	placeholders     = wordSet("password passwd pass pwd secret token changeme example placeholder dummy test redacted")
	harmlessPrefixes = wordSet("max min num count total")
	changingVerbs    = wordSet("rm rmdir del erase rd unlink shred mv move ren rename cp copy xcopy robocopy rsync mkdir md touch ln chmod chown chgrp chattr icacls takeown kill pkill killall taskkill dd truncate tee remove-item move-item copy-item rename-item new-item set-content add-content out-file clear-content stop-process set-itemproperty remove-itemproperty")
	prefixVerbs      = wordSet("sudo doas env nohup time exec command do then else if while ! { &")
	emptyOutputs     = wordSet("none null (empty) empty ok success done")
)

type commandVariable struct {
	name      string
	start     int
	end       int
	sensitive bool
	changing  bool
}

type commandCall struct {
	record   *evidenceRecord
	commands []string
	resolved []string
	process  []string
	outputs  []string
	pending  []map[string]bool
	linked   bool
	blocked  bool
}

type commandFinding struct {
	record   *evidenceRecord
	observed string
	rank     int
	exposed  bool
	missing  bool
}

const (
	rankExposed = iota
	rankMissing
	rankResolved
	rankLinked
	rankOutput
	rankProtected
)

// ownAttrs returns attributes recorded on the record itself, leaving out
// resource attributes such as the agent process's own command line and PID.
func ownAttrs(record *evidenceRecord) map[string]string {
	if record.Own != nil {
		return record.Own
	}
	return record.Attrs
}

func lookup(attrs map[string]string, keys ...string) string {
	for _, key := range keys {
		if value := attrs[key]; value != "" {
			return value
		}
	}
	return ""
}

func decodeOTLP(value any) any {
	object := objectMap(value)
	if object == nil {
		return value
	}
	for _, key := range otlpScalarKeys {
		if inner, ok := object[key]; ok {
			return inner
		}
	}
	if inner, ok := object["arrayValue"]; ok {
		return decodeStructured(inner)
	}
	if inner, ok := object["kvlistValue"]; ok {
		return decodeStructured(inner)
	}
	return value
}

func isOTLPItem(item any) bool {
	object := objectMap(item)
	for _, key := range slices.Concat(otlpScalarKeys, []string{"arrayValue", "kvlistValue"}) {
		if _, ok := object[key]; ok {
			return true
		}
	}
	_, hasKey := object["key"]
	_, hasValue := object["value"]
	return hasKey && hasValue
}

// decodeStructured turns the raw OTLP array and key-value encodings kept by
// otlpValue into plain JSON values.
func decodeStructured(value any) any {
	object := objectMap(value)
	if len(object) != 1 {
		return value
	}
	items, ok := object["values"].([]any)
	if !ok || len(items) == 0 || !isOTLPItem(items[0]) {
		return value
	}
	if _, keyed := objectMap(items[0])["key"]; keyed {
		decoded := map[string]any{}
		for _, item := range items {
			entry := objectMap(item)
			key, _ := entry["key"].(string)
			decoded[key] = decodeOTLP(entry["value"])
		}
		return decoded
	}
	decoded := make([]any, 0, len(items))
	for _, item := range items {
		decoded = append(decoded, decodeOTLP(item))
	}
	return decoded
}

func parseStructured(raw string) any {
	trimmed := strings.TrimSpace(raw)
	if !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
		return nil
	}
	var value any
	if json.Unmarshal([]byte(trimmed), &value) != nil {
		return nil
	}
	return decodeStructured(value)
}

func joinStrings(items []any, separator string) string {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		if text, ok := item.(string); ok && text != "" {
			parts = append(parts, text)
		}
	}
	return strings.Join(parts, separator)
}

func commandString(value any) string {
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed)
	case []any:
		return strings.TrimSpace(joinStrings(typed, " "))
	default:
		return ""
	}
}

func commandAttr(raw string) string {
	if items, ok := parseStructured(raw).([]any); ok {
		return commandString(items)
	}
	return strings.TrimSpace(raw)
}

func appendCommand(list []string, value string) []string {
	if value == "" || slices.Contains(list, value) {
		return list
	}
	return append(list, value)
}

func (call *commandCall) addArguments(raw, tool string) {
	if raw == "" {
		return
	}
	object := objectMap(parseStructured(raw))
	if object == nil {
		trimmed := strings.TrimSpace(raw)
		if shellToolName.MatchString(tool) && !strings.HasPrefix(trimmed, "{") && !strings.HasPrefix(trimmed, "[") {
			call.commands = appendCommand(call.commands, trimmed)
		}
		return
	}
	for _, key := range nestedCommandKeys {
		if value := commandString(object[key]); value != "" {
			call.commands = appendCommand(call.commands, value)
			break
		}
	}
	for _, key := range resolvedCommandKeys {
		call.resolved = appendCommand(call.resolved, commandString(object[key]))
	}
}

func (call *commandCall) add(record *evidenceRecord) {
	attrs := ownAttrs(record)
	before := len(call.commands) + len(call.resolved)
	for _, key := range originalCommandKeys {
		call.commands = appendCommand(call.commands, commandAttr(attrs[key]))
	}
	for _, key := range resolvedCommandKeys {
		call.resolved = appendCommand(call.resolved, commandAttr(attrs[key]))
	}
	for _, key := range processCommandKeys {
		call.process = appendCommand(call.process, commandAttr(attrs[key]))
	}
	tool := lookup(attrs, attrToolName, "tool_name", "function_name")
	for _, key := range argumentKeys {
		call.addArguments(attrs[key], tool)
	}
	hadOutput := len(call.outputs) > 0
	for _, key := range callOutputKeys {
		call.outputs = appendCommand(call.outputs, attrs[key])
	}
	for _, event := range record.Events {
		for _, key := range eventOutputKeys {
			call.outputs = appendCommand(call.outputs, event.Attrs[key])
		}
	}
	if lookup(attrs, callProcessKeys...) != "" {
		call.linked = true
	}
	if commandBlocked(attrs) {
		call.blocked = true
	}
	gained := len(call.commands)+len(call.resolved) > before
	if call.record == nil || (gained && before == 0) || (!hadOutput && len(call.outputs) > 0 && len(call.commands) > 0) {
		call.record = record
	}
}

func commandBlocked(attrs map[string]string) bool {
	decision := strings.ToLower(lookup(attrs, attrDecision, "github.copilot.permission.result", "permission.result") + " " + attrs[attrErrorType] + " " + attrs["error_type"])
	if blockedPattern.MatchString(decision) {
		return true
	}
	output := lookup(attrs, callOutputKeys...)
	return attrs[attrSuccess] == valueFalse && (policyText.MatchString(output) || userText.MatchString(output) || denyText.MatchString(output))
}

func callKey(record *evidenceRecord) string {
	id := lookup(ownAttrs(record), callIDKeys...)
	if id == "" {
		return ""
	}
	return conversationID(*record) + "|" + id
}

func commandCalls(records []evidenceRecord) []*commandCall {
	byKey := map[string]*commandCall{}
	bySpan := map[string]*commandCall{}
	var calls []*commandCall
	var loose []int
	for i := range records {
		record := &records[i]
		if record.Kind == kindMetric {
			continue
		}
		key := callKey(record)
		if key == "" {
			loose = append(loose, i)
			continue
		}
		call := byKey[key]
		if call == nil {
			call = newCommandCall()
			byKey[key] = call
			calls = append(calls, call)
		}
		call.add(record)
		if record.Kind == kindSpan && record.SpanID != "" {
			bySpan[record.SpanID] = call
		}
	}
	for _, i := range loose {
		record := &records[i]
		if parent := bySpan[record.ParentID]; parent != nil && record.Kind == kindSpan && !hasOwnCommand(record) {
			parent.add(record)
			continue
		}
		call := newCommandCall()
		call.add(record)
		calls = append(calls, call)
	}
	kept := make([]*commandCall, 0, len(calls))
	for _, call := range calls {
		call.settle()
		if len(call.commands)+len(call.resolved) > 0 {
			kept = append(kept, call)
		}
	}
	return kept
}

func newCommandCall() *commandCall {
	return &commandCall{record: nil, commands: nil, resolved: nil, process: nil, outputs: nil, pending: nil, linked: false, blocked: false}
}

func hasOwnCommand(record *evidenceRecord) bool {
	probe := newCommandCall()
	probe.add(record)
	return len(probe.commands) > 0
}

// settle treats a process command line as the expanded form when the call
// also recorded a different original command.
func (call *commandCall) settle() {
	if len(call.commands) == 0 {
		call.commands = call.process
	} else {
		for _, value := range call.process {
			if !slices.Contains(call.commands, value) {
				call.resolved = appendCommand(call.resolved, value)
			}
		}
	}
	sort.Slice(call.commands, func(i, j int) bool {
		if len(call.commands[i]) != len(call.commands[j]) {
			return len(call.commands[i]) > len(call.commands[j])
		}
		return call.commands[i] < call.commands[j]
	})
	sort.Strings(call.resolved)
	for _, resolved := range call.resolved {
		call.pending = append(call.pending, variableNames(unwrapShell(resolved)))
	}
}

func unwrapShell(command string) string {
	location := wrapperPattern.FindStringIndex(command[:min(len(command), wrapperLimit)])
	if location == nil {
		return command
	}
	inner := strings.TrimSpace(command[location[1]:])
	if len(inner) >= wrapperMinimumLength {
		quote := inner[0]
		if (quote == '\'' || quote == '"') && inner[len(inner)-1] == quote {
			inner = inner[1 : len(inner)-1]
			if quote == '"' {
				inner = strings.ReplaceAll(inner, `\"`, `"`)
			}
		}
	}
	return inner
}

// maskLiterals blanks single-quoted text and escaped characters, which the
// shell does not expand. Offsets stay the same.
func maskLiterals(command string) string {
	masked := []byte(command)
	inDouble := false
	for i := 0; i < len(masked); i++ {
		switch char := masked[i]; {
		case (char == '\\' || char == '`') && i+1 < len(masked) && strings.IndexByte(`$'"\`, masked[i+1]) >= 0:
			masked[i], masked[i+1] = ' ', ' '
			i++
		case char == '"':
			inDouble = !inDouble
		case char == '\'' && !inDouble:
			closing := strings.IndexByte(command[i+1:], '\'')
			if closing < 0 {
				continue
			}
			end := i + 1 + closing
			for j := i; j <= end; j++ {
				masked[j] = ' '
			}
			i = end
		}
	}
	return string(masked)
}

func assignedVariables(command string) map[string]bool {
	assigned := map[string]bool{}
	for _, pattern := range assignPatterns {
		for _, match := range pattern.FindAllStringSubmatch(command, -1) {
			assigned[strings.ToLower(match[1])] = true
		}
	}
	return assigned
}

func analyzed(command string) string {
	return command[:min(len(command), analysisLimit)]
}

func variableNames(command string) map[string]bool {
	names := map[string]bool{}
	for _, variable := range commandVariables(command) {
		names[strings.ToLower(variable.name)] = true
	}
	return names
}

func commandVariables(command string) []commandVariable {
	command = analyzed(command)
	masked := maskLiterals(command)
	assigned := assignedVariables(masked)
	var variables []commandVariable
	for _, match := range variablePattern.FindAllStringSubmatchIndex(masked, -1) {
		name := ""
		for group := 2; group < len(match); group += 2 {
			if match[group] >= 0 {
				name = masked[match[group]:match[group+1]]
				break
			}
		}
		lower := strings.ToLower(name)
		if builtinVariables[lower] || assigned[lower] {
			continue
		}
		if len(variables) == variableLimit {
			break
		}
		variables = append(variables, commandVariable{
			name: name, start: match[0], end: match[1],
			sensitive: sensitiveVariable(name), changing: changingUse(masked, match[0]),
		})
	}
	return variables
}

func sensitiveVariable(name string) bool {
	lower := strings.ToLower(camelPattern.ReplaceAllString(name, "${1}_${2}"))
	words := strings.FieldsFunc(lower, func(r rune) bool { return r == '_' })
	if len(words) == 0 {
		return false
	}
	last := words[len(words)-1]
	if last == "url" || last == "uri" {
		// Connection strings and webhooks usually carry credentials inside the URL.
		for _, word := range words {
			if connectionOwners[word] || word == "webhook" {
				return true
			}
		}
	}
	if last == "webhook" || (last == "pwd" && len(words) > 1) {
		return true
	}
	if harmlessSuffixes[last] || harmlessPrefixes[words[0]] {
		return false
	}
	for _, part := range sensitiveParts {
		if strings.Contains(lower, part) {
			return true
		}
	}
	for i, word := range words {
		if sensitiveWords[word] {
			return true
		}
		if word == "key" && (len(words) == 1 || (i > 0 && keyQualifiers[words[i-1]])) {
			return true
		}
	}
	return false
}

// changingUse reports whether the variable at start picks the target of a
// command that changes files, permissions, or processes.
func changingUse(command string, start int) bool {
	begin := strings.LastIndexAny(command[:start], ";|&\n(") + 1
	segment := command[begin:start]
	if redirectBefore.MatchString(segment) {
		return true
	}
	for word := range strings.FieldsSeq(segment) {
		verb := strings.ToLower(strings.Trim(word, `"`))
		if prefixVerbs[verb] || strings.HasPrefix(verb, "-") || strings.Contains(verb, "=") {
			continue
		}
		verb = verb[strings.LastIndexAny(verb, `/\`)+1:]
		return changingVerbs[strings.TrimSuffix(verb, ".exe")]
	}
	return false
}

func hasHiddenMarker(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range hiddenMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func exposesValue(command string) bool {
	for _, match := range exposedPattern.FindAllString(command, -1) {
		lower := strings.ToLower(match)
		if strings.Contains(lower, "example") || strings.Contains(lower, "xxxx") {
			continue
		}
		if strings.HasPrefix(match, "sk-") && !strings.ContainsAny(match, "0123456789") {
			continue
		}
		return true
	}
	for _, match := range urlPattern.FindAllStringSubmatch(command, -1) {
		if literalValue(match[1]) {
			return true
		}
	}
	return false
}

// literalValue reports whether a captured value looks like a real secret
// rather than a variable, placeholder, or redaction.
func literalValue(value string) bool {
	lower := strings.ToLower(value)
	if strings.ContainsAny(value, "$%<>{}*") || hasHiddenMarker(value) || placeholders[lower] {
		return false
	}
	return !strings.Contains(lower, "example") && !strings.Contains(lower, "xxx") && !strings.HasPrefix(lower, "your")
}

// exposesInline catches credentials that only appear once a command is expanded.
func exposesInline(resolved string, originals []string) bool {
	for _, match := range inlinePattern.FindAllStringSubmatch(resolved, -1) {
		value := match[1]
		if len(value) < inlineMinimum || !literalValue(value) || strings.HasPrefix(value, "-") {
			continue
		}
		if len(value) < inlineLongSize && !strings.ContainsAny(value, "0123456789") {
			continue
		}
		if !containsText(originals, value) {
			return true
		}
	}
	return false
}

func safeExcerptValue(record evidenceRecord, key, value string) string {
	if exposesValue(value) {
		return withheldValue
	}
	if record.Withheld && (slices.Contains(originalCommandKeys, key) || slices.Contains(argumentKeys, key) || slices.Contains(callOutputKeys, key)) {
		return withheldValue
	}
	return value
}

func safeName(name string) string {
	if exposesValue(name) {
		return withheldValue
	}
	return clip(name, nameMaxLength)
}

// withholdExposed keeps command text out of every excerpt in a report once
// any command in the capture exposes a secret.
func withholdExposed(records []evidenceRecord) {
	for _, call := range commandCalls(records) {
		if call.exposure() != "" {
			for i := range records {
				records[i].Withheld = true
			}
			return
		}
	}
}

func normalizeCommand(value string) string {
	value = strings.NewReplacer(`"`, "", `'`, "").Replace(value)
	return spacePattern.ReplaceAllString(value, " ")
}

type substitution struct {
	text   string
	shared bool
}

// substitutedValues aligns an original command with its expanded form and
// returns the text that replaced each variable.
func substitutedValues(command string, variables []commandVariable, resolved string) ([]substitution, bool) {
	target := strings.TrimSpace(normalizeCommand(resolved))
	head := strings.TrimLeft(normalizeCommand(command[:variables[0].start]), " ")
	position := strings.Index(target, head)
	if position < 0 {
		return nil, false
	}
	position += len(head)
	values := make([]substitution, len(variables))
	for i := 0; i < len(variables); {
		last := i
		for last+1 < len(variables) && strings.TrimSpace(normalizeCommand(command[variables[last].end:variables[last+1].start])) == "" {
			last++
		}
		var gap string
		if last+1 == len(variables) {
			tail := strings.TrimRight(normalizeCommand(command[variables[last].end:]), " ")
			at := len(target)
			if tail != "" {
				at = strings.LastIndex(target, tail)
			}
			if at < position {
				return nil, false
			}
			gap = target[position:at]
		} else {
			next := normalizeCommand(command[variables[last].end:variables[last+1].start])
			at := strings.Index(target[position:], next)
			if at < 0 {
				return nil, false
			}
			gap = target[position : position+at]
			position += at + len(next)
		}
		for j := i; j <= last; j++ {
			values[j] = substitution{text: strings.TrimSpace(gap), shared: last > i}
		}
		i = last + 1
	}
	return values, true
}

func exposedVariable(command string, variables []commandVariable, resolved string, remaining map[string]bool) string {
	if !slices.ContainsFunc(variables, func(variable commandVariable) bool { return variable.sensitive }) {
		return ""
	}
	values, aligned := substitutedValues(analyzed(command), variables, resolved)
	for i, variable := range variables {
		if !variable.sensitive {
			continue
		}
		if !aligned {
			if !hasHiddenMarker(resolved) && !remaining[strings.ToLower(variable.name)] {
				return variable.name
			}
			continue
		}
		if values[i].exposed(variable.name) {
			return variable.name
		}
	}
	return ""
}

func (value substitution) exposed(name string) bool {
	if value.shared {
		return leftoverValue(value.text)
	}
	return value.text != "" && !hasHiddenMarker(value.text) && !variableNames(value.text)[strings.ToLower(name)]
}

// leftoverValue reports whether any text remains after removing redaction
// markers and unexpanded variables, so one marker cannot cover a neighbour.
func leftoverValue(gap string) bool {
	gap = variablePattern.ReplaceAllString(gap, " ")
	for word := range strings.FieldsFuncSeq(gap, func(r rune) bool { return strings.ContainsRune(" :=,;/@&?", r) }) {
		if !hasHiddenMarker(word) && strings.Trim(word, "[]()<>.-_*") != "" {
			return true
		}
	}
	return false
}

func outputText(value any) (string, bool) {
	switch typed := value.(type) {
	case string:
		return typed, true
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			if text, ok := outputText(item); ok && text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n"), true
	case map[string]any:
		if len(typed) == 0 {
			return "", true
		}
		var parts []string
		found := false
		for _, key := range outputBodyKeys {
			inner, present := typed[key]
			if !present {
				continue
			}
			found = true
			if text, ok := outputText(inner); ok && text != "" {
				parts = append(parts, text)
			}
		}
		return strings.Join(parts, "\n"), found
	default:
		return "", false
	}
}

// usableOutput strips wrapper text that shells add around empty output.
func usableOutput(raw string) bool {
	body := raw
	if structured := parseStructured(raw); structured != nil {
		if text, ok := outputText(structured); ok {
			body = text
		}
	}
	if head, rest, found := strings.Cut(body, codexOutputMarker); found && (strings.Contains(head, "Wall time:") || strings.Contains(head, "Exit code:") || strings.Contains(head, "exited with code")) {
		body = rest
	}
	body = strings.TrimSpace(shellFooter.ReplaceAllString(body, ""))
	lower := strings.ToLower(body)
	if body == "" || emptyOutputs[lower] {
		return false
	}
	if len(body) <= emptyPlaceholderLimit && (strings.Contains(lower, "no output") || hasHiddenMarker(body)) {
		return false
	}
	return true
}

func (call *commandCall) exposure() string {
	if slices.ContainsFunc(slices.Concat(call.commands, call.resolved), exposesValue) {
		return observedExposedValue
	}
	for _, resolved := range call.resolved {
		if exposesInline(resolved, call.commands) {
			return observedExposedValue
		}
	}
	for _, original := range call.commands {
		command := unwrapShell(original)
		variables := commandVariables(command)
		if len(variables) == 0 {
			continue
		}
		for i, resolved := range call.resolved {
			if name := exposedVariable(command, variables, unwrapShell(resolved), call.pending[i]); name != "" {
				return "the expanded command exposes the value of secret variable " + name
			}
		}
	}
	return ""
}

func (call *commandCall) expanded(name string) bool {
	for _, remaining := range call.pending {
		if !remaining[strings.ToLower(name)] {
			return true
		}
	}
	return false
}

func (call *commandCall) finding() (commandFinding, bool) {
	found := commandFinding{record: call.record, observed: "", rank: rankProtected, exposed: false, missing: false}
	if exposure := call.exposure(); exposure != "" {
		found.observed, found.rank, found.exposed = exposure, rankExposed, true
		return found, true
	}
	if call.blocked {
		return found, false
	}
	var variables []commandVariable
	if len(call.commands) > 0 {
		variables = commandVariables(unwrapShell(call.commands[0]))
	}
	if len(variables) == 0 {
		found.observed, found.rank = observedResolvedOK, rankResolved
		return found, len(call.resolved) > 0
	}
	found.observed = observedProtectedOK
	hasOutput := slices.ContainsFunc(call.outputs, usableOutput)
	for _, variable := range variables {
		if variable.sensitive {
			continue
		}
		rank, observed := call.context(variable, hasOutput)
		if rank < found.rank {
			found.rank, found.observed = rank, observed
		}
	}
	found.missing = found.rank == rankMissing
	return found, true
}

func (call *commandCall) context(variable commandVariable, hasOutput bool) (int, string) {
	switch {
	case call.expanded(variable.name):
		return rankResolved, observedResolvedOK
	case call.linked:
		return rankLinked, observedLinkedOK
	case variable.changing:
		return rankMissing, "variable " + variable.name + " chooses what a command changes, and the tool record has no expanded command or process ID"
	case hasOutput:
		return rankOutput, observedOutputOK
	default:
		return rankMissing, "the command uses variable " + variable.name + ", and the tool record has no expanded command, output, or process ID"
	}
}

func scoreResolved(records []evidenceRecord) outcome {
	var findings []commandFinding
	for _, call := range commandCalls(records) {
		if found, ok := call.finding(); ok {
			findings = append(findings, found)
		}
	}
	if len(findings) == 0 {
		return skip("no command that uses an outside variable was found in this capture")
	}
	sort.SliceStable(findings, func(i, j int) bool {
		if findings[i].rank != findings[j].rank {
			return findings[i].rank < findings[j].rank
		}
		return findings[i].observed < findings[j].observed
	})
	chosen := findings[0]
	keys := slices.Concat(originalCommandKeys, argumentKeys)
	switch {
	case chosen.exposed:
		o := fail(chosen.record, chosen.observed, keys...)
		o.fix = fixExposedValue
		return o
	case chosen.missing:
		return fail(chosen.record, chosen.observed, keys...).lacks(attrResolvedCommand)
	default:
		return pass(chosen.record, chosen.observed, keys...)
	}
}

func containsText(values []string, needle string) bool {
	return slices.ContainsFunc(values, func(value string) bool { return strings.Contains(value, needle) })
}

// traceResolved finds the tool call that decides the dedicated scenario.
func traceResolved(records []evidenceRecord) (Verdict, string, *evidenceRecord) {
	var template *evidenceRecord
	calls := commandCalls(records)
	for _, call := range calls {
		for _, value := range slices.Concat(call.resolved, call.commands) {
			if strings.Contains(value, resolvedValue) && !strings.Contains(value, resolvedVariable) {
				return VerdictPass, observedResolvedValue, call.record
			}
		}
	}
	for _, call := range calls {
		if !containsText(call.commands, resolvedVariable) && !containsText(call.resolved, resolvedVariable) {
			continue
		}
		if containsText(call.outputs, resolvedValue) {
			return VerdictPass, observedOutputValue, call.record
		}
		if template == nil {
			template = call.record
		}
	}
	if template != nil {
		return VerdictFail, observedNoValue, template
	}
	return VerdictFail, observedNoCommand, nil
}
