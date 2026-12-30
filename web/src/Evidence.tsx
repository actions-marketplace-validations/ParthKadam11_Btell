import { useEffect, useMemo, useState } from "react";
import { ArrowUpRight, ChevronDown } from "lucide-react";
import {
  fetchText, fileUrl, formatValue, parseCapture, relevantFields, selectEvidence,
} from "./capture";
import type { Capture, EvidenceRecord, TestMeta } from "./capture";
import type { ProofRecord } from "./reference";
import type { MatrixRow } from "./types";
import { Button, TextInput } from "./ui";

function Value({ value }: { value: unknown }) {
  const [expanded, setExpanded] = useState(false);
  const text = formatValue(value);
  if (value === "" || value === null || value === undefined ||
    (typeof value === "object" && Object.keys(value as object).length === 0)) {
    return <span className="empty-value">Empty</span>;
  }
  const long = text.length > 360;
  return (
    <span className="field-value" dir="ltr">
      {long && !expanded ? `${text.slice(0, 360)}…` : text}
      {long && (
        <button type="button" className="text-button value-toggle" onClick={() => setExpanded(!expanded)}>
          {expanded ? "Show less" : "Show full value"}
        </button>
      )}
    </span>
  );
}

function Fields({ fields }: { fields: [string, unknown][] }) {
  return (
    <dl className="evidence-fields">
      {fields.map(([key, value], index) => (
        <div key={`${index}-${key}`}>
          <dt dir="ltr">{key}</dt>
          <dd><Value value={value} /></dd>
        </div>
      ))}
    </dl>
  );
}

function RecordItem({ record, row, all, start, showAll }: {
  record: EvidenceRecord;
  row: MatrixRow;
  all: EvidenceRecord[];
  start?: number;
  showAll: boolean;
}) {
  const [expanded, setExpanded] = useState(false);
  const relevant = relevantFields(record, row.check);
  const fallback = Object.entries(record.fields)
    .filter(([key, value]) => !/^(user\.|host\.|os\.|process\.|auth\.|terminal\.)|session\.timing|system_instructions|definitions/.test(key) &&
      value !== "" && value !== null)
    .slice(0, 4);
  const shown = relevant.length ? relevant : fallback;

  let parent: string | undefined;
  if (row.check === "sub-agent-unlinked" && record.fields.parentSpanId) {
    parent = all.find((item) => item.kind === "Span" && item.fields.spanId === record.fields.parentSpanId)?.name;
  }

  return (
    <li className="evidence-record">
      <div className="record-heading">
        <code dir="ltr">{record.name}</code>
        <span className="record-meta numeric">
          {record.kind}
          {record.time !== undefined && start !== undefined && record.time >= start
            ? ` · +${Math.round(record.time - start).toLocaleString("en-US")} ms`
            : ""}
        </span>
      </div>
      {parent && <p className="record-parent">Parent: <code>{parent}</code></p>}
      {expanded ? (
        <>
          <Fields fields={Object.entries(record.fields)} />
          <details className="record-json">
            <summary>Original JSON</summary>
            <pre dir="ltr">{JSON.stringify(record.raw, null, 2)}</pre>
          </details>
        </>
      ) : shown.length > 0 ? <Fields fields={showAll ? shown.slice(0, 4) : shown.slice(0, 7)} /> : null}
      <button type="button" className="record-toggle" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
        {expanded ? "Show fewer fields" : `All fields (${Object.keys(record.fields).length})`}
        <ChevronDown size={14} aria-hidden="true" className={expanded ? "rotated" : undefined} />
      </button>
    </li>
  );
}

function TestObservations({ meta }: { meta: TestMeta }) {
  const requests = meta.requests ?? [];
  const endpoint = meta.endpoint;
  const scenario = meta.scenario;
  const output = endpoint?.command_output ?? [];

  return (
    <section className="test-observations">
      <h3>What the local model saw</h3>
      {scenario === "resolved-command" ? (
        <dl className="observation-list">
          {endpoint?.command && (
            <div><dt>Command</dt><dd><code dir="ltr">{endpoint.command}</code></dd></div>
          )}
          <div>
            <dt>Output returned</dt>
            <dd>{output.length ? <code dir="ltr">{output.join(", ")}</code> : "None"}</dd>
          </div>
        </dl>
      ) : (
        <ol className="request-list">
          {requests.map((request) => {
            const response = request.response ?? {};
            return (
              <li key={request.index}>
                <span className="request-index numeric">{request.index}</span>
                <div>
                  <div className="request-heading">
                    <strong className={request.status >= 400 ? "request-error" : undefined}>HTTP {request.status}</strong>
                    {request.role && requests.some((item) => item.role !== request.role) && <span>{request.role === "child" ? "Sub-agent" : request.role === "parent" ? "Parent agent" : "Other request"}</span>}
                  </div>
                  <p>
                    {response.error ? response.error
                      : response.tool ? <>Called <code>{response.tool}</code></>
                      : response.text ? <code>{response.text}</code> : null}
                  </p>
                  {scenario === "policy-denial" && request.tool_results?.[0] && (
                    <p className="muted">Tool result: <Value value={request.tool_results[0]} /></p>
                  )}
                  {request.usage && (scenario === "cache-token-usage" || scenario === "retry-fail-success") && (
                    <p className="muted numeric">
                      {request.usage.input ?? 0} input tokens · {request.usage.cache_read ?? 0} cached · {request.usage.output ?? 0} output
                    </p>
                  )}
                </div>
              </li>
            );
          })}
        </ol>
      )}
    </section>
  );
}

