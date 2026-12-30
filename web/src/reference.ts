import type { MatrixRow } from "./types";

export type ProofField = { name: string; value?: unknown; missing?: boolean };
export type ProofRecord = { kind: string; name: string; span_id?: string; fields: ProofField[]; count?: number };
export type Detail = {
  finding: string;
  rule: string;
  records: ProofRecord[];
  comparison: { label: string; telemetry: string; other: string; source: string }[];
  supporting: { title: string; path: string; fields: ProofField[] }[];
  notes: string[];
  conditions: {
    scenario: string;
    model: string;
    mode: string;
    os: string;
    os_source: string;
    captured_at: string;
    date_source: string;
    settings: Record<string, string>;
    settings_source: string;
    script: string;
  };
  usage: string;
  query: string;
};
export type Snapshot = {
  id: string;
  row: MatrixRow;
  files: Record<string, string>;
  detail?: Detail;
};
export type Reference = {
  current: Record<string, { id: string; detail: Detail }>;
  history: Snapshot[];
};

export const keyOf = (row: Pick<MatrixRow, "agent" | "check">) => `${row.agent}/${row.check}`;

export function snapshotDetail(ref: Reference | null, snapshot: Snapshot | undefined): Detail | undefined {
  if (!ref || !snapshot) return undefined;
  return snapshot.detail ?? (ref.current[keyOf(snapshot.row)]?.id === snapshot.id
    ? ref.current[keyOf(snapshot.row)].detail : undefined);
}

export function dateLabel(value: string) {
  if (!value) return "Not recorded";
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? "Not recorded" :
    date.toLocaleDateString("en-GB", { day: "numeric", month: "short", year: "numeric", timeZone: "UTC" });
}

export const priorities: Record<string, string> = {
  "approval-gated-no-decision": "Security",
  "denial-reason-mislabelled": "Security",
  "denied-action-not-recorded": "Security",
  "denied-as-executed": "Security",
  "resolved-command-not-template": "Security",
  "cached-tokens-miscounted": "Usage",
  "cost-source-unmarked": "Usage",
  "token-usage-double-counted": "Usage",
  "conversation-boundary-missing": "Monitoring",
  "invisible-retries": "Monitoring",
  "sub-agent-unlinked": "Monitoring",
};

export const presets: Record<string, { label: string; checks: string[] }> = {
  security: {
    label: "Security audit",
    checks: ["approval-gated-no-decision", "denial-reason-mislabelled", "denied-action-not-recorded", "denied-as-executed"],
  },
  usage: {
    label: "Usage and cost",
    checks: ["cached-tokens-miscounted", "cost-source-unmarked", "token-usage-double-counted"],
  },
  monitoring: {
    label: "Monitoring",
    checks: ["conversation-boundary-missing", "invisible-retries", "sub-agent-unlinked"],
  },
};

export function fieldSummary(detail: Detail | undefined) {
  if (!detail) return [];
  const groups = new Map<string, { kind: string; name: string; fields: string[] }>();
  for (const record of detail.records) {
    const key = `${record.kind}:${record.name}`;
    const group = groups.get(key) ?? { kind: record.kind, name: record.name, fields: [] };
    for (const field of record.fields) {
      const name = field.missing ? `${field.name} (missing)` : field.name;
      if (field.missing && group.fields.includes(field.name)) continue;
      if (!field.missing) {
        const missingIndex = group.fields.indexOf(`${field.name} (missing)`);
        if (missingIndex >= 0) group.fields.splice(missingIndex, 1);
      }
      if (!group.fields.includes(name)) group.fields.push(name);
    }
    groups.set(key, group);
  }
  return [...groups.values()];
}

