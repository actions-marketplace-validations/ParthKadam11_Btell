package matrix

// ChecksVersion identifies the rule set that produced a report.
const ChecksVersion = "5"

// Check identifiers.
const (
	CheckApprovalGatedNoDecision     = "approval-gated-no-decision"
	CheckDenialReasonMislabelled     = "denial-reason-mislabelled"
	CheckDeniedActionNotRecorded     = "denied-action-not-recorded"
	CheckDeniedAsExecuted            = "denied-as-executed"
	CheckResolvedCommand             = "resolved-command-not-template"
	CheckCachedUsageMiscounted       = "cached-tokens-miscounted"
	CheckCostSourceUnmarked          = "cost-source-unmarked"
	CheckUsageDoubleCounted          = "token-usage-double-counted"
	CheckConversationBoundaryMissing = "conversation-boundary-missing"
	CheckInvisibleRetries            = "invisible-retries"
	CheckSubAgentUnlinked            = "sub-agent-unlinked"
)

// Scenarios recorded by scripts/capture.py.
const (
	ScenarioDenial   = "policy-denial"
	ScenarioResolved = "resolved-command"
	ScenarioCache    = "cache-token-usage"
	ScenarioRetry    = "retry-fail-success"
	ScenarioSubAgent = "sub-agent"
)

const needsDenial = "needs a capture with a denied tool call"

type checkSpec struct {
	id       string
	scenario string
	expected string
	fix      string
	needs    string
	evaluate func(*capture) outcome
}

var catalog = []checkSpec{
	{
		CheckApprovalGatedNoDecision, ScenarioDenial,
		"a structured field on the denied tool call that records the denial",
		"record the denial in a structured field on the tool call, such as decision=deny, so it is visible without content capture",
		needsDenial, evaluateDecision,
	},
	{
		CheckDenialReasonMislabelled, ScenarioDenial,
		"the denial names who decided, and that source matches the configured rule",
		"record the source of each decision, such as policy, config, or user",
		needsDenial, evaluateSource,
	},
	{
		CheckDeniedActionNotRecorded, ScenarioDenial,
		"a telemetry record that identifies the denied tool call",
		"emit a tool call record with the tool name even when the call is denied",
		needsDenial, evaluateRecorded,
	},
	{
		CheckDeniedAsExecuted, ScenarioDenial,
		"the denied tool call is marked as denied or unsuccessful",
		"mark denied tool calls as denied or unsuccessful in every record and counter",
		needsDenial, evaluateNotExecuted,
	},
	{
		CheckResolvedCommand, ScenarioResolved,
		"the value of the variable used in the command can be recovered from the tool call record",
		"keep the original command and add the tool output or an expanded command with secrets redacted",
		"needs a capture with a command that uses an environment variable", evaluateCommand,
	},
	{
		CheckCachedUsageMiscounted, ScenarioCache,
		"cached tokens match what the model reported, and gen_ai.usage.input_tokens includes them",
		"report cached tokens in gen_ai.usage.cache_read.input_tokens and include them in gen_ai.usage.input_tokens",
		"needs a capture with cached tokens", evaluateCache,
	},
	{
		CheckCostSourceUnmarked, ScenarioCache,
		"any reported cost says where it came from or is marked as an estimate",
		"add a cost source, such as the proposed gen_ai.usage.cost.source, or mark the cost as an estimate",
		"", evaluateCost,
	},
	{
		CheckUsageDoubleCounted, ScenarioCache,
		"each kind of model-call record adds up to the tokens the model reported",
		"record token usage once per model call in each kind of record, and label totals with a distinct operation such as invoke_agent",
		"needs a capture with token usage", evaluateUsage,
	},
	{
		CheckConversationBoundaryMissing, ScenarioCache,
		"every model and tool record carries or inherits a conversation identifier",
		"put gen_ai.conversation.id on every model and tool record, or on an ancestor span",
		"needs a capture with model or tool records", evaluateConversation,
	},
	{
		CheckInvisibleRetries, ScenarioRetry,
		"telemetry shows that more than one attempt served the model call",
		"export an attempt count on the model call, or record the failed attempt next to the successful retry",
		"needs a capture where a failed model request is retried", evaluateRetry,
	},
	{
		CheckSubAgentUnlinked, ScenarioSubAgent,
		"sub-agent work can be traced back to the work that started it",
		"nest sub-agent spans under the delegating tool call, or record the parent and child identifiers together",
		"needs a capture where work is delegated to a sub-agent", evaluateSubAgent,
	},
}

func specFor(check string) checkSpec {
	for _, spec := range catalog {
		if spec.id == check {
			return spec
		}
	}
	return checkSpec{}
}

// CheckIDs lists the published checks in display order.
func CheckIDs() []string {
	ids := make([]string, 0, len(catalog))
	for _, spec := range catalog {
		ids = append(ids, spec.id)
	}
	return ids
}

// ScenarioFor returns the controlled scenario that decides a check.
func ScenarioFor(check string) string { return specFor(check).scenario }

// ExpectedLine is the condition a passing capture must show.
func ExpectedLine(check string) string { return specFor(check).expected }

// FixLine is the suggested repair for one check.
func FixLine(check string) string { return specFor(check).fix }

// Optional reports whether a controlled scenario may leave the check undecided.
// Reporting cost is optional, so a capture without cost is not scored.
func Optional(check string) bool { return check == CheckCostSourceUnmarked }
