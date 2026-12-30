import type { ProofRecord } from "./reference";
import type { MatrixRow } from "./types";

// Captured telemetry has several exporter-specific shapes.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
export type Json = any;

export type EvidenceRecord = {
  id: number;
  kind: "Span" | "Log" | "Metric";
  name: string;
  fields: Record<string, unknown>;
  time?: number;
  raw: Json;
};

export type Capture = {
  records: EvidenceRecord[];
  text: string;
  documents: Json[];
};

export type ModelRequest = {
  index: number;
  role?: string;
  status: number;
  response?: { tool?: string; args?: Record<string, unknown>; text?: string; error?: string };
  tool_results?: string[];
  usage?: { input?: number; output?: number; cache_read?: number };
};

export type TestMeta = {
  requests?: ModelRequest[];
  scenario?: string;
  endpoint?: { command?: string; command_output?: string[] };
};

const cache = new Map<string, Promise<string>>();

export function fileUrl(path: string) {
  return `${import.meta.env.BASE_URL}${path}`;
}

export function fetchText(path: string): Promise<string> {
  const existing = cache.get(path);
  if (existing) return existing;
  const promise = (async () => {
    const response = await fetch(fileUrl(path));
    if (!response.ok) throw new Error(`HTTP ${response.status}`);
    const bytes = new Uint8Array(await response.arrayBuffer());
    const encoding = bytes[0] === 0xff && bytes[1] === 0xfe ? "utf-16le"
      : bytes[0] === 0xfe && bytes[1] === 0xff ? "utf-16be" : "utf-8";
    const text = new TextDecoder(encoding).decode(bytes);
    if (/^\s*<!doctype html/i.test(text) || /^\s*<html/i.test(text)) {
      throw new Error("The capture file is unavailable.");
    }
    return text;
  })();
  cache.set(path, promise);
  promise.catch(() => cache.delete(path));
  return promise;
}

export function parseDocuments(text: string): Json[] {
  const trimmed = text.trim();
  if (!trimmed) return [];
  try {
    const value = JSON.parse(trimmed);
    return Array.isArray(value) ? value : [value];
  } catch {
    // Exporters can concatenate multiple JSON documents.
  }
  const documents: Json[] = [];
  let depth = 0;
  let start = -1;
  let quoted = false;
  let escaped = false;
  for (let i = 0; i < text.length; i++) {
    const char = text[i];
    if (start < 0) {
      if (char === "{" || char === "[") {
        start = i;
        depth = 1;
      }
      continue;
    }
    if (quoted) {
      if (escaped) escaped = false;
      else if (char === "\\") escaped = true;
      else if (char === '"') quoted = false;
      continue;
    }
    if (char === '"') quoted = true;
    else if (char === "{" || char === "[") depth++;
    else if (char === "}" || char === "]") {
      depth--;
      if (depth === 0) {
        try {
          documents.push(JSON.parse(text.slice(start, i + 1)));
        } catch {
          // Keep other readable records; the original file remains available.
        }
        start = -1;
      }
    }
  }
  return documents;
}

function decode(value: Json): unknown {
  if (!value || typeof value !== "object" || Array.isArray(value)) return value;
  if ("arrayValue" in value) return (value.arrayValue?.values ?? []).map(decode);
  if ("kvlistValue" in value) return attributes(value.kvlistValue?.values ?? []);
  for (const key of ["stringValue", "intValue", "boolValue", "doubleValue", "bytesValue"]) {
    if (key in value) return value[key];
  }
  if (Object.keys(value).length === 0) return "";
  return value;
}

export function attributes(value: Json): Record<string, unknown> {
  if (!value) return {};
  if (Array.isArray(value)) {
    return Object.fromEntries(value.map((item) => [String(item.key ?? ""), decode(item.value)]));
  }
  return typeof value === "object" ? { ...value } : {};
}

function timestamp(value: Json, nanos = false): number | undefined {
  if (value === undefined || value === null) return undefined;
  if (Array.isArray(value)) return Number(value[0]) * 1000 + Number(value[1] ?? 0) / 1e6;
  if (nanos) return Number(value) / 1e6;
  const parsed = Date.parse(String(value));
  return Number.isFinite(parsed) ? parsed : undefined;
}

