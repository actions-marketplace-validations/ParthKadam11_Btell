// Package matrix contains core domain types for the agent telemetry matrix.
package matrix

// Verdict is the explicit state of a checked matrix row.
type Verdict string

const (
	// VerdictPass means the captured behavior satisfies the check.
	VerdictPass Verdict = "PASS"
	// VerdictFail means the captured behavior does not satisfy the check.
	VerdictFail Verdict = "FAIL"
	// VerdictNotEvaluated means the agent/row was not testable or has an unresolved prerequisite.
	VerdictNotEvaluated Verdict = "NOT-EVALUATED"
	// VerdictCaptureFailed means the capture contained no usable signal and cannot become PASS or FAIL.
	VerdictCaptureFailed Verdict = "capture-failed"
)