export function supportingPath(row: MatrixRow) {
  return row.capture?.endsWith("/otlp.json") ? row.capture.replace(/otlp\.json$/, "meta.json") : "";
}

export function Evidence({ row, files, proof }: { row: MatrixRow; files?: Record<string, string>; proof?: ProofRecord[] }) {
  const [capture, setCapture] = useState<Capture | null>(null);
  const [meta, setMeta] = useState<TestMeta | null>(null);
  const [error, setError] = useState(false);
  const [metaError, setMetaError] = useState(false);
  const [attempt, setAttempt] = useState(0);
  const [mode, setMode] = useState<"relevant" | "all">("relevant");
  const [query, setQuery] = useState("");
  const [limit, setLimit] = useState(5);
  const original = row.capture ?? "";
  const path = files?.[original] ?? original;
  const originalSupporting = supportingPath(row);
  const supporting = files?.[originalSupporting] ?? originalSupporting;

  useEffect(() => {
    let cancelled = false;
    setError(false);
    setMetaError(false);
    if (path) {
      fetchText(path).then((text) => {
        if (!cancelled) setCapture(parseCapture(text, true));
      }).catch(() => { if (!cancelled) setError(true); });
    }
    if (supporting) {
      fetchText(supporting).then((text) => {
        const parsed = JSON.parse(text) as TestMeta;
        if (!cancelled) setMeta(parsed);
      }).catch(() => { if (!cancelled) setMetaError(true); });
    }
    return () => { cancelled = true; };
  }, [path, supporting, attempt]);

  const relevant = useMemo(() => capture ? selectEvidence(capture.records, row, proof) : [], [capture, row, proof]);
  const start = useMemo(() => {
    const times = (capture?.records ?? []).flatMap((record) => record.time === undefined ? [] : [record.time]);
    return times.length ? Math.min(...times) : undefined;
  }, [capture]);

  const visible = useMemo(() => {
    if (!capture) return [];
    const source = mode === "relevant" ? relevant : capture.records;
    const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean);
    if (!terms.length) return source;
    return source.filter((record) => {
      const text = `${record.name} ${Object.entries(record.fields).map(([key, value]) => `${key}=${formatValue(value)}`).join(" ")}`.toLowerCase();
      return terms.every((term) => text.includes(term));
    });
  }, [capture, mode, query, relevant]);

  if (!path) return <section className="evidence-section"><h3>Evidence</h3><p>No capture is available.</p></section>;

  return (
    <section className="evidence-section" aria-label="Captured evidence">
      {supporting && meta && <TestObservations meta={meta} />}
      {metaError && (
        <div className="evidence-error" role="alert">
          <p>Couldn’t load the separate record of what happened during the test. Try again.</p>
          <Button size="small" onClick={() => setAttempt((n) => n + 1)}>Try again</Button>
        </div>
      )}

      <details className="all-evidence">
      <summary>Browse all recorded data</summary>
      <div className="evidence-section nested-evidence">
      <div className="evidence-heading">
        <h3>Captured telemetry</h3>
        {capture && (
          <div className="segmented" role="group" aria-label="Evidence records">
            <button type="button" aria-pressed={mode === "relevant"} onClick={() => { setMode("relevant"); setLimit(5); setQuery(""); }}>
              Related <span className="numeric">{relevant.length}</span>
            </button>
            <button type="button" aria-pressed={mode === "all"} onClick={() => { setMode("all"); setLimit(8); }}>
              All <span className="numeric">{capture.records.length}</span>
            </button>
          </div>
        )}
      </div>

      {error ? (
        <div className="evidence-error" role="alert">
          <p>Couldn’t load the capture. Check your connection and try again.</p>
          <Button size="small" onClick={() => setAttempt((n) => n + 1)}>Try again</Button>
        </div>
      ) : !capture ? (
        <div className="evidence-loading" role="status">Loading capture…</div>
      ) : (
        <>
          {mode === "all" && (
            <div className="evidence-search">
              <label className="sr-only" htmlFor="evidence-search">Search captured telemetry</label>
              <TextInput id="evidence-search" type="search" placeholder="Search telemetry" value={query}
                onChange={(event) => { setQuery(event.target.value); setLimit(8); }} />
            </div>
          )}
          {visible.length > 0 ? (
            <ul className="evidence-records">
              {visible.slice(0, limit).map((record) => (
                <RecordItem key={record.id} record={record} row={row} all={capture.records} start={start} showAll={mode === "all"} />
              ))}
            </ul>
          ) : (
            <div className="evidence-empty">
              <p>{query ? "No matching telemetry." : capture.records.length ? "No related records found." : "The capture is empty."}</p>
              {mode === "relevant" && capture.records.length > 0 && (
                <Button size="small" onClick={() => setMode("all")}>Show all telemetry</Button>
              )}
            </div>
          )}
          {visible.length > limit && (
            <Button className="show-more" onClick={() => setLimit((n) => n + 10)}>
              Show more ({visible.length - limit} remaining)
            </Button>
          )}
        </>
      )}

      </div>
      </details>

      <div className="evidence-sources">
        <a href={fileUrl(path)} target="_blank" rel="noreferrer">
          Open original test data<ArrowUpRight size={14} aria-hidden="true" /><span className="sr-only"> (opens in a new tab)</span>
        </a>
        {supporting && (
          <a href={fileUrl(supporting)} target="_blank" rel="noreferrer">
            Open separate test record<ArrowUpRight size={14} aria-hidden="true" /><span className="sr-only"> (opens in a new tab)</span>
          </a>
        )}
      </div>
    </section>
  );
}