export function parseCapture(text: string, telemetry: boolean): Capture {
  const documents = parseDocuments(text);
  const records: EvidenceRecord[] = [];
  if (!telemetry) return { records, text, documents };

  function add(kind: EvidenceRecord["kind"], raw: Json, resourceFields: Record<string, unknown> = {}) {
    if (!raw || typeof raw !== "object") return;
    const fields = { ...resourceFields, ...attributes(raw.resource?.attributes), ...attributes(raw.attributes) };
    const body = decode(raw.body);
    const name = String(raw.name || raw.descriptor?.name || fields["event.name"] || raw.eventName ||
      (typeof body === "string" && body) || kind);
    if (raw.spanId) fields.spanId = raw.spanId;
    if (kind === "Span") {
      if (raw.parentSpanId) fields.parentSpanId = raw.parentSpanId;
      if (raw.traceId) fields.traceId = raw.traceId;
    }
    if (Array.isArray(raw.links) && raw.links.length) {
      fields.links = raw.links.map((link: Json) => String(link?.spanId ?? "")).filter(Boolean).join(",");
    }
    if (raw.status?.code) {
      const code = raw.status.code;
      fields["status"] = code === 2 || code === "STATUS_CODE_ERROR" ? "Error"
        : code === 1 || code === "STATUS_CODE_OK" ? "OK" : String(code);
      if (raw.status.message) fields["status.message"] = raw.status.message;
    }
    if (kind === "Log" && body !== undefined && body !== "" && body !== name) fields.body = body;
    for (const [index, event] of (Array.isArray(raw.events) ? raw.events : []).entries()) {
      const eventAttrs = attributes(event.attributes);
      const eventName = event.name?.startsWith("event ") && eventAttrs["event.name"] ? eventAttrs["event.name"] : event.name;
      const prefix = `event.${eventName || index + 1}`;
      const entries = Object.entries(eventAttrs);
      if (entries.length === 0) fields[prefix] = event.name || "event";
      for (const [key, value] of entries) fields[`${prefix}.${key}`] = value;
    }
    records.push({
      id: records.length,
      kind,
      name,
      fields,
      time: timestamp(raw.startTimeUnixNano ?? raw.timeUnixNano, true) ??
        timestamp(raw.startTime ?? raw.hrTime) ??
        timestamp(fields["event.timestamp"]),
      raw,
    });
  }

  function addMetric(metric: Json, resourceFields: Record<string, unknown> = {}) {
    const container = metric.sum ?? metric.gauge ?? metric.histogram ?? metric.exponentialHistogram ?? metric;
    const points = container?.dataPoints ?? [];
    if (!points.length) {
      add("Metric", metric, resourceFields);
      return;
    }
    for (const point of points) {
      const fields = { ...resourceFields, ...attributes(point.attributes) };
      const value = point.asInt ?? point.asDouble ?? point.value;
      if (value !== undefined) {
        if (value && typeof value === "object") {
          if (value.sum !== undefined) fields.sum = value.sum;
          if (value.count !== undefined) fields.count = value.count;
        } else fields.value = value;
      } else {
        if (point.sum !== undefined) fields.sum = point.sum;
        if (point.count !== undefined) fields.count = point.count;
      }
      if (metric.unit) fields.unit = metric.unit;
      records.push({
        id: records.length,
        kind: "Metric",
        name: String(metric.name || metric.descriptor?.name || "Metric"),
        fields,
        time: timestamp(point.timeUnixNano, true) ?? timestamp(point.endTime),
        raw: { name: metric.name || metric.descriptor?.name, unit: metric.unit, dataPoint: point },
      });
    }
  }

  for (const doc of documents) {
    if (!doc || typeof doc !== "object") continue;
    for (const resource of doc.resourceSpans ?? []) {
      const resourceFields = attributes(resource.resource?.attributes);
      for (const scope of resource.scopeSpans ?? []) {
        for (const span of scope.spans ?? []) add("Span", span, resourceFields);
      }
    }
    for (const resource of doc.resourceLogs ?? []) {
      const resourceFields = attributes(resource.resource?.attributes);
      for (const scope of resource.scopeLogs ?? []) {
        for (const log of scope.logRecords ?? []) add("Log", log, resourceFields);
      }
    }
    for (const resource of doc.resourceMetrics ?? []) {
      const resourceFields = attributes(resource.resource?.attributes);
      for (const scope of resource.scopeMetrics ?? []) {
        for (const metric of scope.metrics ?? []) addMetric(metric, resourceFields);
      }
    }
    if (!doc.resourceSpans && !doc.resourceLogs && !doc.resourceMetrics && (doc.name || doc.descriptor)) {
      if (doc.type === "metric" || doc.dataPoints || doc.descriptor) addMetric(doc);
      else add(doc.type === "log" || (!doc.spanId && doc.type !== "span") ? "Log" : "Span", doc);
    }
  }
  records.sort((a, b) => {
    if (a.time === undefined && b.time === undefined) return a.id - b.id;
    if (a.time === undefined) return 1;
    if (b.time === undefined) return -1;
    return a.time - b.time;
  });
  return { records, text, documents };
}

export const requirements: Record<string, string> = {
  "approval-gated-no-decision": "A dedicated field, such as a decision or error type, that says the action was denied.",
  "cached-tokens-miscounted": "Cached-token counts that match what the model reported. Standard gen_ai input counts must include cached tokens.",
  "conversation-boundary-missing": "One conversation or session identifier on every model and tool record, or on a parent span.",
  "cost-source-unmarked": "If the agent reports cost, a field or name that says where the value came from or that it is an estimate. Reporting cost is optional.",
  "denial-reason-mislabelled": "A field or error message showing that a configured rule denied the action.",
  "denied-action-not-recorded": "A record that names the tool the agent was prevented from using.",
  "denied-as-executed": "The denied action is marked as denied or unsuccessful, and nothing reports it as successful.",
  "invisible-retries": "A failed attempt linked to the successful retry, or a count showing more than one attempt.",
  "resolved-command-not-template": "Enough context on the tool record to recover the value of a variable used in the command.",
  "sub-agent-unlinked": "A link between delegated work and the work that started it.",
  "token-usage-double-counted": "Token totals that match what the model reported, counted separately for each type of record.",
};

