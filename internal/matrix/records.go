package matrix

import (
	"regexp"
	"strconv"
	"strings"
)

const (
	attrOperation         = "gen_ai.operation.name"
	attrGenAIConversation = "gen_ai.conversation.id"
	attrToolName          = "gen_ai.tool.name"
	attrToolCallArguments = "gen_ai.tool.call.arguments"
	attrUsageIn           = "gen_ai.usage.input_tokens"
	attrUsageOut          = "gen_ai.usage.output_tokens"
	attrUsageCache        = "gen_ai.usage.cache_read.input_tokens"
	attrDecision          = "decision"
	attrSuccess           = "success"
	attrErrorKind         = "error_type"
	attrErrorType         = "error.type"
	attrCommand           = "command"
	attrFullCommand       = "full_command"
	attrResolvedCommand   = "resolved_command"
	attrArguments         = "arguments"
	attrFunctionArgs      = "function_args"
	valueFalse            = "false"
	valueTrue             = "true"
	resolvedValue         = "btell_resolved_7f3a"
	resolvedVariable      = "BTELL_RESOLVED_VALUE"
)

var (
	conversationKeys = []string{
		attrGenAIConversation, "conversation.id", "conversation_id", "coding_agent.session.id",
		"session.id", "session_id", "github.copilot.session.id", "thread_id",
	}
	turnKeys = []string{
		"prompt.id", "prompt_id", "turn.id", "turn_id", "interaction.id", "interaction_id",
		"github.copilot.interaction_id", "gen_ai.prompt.name",
	}
	toolKeys     = []string{attrToolName, "tool_name", "tool.name", "function_name", "tool"}
	decisionKeys = []string{
		attrDecision, "tool.decision", "tool_decision", "approval.decision", "approval_decision",
		"permission.decision", "permission_decision", "gen_ai.tool.decision", "gen_ai.tool.call.decision",
		"gen_ai.tool.decision.outcome", "gen_ai.tool.call.decision.outcome",
		"github.copilot.permission.result", "permission.result", "approval",
	}
	errorTypeKeys = []string{attrErrorType, attrErrorKind, "error.code", "error_code", "github.copilot.error_code"}
	statusKeys    = []string{"http.response.status_code", "http.status_code", "status_code"}

	modelOps = wordSet("chat generate_content text_completion embeddings completion generate llm_call")
	agentOps = wordSet("invoke_agent invoke_workflow create_agent agent_call")
	toolOps  = wordSet("execute_tool tool_call")

	modelName = regexp.MustCompile(`(?i)(^|[._ ])(api[._]?(request|response|error)|llm[._]?(request|call|error)|model[._](request|call)|inference)($|[._ ])`)
)

func toolName(record *evidenceRecord) string { return lookup(ownAttrs(record), toolKeys...) }

func conversationID(record evidenceRecord) string { return lookup(record.Attrs, conversationKeys...) }

func hasUsage(record *evidenceRecord) bool {
	return lookup(ownAttrs(record), inputKeys...) != "" || lookup(ownAttrs(record), outputKeys...) != ""
}

func isAgent(record *evidenceRecord) bool {
	if record.Kind == kindMetric {
		return false
	}
	op := ownAttrs(record)[attrOperation]
	return agentOps[op] || (op == "" && record.Kind == kindSpan && (record.Name == "invoke_agent" || strings.HasPrefix(record.Name, "invoke_agent ")))
}

func isTool(record *evidenceRecord) bool {
	if record.Kind == kindMetric {
		return false
	}
	op := ownAttrs(record)[attrOperation]
	if op != "" {
		return toolOps[op]
	}
	return toolName(record) != "" && !hasUsage(record)
}

func isModel(record *evidenceRecord) bool {
	if record.Kind == kindMetric {
		return false
	}
	if op := ownAttrs(record)[attrOperation]; op != "" {
		return modelOps[op]
	}
	return hasUsage(record) || modelName.MatchString(record.Name)
}

func isErrorStatus(status string) bool {
	return status == "2" || status == "STATUS_CODE_ERROR" || strings.EqualFold(status, "error")
}

func isOKStatus(status string) bool {
	return status == "1" || status == "STATUS_CODE_OK" || strings.EqualFold(status, "ok")
}

func httpStatus(record *evidenceRecord) int {
	status, _ := strconv.Atoi(lookup(ownAttrs(record), statusKeys...))
	return status
}

func failed(record *evidenceRecord) bool {
	attrs := ownAttrs(record)
	if isErrorStatus(record.Status) || attrs[attrSuccess] == valueFalse || httpStatus(record) >= httpClientError {
		return true
	}
	if lookup(attrs, errorTypeKeys...) != "" {
		return true
	}
	switch strings.ToLower(lookup(attrs, "outcome", "status")) {
	case "failed", "failure", "error":
		return true
	}
	return strings.HasSuffix(strings.ToLower(record.Name), "error") && attrs[attrSuccess] != valueTrue
}

// succeeded reports an explicit claim of success.
func succeeded(record *evidenceRecord) bool {
	attrs := ownAttrs(record)
	if failed(record) {
		return false
	}
	if attrs[attrSuccess] == valueTrue || isOKStatus(record.Status) {
		return true
	}
	switch strings.ToLower(lookup(attrs, "outcome", "status")) {
	case "success", "succeeded", "ok", "completed":
		return true
	}
	return false
}

func pair(attrs map[string]string, keys ...string) (string, string) {
	for _, key := range keys {
		if value := attrs[key]; value != "" {
			return key, value
		}
	}
	return "", ""
}

func quote(key, value string) string { return key + "=" + shortAttr(safeName(value)) }