const normalized: Record<string, string> = {
  "approval-gated-no-decision": "btell.permission.decision",
  "denial-reason-mislabelled": "btell.permission.denial_source",
  "denied-action-not-recorded": "btell.permission.recorded",
  "denied-as-executed": "btell.tool.outcome",
  "conversation-boundary-missing": "btell.conversation.id",
  "cost-source-unmarked": "btell.cost",
  "token-usage-double-counted": "btell.tokens",
  "cached-tokens-miscounted": "btell.cache_tokens",
  "invisible-retries": "btell.request.correlation",
  "resolved-command-not-template": "btell.command",
  "sub-agent-unlinked": "btell.parent",
};

export function collectorConfig(row: MatrixRow, detail: Detail): string {
  const statements: Record<string, string[]> = { traces: [], logs: [] };
  const seen = new Set<string>();
  for (const record of detail.records) {
    const pipeline = record.kind === "Span" ? "traces" : record.kind === "Log" ? "logs" : "";
    if (!pipeline) continue;
    for (const field of record.fields) {
      if (field.missing || field.name.startsWith("event.") || field.name.startsWith("status")) continue;
      let target = normalized[row.check] ?? "btell.value";
      if (row.check === "token-usage-double-counted" || row.check === "cached-tokens-miscounted") {
        const name = field.name.toLowerCase();
        if (name.includes("cach")) target = name.includes("write") || name.includes("creation")
          ? "btell.tokens.cache_write" : "btell.tokens.cache_read";
        else if (name.includes("input")) target = "btell.tokens.input";
        else if (name.includes("output")) target = "btell.tokens.output";
        else continue;
      }
      let source = `attributes[${JSON.stringify(field.name)}]`;
      if (["spanId", "parentSpanId", "traceId"].includes(field.name)) {
        source = { spanId: "span_id", parentSpanId: "parent_span_id", traceId: "trace_id" }[field.name]!;
      }
      const conditions = [
        record.kind === "Log" ? `attributes["event.name"] == ${JSON.stringify(record.name)}` : `name == ${JSON.stringify(record.name)}`,
        `${source} != nil`,
      ];
      if (record.name === "codex.sse_event" && field.name.includes("token")) conditions.push('attributes["event.kind"] == "response.completed"');
      // Preserve every source field when a check uses several related attributes.
      if (!["token-usage-double-counted", "cached-tokens-miscounted"].includes(row.check)) {
        const suffix = field.name.replace(/[^a-zA-Z0-9]+/g, "_");
        target = `${target}.${suffix}`;
      }
      const statement = `set(attributes[${JSON.stringify(target)}], ${source}) where ${conditions.join(" and ")}`;
      const unique = pipeline + statement;
      if (!seen.has(unique)) {
        seen.add(unique);
        statements[pipeline].push(statement);
      }
    }
  }
  const pipelines = Object.entries(statements).filter(([, values]) => values.length);
  if (!pipelines.length) return "";
  const lines = [
    "# Requires OpenTelemetry Collector Contrib.",
    "receivers:",
    "  otlp:",
    "    protocols:",
    "      http:",
    "        endpoint: localhost:4318",
    "processors:",
    "  transform:",
    "    error_mode: ignore",
  ];
  for (const [pipeline, values] of pipelines) {
    lines.push(`    ${pipeline === "traces" ? "trace_statements" : "log_statements"}:`,
      `      - context: ${pipeline === "traces" ? "span" : "log"}`,
      "        statements:");
    for (const value of values) lines.push(`          - ${JSON.stringify(value)}`);
  }
  lines.push("exporters:", "  debug:", "    verbosity: basic", "service:", "  pipelines:");
  for (const [pipeline] of pipelines) {
    lines.push(`    ${pipeline}:`, "      receivers: [otlp]", "      processors: [transform]", "      exporters: [debug]");
  }
  return lines.join("\n") + "\n";
}

export function downloadText(name: string, content: string, type = "text/plain") {
  const url = URL.createObjectURL(new Blob([content], { type }));
  const link = document.createElement("a");
  link.href = url;
  link.download = name;
  document.body.appendChild(link);
  link.click();
  link.remove();
  window.setTimeout(() => URL.revokeObjectURL(url), 0);
}