const fieldPatterns: Record<string, RegExp> = {
  "approval-gated-no-decision": /decision|permission|^tool_name$|^function_name$|gen_ai\.tool\.name$|error[._]type$|^success$|^outcome$/i,
  "cached-tokens-miscounted": /cach|input.*token|token.*input|token[._]type|^type$|^sum$|^value$/i,
  "conversation-boundary-missing": /conversation|session[._]id$|thread_id$/i,
  "cost-source-unmarked": /cost|price|estimate/i,
  "denial-reason-mislabelled": /decision|^source$|denial|denied|policy|permission|^output$|^error$|error[._](type|message)$|exception\.message$|status\.message$/i,
  "denied-action-not-recorded": /^tool_name$|^function_name$|gen_ai\.tool\.name$|decision|permission|denial|denied|^success$|error[._]type$/i,
  "denied-as-executed": /decision|permission|denied|^success$|^outcome$|error[._]type$|^status$/i,
  "invisible-retries": /attempt|retry|retries|status_code|status\.code|^status$|^success$|^error$|error\.type$|error\.message$/i,
  "resolved-command-not-template": /command|arguments|function_args|tool_input|tool[._]parameters|^output$|\.output$|tool\.call\.result|^tool_name$|^function_name$|gen_ai\.tool\.name$/i,
  "sub-agent-unlinked": /sub.?agent|child|parent|root_thread|spawn|agent\.name|agent_name|agent_id|conversation\.id|^spanId$|^tool_name$|gen_ai\.tool\.name$/i,
  "token-usage-double-counted": /token|^type$|^sum$|^value$/i,
};

const excluded = /system_instructions|request_text|response_text|tool\.definitions|tool\.description|session\.timing|^auth\.|^user\.id$|^host\.|^os\.|^process\.|installation|organization|decision_model|max_tokens/i;

export function formatValue(value: unknown): string {
  if (value === null || value === undefined) return "null";
  if (typeof value === "string") return value;
  if (typeof value === "object" && !Array.isArray(value) && Object.keys(value).length === 0) return "{}";
  return JSON.stringify(value);
}

function isEmpty(value: unknown) {
  return value === undefined || value === null || value === "" ||
    (typeof value === "object" && Object.keys(value as object).length === 0);
}

export function relevantFields(record: EvidenceRecord, check: string): [string, unknown][] {
  const pattern = fieldPatterns[check];
  if (!pattern) return [];
  return Object.entries(record.fields).filter(([key]) => pattern.test(key) && !excluded.test(key));
}

// Related records are the ones the evaluator used, followed by other records with similar fields.
export function selectEvidence(records: EvidenceRecord[], row: MatrixRow, proof: ProofRecord[] = []) {
  const chosen: EvidenceRecord[] = [];
  const add = (record: EvidenceRecord) => { if (!chosen.includes(record)) chosen.push(record); };
  for (const item of proof) {
    const matches = records.filter((record) => record.kind === item.kind && record.name === item.name &&
      (!item.span_id || record.fields.spanId === item.span_id));
    const exact = matches.filter((record) => item.fields.every((field) => field.missing ||
      !(field.name in record.fields) || formatValue(record.fields[field.name]) === formatValue(field.value)));
    (exact.length ? exact.slice(0, 1) : matches.slice(0, 1)).forEach(add);
  }
  if (!proof.length && row.evidence?.span_name) {
    records.filter((record) => record.name === row.evidence?.span_name &&
      (!row.evidence.span_id || record.fields.spanId === row.evidence.span_id)).slice(0, 1).forEach(add);
  }
  const kinds = new Set(chosen.map((record) => `${record.kind}:${record.name}`));
  const similar = records
    .filter((record) => kinds.has(`${record.kind}:${record.name}`) || (record.kind !== "Metric" && !/session\.timing|startup/.test(record.name)))
    .map((record) => ({
      record,
      score: relevantFields(record, row.check).filter(([key, value]) => !isEmpty(value) && !/^(spanId|parentSpanId|type|sum|value)$/.test(key)).length,
    }))
    .filter((item) => item.score > 0 && (kinds.size === 0 ? row.check !== "cost-source-unmarked" : kinds.has(`${item.record.kind}:${item.record.name}`) || item.score > 1))
    .sort((a, b) => b.score - a.score || a.record.id - b.record.id);
  similar.slice(0, 20).forEach((item) => add(item.record));
  return chosen;
}

export function sentence(text: string) {
  const trimmed = text.trim();
  if (!trimmed) return "";
  const body = /^[a-z0-9_]+[._=]/.test(trimmed) ? trimmed : trimmed.charAt(0).toUpperCase() + trimmed.slice(1);
  return /[.!?]$/.test(body) ? body : `${body}.`;
}

export function finding(row: MatrixRow): string {
  return sentence(row.evidence?.observed || row.reason || "") || "No finding was recorded.";
}
