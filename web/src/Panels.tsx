import { useMemo, useState } from "react";
import type { ReactNode } from "react";
import { Dialog } from "@base-ui/react/dialog";
import { ArrowUpRight, Download, X } from "lucide-react";
import { formatValue, parseCapture } from "./capture";
import type { Capture } from "./capture";
import { agentName, checkTitle } from "./guide";
import {
  collectorConfig, dateLabel, downloadText, fieldSummary, keyOf, presets, priorities, snapshotDetail,
} from "./reference";
import type { Reference } from "./reference";
import { categories, VerdictBadge } from "./shared";
import type { MatrixRow } from "./types";
import { Button, CheckBox, SelectField, TextInput } from "./ui";

export type Panel = "mandatory" | "fields" | "history" | "coverage" | null;

const titles: Record<Exclude<Panel, null>, string> = {
  mandatory: "Choose required checks",
  fields: "Compare recorded fields",
  history: "Test history",
  coverage: "Supported agents",
};

type Props = {
  panel: Panel;
  onClose: () => void;
  rows: MatrixRow[];
  agents: string[];
  reference: Reference | null;
  mandatory: string[];
  setMandatory: (checks: string[]) => void;
  onOpen: (row: MatrixRow, snapshot?: string) => void;
};

export function Panels(props: Props) {
  const { panel, onClose } = props;
  return (
    <Dialog.Root open={panel !== null} onOpenChange={(open) => { if (!open) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Backdrop className="backdrop" />
        <Dialog.Viewport className="detail-viewport">
          <Dialog.Popup className={`detail-dialog panel-dialog ${panel === "mandatory" ? "panel-small" : ""}`}>
            {panel && (
              <>
                <header className="detail-header">
                  <Dialog.Title className="detail-title">{titles[panel]}</Dialog.Title>
                  <div className="detail-controls">
                    <Dialog.Close className="icon-button" aria-label="Close"><X size={19} aria-hidden="true" /></Dialog.Close>
                  </div>
                </header>
                <div className="detail-body panel-body">
                  {panel === "mandatory" && <Mandatory {...props} />}
                  {panel === "fields" && <Fields {...props} />}
                  {panel === "history" && <History {...props} />}
                  {panel === "coverage" && <Coverage {...props} />}
                </div>
              </>
            )}
          </Dialog.Popup>
        </Dialog.Viewport>
      </Dialog.Portal>
    </Dialog.Root>
  );
}

function Mandatory({ rows, mandatory, setMandatory, onClose }: Props) {
  const checks = [...new Set(rows.map((row) => row.check))];
  return (
    <>
      <p className="muted">Select the checks your team needs. Each agent's column will show how many of those checks it passed. Checks that were not scored are left out of that count.</p>
      <div className="panel-actions">
        {Object.values(presets).map((preset) => (
          <Button size="small" key={preset.label}
            onClick={() => setMandatory(preset.checks.filter((check) => checks.includes(check)))}>
            {preset.label}
          </Button>
        ))}
        <button type="button" className="text-button" onClick={() => setMandatory([])}>Clear selection</button>
      </div>
      {categories.map((category) => (
        <fieldset className="mandatory-group" key={category.title}>
          <legend>{category.title}</legend>
          {category.checks.filter((check) => checks.includes(check)).map((check) => (
            <CheckBox key={check} checked={mandatory.includes(check)} label={checkTitle(check)}
              onCheckedChange={(checked) => setMandatory(checked
                ? [...mandatory, check] : mandatory.filter((item) => item !== check))}>
              {checkTitle(check)}
            </CheckBox>
          ))}
        </fieldset>
      ))}
      {checks.some((check) => !priorities[check]) && (
        <fieldset className="mandatory-group">
          <legend>Other checks</legend>
          {checks.filter((check) => !priorities[check]).map((check) => (
            <CheckBox key={check} checked={mandatory.includes(check)} label={checkTitle(check)}
              onCheckedChange={(checked) => setMandatory(checked ? [...mandatory, check] : mandatory.filter((item) => item !== check))}>
              {checkTitle(check)}
            </CheckBox>
          ))}
        </fieldset>
      )}
      <div><Button variant="primary" onClick={onClose}>Done</Button></div>
    </>
  );
}

function Fields({ rows, agents, reference, onOpen }: Props) {
  const [query, setQuery] = useState("");
  const checks = [...new Set(rows.map((row) => row.check))];
  const visible = checks.filter((check) => {
    const content = [checkTitle(check), ...rows.filter((row) => row.check === check).flatMap((row) =>
      fieldSummary(reference?.current[keyOf(row)]?.detail).flatMap((group) => [group.name, ...group.fields]),
    )].join(" ").toLowerCase();
    return query.toLowerCase().trim().split(/\s+/).every((term) => content.includes(term));
  });

  function exportMapping() {
    const mapping = checks.map((check) => ({
      check,
      title: checkTitle(check),
      agents: Object.fromEntries(rows.filter((row) => row.check === check).map((row) => [
        row.agent,
        {
          version: row.agent_version,
          verdict: row.verdict,
          records: fieldSummary(reference?.current[keyOf(row)]?.detail),
        },
      ])),
    }));
    downloadText("btell-field-mapping.json", JSON.stringify(mapping, null, 2), "application/json");
  }

  return (
    <>
      <p className="muted">Each agent uses its own names for recorded data. Compare those names here, or select an entry to see the recorded values.</p>
      <div className="panel-actions">
        <label className="sr-only" htmlFor="mapping-search">Search recorded fields</label>
        <TextInput id="mapping-search" className="panel-input" type="search" placeholder="Search fields"
          value={query} onChange={(event) => setQuery(event.target.value)} />
        <Button onClick={exportMapping}><Download size={16} aria-hidden="true" />Export JSON</Button>
      </div>
      <div className="table-scroll">
        <table className="data-table mapping-table">
          <thead><tr><th scope="col">Check</th>{agents.map((agent) => <th scope="col" key={agent}>{agentName(agent)}</th>)}</tr></thead>
          <tbody>
            {visible.map((check) => (
              <tr key={check}>
                <th scope="row">{checkTitle(check)}</th>
                {agents.map((agent) => {
                  const row = rows.find((item) => item.agent === agent && item.check === check);
                  if (!row) return <td key={agent}>—</td>;
                  const groups = fieldSummary(reference?.current[keyOf(row)]?.detail);
                  return (
                    <td key={agent}>
                      <button type="button" className="mapping-cell" onClick={() => onOpen(row)}
                        aria-label={`${agentName(agent)}: ${checkTitle(check)}. View details`}>
                        {groups.length ? groups.map((group) => (
                          <span className="mapping-group" key={`${group.kind}:${group.name}`}>
                            <strong>{group.name}</strong>
                            {group.fields.map((field) => <code key={field}>{field}</code>)}
                          </span>
                        )) : <span className="muted">{row.check === "cost-source-unmarked" ? "No cost reported" : "No recorded fields"}</span>}
                      </button>
                    </td>
                  );
                })}
              </tr>
            ))}
          </tbody>
        </table>
      </div>
      {!visible.length && <p>No fields match your search. Try another field name or check.</p>}
    </>
  );
}

function History({ rows, agents, reference, onOpen }: Props) {
  const [agent, setAgent] = useState("all");
  const [changesOnly, setChangesOnly] = useState(false);
  const entries = useMemo(() => {
    if (!reference) return [];
    const previous = new Map<string, (typeof reference.history)[number]>();
    return reference.history.map((snapshot, index) => {
      const key = keyOf(snapshot.row);
      const before = previous.get(key);
      previous.set(key, snapshot);
      return { snapshot, before, index };
    }).reverse();
  }, [reference]);
  const visible = entries.filter(({ snapshot, before }) =>
    (agent === "all" || snapshot.row.agent === agent) && (!changesOnly || before));

  return (
    <>
      <p className="muted">These results come from saved tests. Updating this site checks the same saved data again; testing a new agent version requires a new test.</p>
      <ReleaseCheck rows={rows} agents={agents} />
      <div className="coverage-grid">
        {agents.map((agentId) => {
          const snapshots = reference?.history.filter((item) => item.row.agent === agentId) ?? [];
          const versions = [...new Set(snapshots.map((item) => item.row.agent_version).filter(Boolean))];
          const dates = rows.filter((row) => row.agent === agentId)
            .map((row) => reference?.current[keyOf(row)]?.detail.conditions.captured_at ?? "").filter(Boolean).sort();
          return (
            <div className="coverage-card" key={agentId}>
              <h3>{agentName(agentId)}</h3>
              <p>Tested versions: {versions.join(", ") || "Unknown"}</p>
              <p>Latest test: {dateLabel(dates[dates.length - 1] ?? "")}</p>
            </div>
          );
        })}
      </div>
      <div className="panel-actions">
        <SelectField
          id="history-agent"
          label="Agent"
          value={agent}
          onChange={setAgent}
          options={[{ value: "all", label: "All agents" }, ...agents.map((name) => ({ value: name, label: agentName(name) }))]}
        />
        <CheckBox checked={changesOnly} onCheckedChange={setChangesOnly} label="Updated results only">
          Updated results only
        </CheckBox>
      </div>
      {visible.length ? (
        <div className="table-scroll">
          <table className="data-table">
            <thead><tr><th scope="col">Check</th><th scope="col">Agent</th><th scope="col">Date</th><th scope="col">Result</th></tr></thead>
            <tbody>
              {visible.map(({ snapshot, before }) => {
                const detail = snapshotDetail(reference, snapshot);
                const current = rows.find((row) => keyOf(row) === keyOf(snapshot.row)) ?? snapshot.row;
                return (
                  <tr key={snapshot.id}>
                    <th scope="row"><button type="button" className="text-button" onClick={() => onOpen(current, snapshot.id)}>{checkTitle(snapshot.row.check)}</button></th>
                    <td>{agentName(snapshot.row.agent)}<br /><span className="muted">{snapshot.row.agent_version}</span></td>
                    <td>{dateLabel(detail?.conditions.captured_at ?? "")}</td>
                    <td>
                      {before && before.row.verdict !== snapshot.row.verdict && <><VerdictBadge verdict={before.row.verdict} /> → </>}
                      <VerdictBadge verdict={snapshot.row.verdict} />
                      {before && before.row.verdict === snapshot.row.verdict && <span className="small-note"> Same result</span>}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      ) : <p>There are no updated results for this selection. Clear the filter to see the initial tests.</p>}
    </>
  );
}

const packages: Record<string, string> = {
  "claude-code": "@anthropic-ai/claude-code",
  "codex-cli": "@openai/codex",
  "gemini-cli": "@google/gemini-cli",
  "copilot-cli": "@github/copilot",
};

function ReleaseCheck({ rows, agents }: { rows: MatrixRow[]; agents: string[] }) {
  const [releases, setReleases] = useState<Record<string, string> | null>(null);
  const [loading, setLoading] = useState(false);

  async function check() {
    setLoading(true);
    const entries = await Promise.all(agents.map(async (agent) => {
      try {
        const pkg = packages[agent];
        if (!pkg) return [agent, "Unknown"];
        const response = await fetch(`https://registry.npmjs.org/${pkg}/latest`);
        if (!response.ok) throw new Error(String(response.status));
        const data = await response.json() as { version?: string };
        return [agent, data.version ?? "Unknown"];
      } catch {
        return [agent, "Unavailable"];
      }
    }));
    setReleases(Object.fromEntries(entries));
    setLoading(false);
  }

  return (
    <div className="panel-section">
      <div><Button size="small" disabled={loading} onClick={() => void check()}>
        {loading ? "Checking releases…" : "Check for newer releases"}
      </Button></div>
      {releases && (
        <ul className="untested-list" aria-live="polite">
          {agents.map((agent) => {
            const tested = [...new Set(rows.filter((row) => row.agent === agent).map((row) => row.agent_version))];
            const latest = releases[agent];
            return <li key={agent}>
              <span>{agentName(agent)}</span>
              <span className="muted">{latest === "Unavailable" || latest === "Unknown" ? latest
                : tested.includes(latest) ? `${latest} · tested` : `${latest} · not tested`}</span>
            </li>;
          })}
        </ul>
      )}
    </div>
  );
}

const untested = [
  { name: "Cursor", type: "IDE and CLI" },
  { name: "GitHub Copilot in VS Code", type: "IDE" },
  { name: "OpenCode", type: "CLI" },
  { name: "Qwen Code", type: "CLI" },
  { name: "Aider", type: "CLI" },
  { name: "Cline", type: "IDE and CLI" },
];

const importPatterns: [string, RegExp][] = [
  ["Permissions", /decision|permission|approval|denial|denied|policy/i],
  ["Tools and commands", /tool|command|arguments|function_args|function_name/i],
  ["Tokens and cost", /token|usage|cost|cach/i],
  ["Conversations", /conversation|session\.id|prompt_id|turn_id|interaction/i],
  ["Errors and retries", /error|retry|retries|attempt|status/i],
  ["Sub-agents", /sub.?agent|parent|child|spawn|agent_id|agent\.name/i],
];

function Coverage({ rows, agents, reference }: Props) {
  const [capture, setCapture] = useState<Capture | null>(null);
  const [name, setName] = useState("");
  const [error, setError] = useState("");

  async function importFile(file: File | undefined) {
    if (!file) return;
    setError("");
    setCapture(null);
    setName(file.name);
    try {
      if (file.size > 20 * 1024 * 1024) throw new Error("Choose a file smaller than 20 MB.");
      const bytes = new Uint8Array(await file.arrayBuffer());
      const encoding = bytes[0] === 0xff && bytes[1] === 0xfe ? "utf-16le"
        : bytes[0] === 0xfe && bytes[1] === 0xff ? "utf-16be" : "utf-8";
      const parsed = parseCapture(new TextDecoder(encoding).decode(bytes), true);
      if (!parsed.records.length) throw new Error("No OpenTelemetry records were found. Choose an OTLP JSON or JSON Lines file.");
      setCapture(parsed);
    } catch (err) {
      setError(err instanceof Error ? err.message : "Could not read this file.");
    }
  }

  const imported = useMemo(() => {
    if (!capture) return [];
    return importPatterns.map(([label, pattern]) => {
      const fields = new Map<string, { count: number; example: unknown }>();
      for (const record of capture.records) {
        for (const [key, value] of Object.entries(record.fields)) {
          if (!pattern.test(key)) continue;
          const existing = fields.get(key);
          if (existing) existing.count++;
          else fields.set(key, { count: 1, example: value });
        }
      }
      return { label, fields: [...fields.entries()] };
    });
  }, [capture]);

  function exportCollector() {
    // Export a single collector configuration containing all current mappings.
    const traces = new Set<string>();
    const logs = new Set<string>();
    for (const row of rows) {
      const detail = reference?.current[keyOf(row)]?.detail;
      if (!detail || row.verdict !== "PASS") continue;
      const config = collectorConfig(row, detail);
      let target: Set<string> | null = null;
      for (const line of config.split("\n")) {
        if (line.includes("trace_statements:")) target = traces;
        else if (line.includes("log_statements:")) target = logs;
        else if (line.startsWith("exporters:")) target = null;
        else if (target && line.startsWith("          - ")) target.add(line);
      }
    }
    const config = [
      "# Requires OpenTelemetry Collector Contrib.",
      "receivers:", "  otlp:", "    protocols:", "      http:", "        endpoint: localhost:4318",
      "processors:", "  transform:", "    error_mode: ignore",
      "    trace_statements:", "      - context: span", "        statements:", ...traces,
      "    log_statements:", "      - context: log", "        statements:", ...logs,
      "exporters:", "  debug:", "    verbosity: basic",
      "service:", "  pipelines:",
      "    traces:", "      receivers: [otlp]", "      processors: [transform]", "      exporters: [debug]",
      "    logs:", "      receivers: [otlp]", "      processors: [transform]", "      exporters: [debug]", "",
    ].join("\n");
    downloadText("btell-collector.yaml", config, "application/yaml");
  }

  return (
    <>
      <section className="panel-section">
        <h3>Tested command-line agents</h3>
        <p>{agents.map((agent) => {
          const version = rows.find((row) => row.agent === agent)?.agent_version;
          return `${agentName(agent)} ${version ?? ""}`.trim();
        }).join(" · ")}</p>
        <p className="muted">This example collector configuration copies fields from these agents to a shared set of btell.* names. Check it against your own data before relying on it.</p>
        <div><Button size="small" onClick={exportCollector}>
          <Download size={15} aria-hidden="true" />Download collector configuration
        </Button></div>
      </section>
      <section className="panel-section">
        <h3>Limits of these tests</h3>
        <ul className="limits-list">
          <li>Each result describes one agent version, one operating system, and one set of settings.</li>
          <li>A local model returned scripted responses. Agents used their custom-endpoint or bring-your-own-key mode, which can behave differently from a signed-in account.</li>
          <li>Runs were non-interactive, so approvals given by a person are not covered.</li>
          <li>Detailed telemetry and content capture were turned on. Default settings usually record less.</li>
          <li>Most checks are based on gaps described in an open AAIF working group proposal. The exact pass rules are Btell's own, and the OpenTelemetry GenAI conventions are still in development.</li>
        </ul>
        <a className="inline-link" href="https://github.com/ParthKadam11/Btell#limitations" target="_blank" rel="noreferrer">
          Read the full limitations<ArrowUpRight size={14} aria-hidden="true" />
        </a>
      </section>
      <section className="panel-section">
        <h3>Agents not yet tested</h3>
        <ul className="untested-list">
          {untested.map((item) => <li key={item.name}><span>{item.name}</span><span className="muted">{item.type}</span></li>)}
        </ul>
        <a className="inline-link" href="https://github.com/ParthKadam11/Btell/issues/new?title=Request%20agent%20coverage" target="_blank" rel="noreferrer">
          Request another agent<ArrowUpRight size={14} aria-hidden="true" />
        </a>
      </section>
      <section className="panel-section">
        <h3>Inspect your own telemetry</h3>
        <p className="muted">Drop an OpenTelemetry file on the <a href={import.meta.env.BASE_URL}>home page</a>. The file stays in your browser while Btell runs its checks on it. You can also list the fields in a file here.</p>
        <label className="file-input">
          <span className="sr-only">OpenTelemetry file</span>
          <input type="file" accept=".json,.jsonl,.ndjson,.txt,application/json" onChange={(event) => {
            void importFile(event.target.files?.[0]);
            event.target.value = "";
          }} />
        </label>
        {error && <p className="evidence-error" role="alert">{error}</p>}
        {capture && (
          <>
            <p role="status">{name}: {capture.records.length} records</p>
            {imported.map((group) => (
              <details className="reproduce imported-group" key={group.label}>
                <summary>{group.label} ({group.fields.length})</summary>
                {group.fields.length ? (
                  <dl className="evidence-fields">
                    {group.fields.map(([key, value]) => {
                      const text = formatValue(value.example);
                      return <div key={key}><dt dir="ltr">{key}</dt><dd dir="ltr">{text.length > 240 ? `${text.slice(0, 240)}…` : text}</dd></div>;
                    })}
                  </dl>
                ) : <p className="small-note">No matching fields.</p>}
              </details>
            ))}
            <details className="reproduce imported-group">
              <summary>All fields ({new Set(capture.records.flatMap((record) => Object.keys(record.fields))).size})</summary>
              <AllFields values={[...new Set(capture.records.flatMap((record) => Object.keys(record.fields)))].sort()} />
            </details>
          </>
        )}
      </section>
    </>
  );
}

function AllFields({ values }: { values: string[] }): ReactNode {
  return <ul className="all-fields">{values.map((value) => <li key={value}><code>{value}</code></li>)}</ul>;
}
