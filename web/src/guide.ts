import type { MatrixRow } from "./types";

export type Guide = {
  title: string;
  impact: string;
  action: string;
};

export const guides: Record<string, Guide> = {
  "approval-gated-no-decision": {
    title: "Is a denial recorded in its own field?",
    impact: "When a denial appears only in error text, you have to match wording to find it, and that text is often dropped when content capture is off.",
    action: "Collect denied actions from the agent's hooks or policy logs.",
  },
  "cached-tokens-miscounted": {
    title: "Are cached tokens counted correctly?",
    impact: "Incorrect cached-token counts lead to inaccurate usage reports and cost estimates.",
    action: "Compare telemetry with provider usage and check whether input-token totals already include cached tokens.",
  },
  "conversation-boundary-missing": {
    title: "Can you group activity by conversation?",
    impact: "Without conversation identifiers, it is difficult to tell which actions belong to the same conversation.",
    action: "Group events by the recorded conversation or session identifier.",
  },
  "cost-source-unmarked": {
    title: "Does reported cost say where it came from?",
    impact: "Cost calculated by an agent is usually an estimate. Without a source in the telemetry, a dashboard can present it as an actual charge.",
    action: "Treat reported cost as an estimate and compare it with your provider's bill.",
  },
  "denial-reason-mislabelled": {
    title: "Can you tell who denied an action?",
    impact: "You cannot tell whether a policy or a person blocked the action.",
    action: "Correlate denied actions with the agent's permission configuration and policy logs.",
  },
  "denied-action-not-recorded": {
    title: "Are denied actions recorded?",
    impact: "Missing records of denied actions leave gaps when you review security incidents.",
    action: "Retain permission-denial events and alert when an expected denial produces no telemetry.",
  },
  "denied-as-executed": {
    title: "Can you tell denied actions from completed ones?",
    impact: "If a denied action appears to have run, an investigation may overstate what the agent did.",
    action: "Use the recorded permission decision together with tool results to determine whether an action ran.",
  },
  "invisible-retries": {
    title: "Can you see when a model request was retried?",
    impact: "Unrecorded retries can hide unreliable model requests and make slow responses harder to investigate.",
    action: "Correlate agent telemetry with model gateway or provider error logs to find failed attempts.",
  },
  "resolved-command-not-template": {
    title: "Can you trace what a command with variables did?",
    impact: "A command such as rm -rf $TARGET hides its target. Without more context on the tool record, you cannot tell what it affected.",
    action: "Keep the original command. Add an expanded copy with secrets redacted, or the process ID so you can match it to endpoint logs.",
  },
  "sub-agent-unlinked": {
    title: "Can you trace work delegated to sub-agents?",
    impact: "It is difficult to reconstruct a task when you cannot connect delegated work to the agent that started it.",
    action: "Follow parent span identifiers or recorded child identifiers to reconstruct delegated work.",
  },
  "token-usage-double-counted": {
    title: "Is each token counted only once?",
    impact: "Counting the same tokens more than once inflates usage reports and cost estimates.",
    action: "Aggregate token usage from a single level, such as individual model-request spans.",
  },
};

const agentNames: Record<string, string> = {
  "claude-code": "Claude Code",
  "codex-cli": "Codex CLI",
  "gemini-cli": "Gemini CLI",
  "copilot-cli": "GitHub Copilot CLI",
};

export function agentName(agent: string) {
  return agentNames[agent] ?? agent;
}

export function checkTitle(check: string) {
  return guides[check]?.title ?? check;
}

function csvCell(value: string) {
  const safe = /^[=+\-@\t\r]/.test(value) ? `'${value}` : value;
  return `"${safe.replaceAll('"', '""')}"`;
}

export function downloadRows(rows: MatrixRow[], format: "csv" | "json") {
  const columns = ["agent", "agent_version", "check", "verdict", "reason", "capture", "reproduce"] as const;
  const content = format === "json"
    ? JSON.stringify(rows, null, 2)
    : [
        columns.join(","),
        ...rows.map((row) => columns.map((column) => csvCell(row[column] ?? "")).join(",")),
      ].join("\r\n");
  const blob = new Blob([content], {
    type: format === "json" ? "application/json" : "text/csv;charset=utf-8",
  });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = `agent-telemetry-matrix.${format}`;
  document.body.appendChild(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 0);
}
