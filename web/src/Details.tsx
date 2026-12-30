import { useEffect, useRef, useState } from "react";
import type { RefObject } from "react";
import { Dialog } from "@base-ui/react/dialog";
import { ArrowUpRight, Check, ChevronLeft, ChevronRight, Copy, Link2, X } from "lucide-react";
import { CollectorEditor, Configuration } from "./Configuration";
import { Evidence } from "./Evidence";
import { fileUrl, finding, formatValue, requirements, sentence } from "./capture";
import { agentName, checkTitle, guides } from "./guide";
import { rowKey, VerdictBadge } from "./shared";
import { Button, CheckBox, IconButton } from "./ui";
import { collectorConfig, dateLabel, priorities, snapshotDetail } from "./reference";
import type { ProofField, Reference } from "./reference";
import type { MatrixRow } from "./types";

type Props = {
  selected: MatrixRow | null;
  rows: MatrixRow[];
  navigation: MatrixRow[];
  agents: string[];
  reference: Reference | null;
  snapshotId: string | null;
  mandatory: string[];
  onToggleMandatory: (check: string) => void;
  onSnapshot: (row: MatrixRow, id: string) => void;
  returnFocus: RefObject<HTMLElement | null>;
  onSelect: (row: MatrixRow) => void;
  onClose: () => void;
};

const scenarioLabels: Record<string, string> = {
  "retry-fail-success": "Failed request followed by a retry",
  "resolved-command": "Command containing a variable",
  "sub-agent": "Work delegated to a sub-agent",
  "cache-token-usage": "Requests using cached tokens",
  "policy-denial": "Command blocked by a policy",
};

function ProofFields({ fields }: { fields: ProofField[] }) {
  return (
    <dl className="evidence-fields">
      {fields.map((field, index) => {
        const text = field.missing ? "Missing" : formatValue(field.value);
        return (
          <div key={`${field.name}-${index}`}>
            <dt dir="ltr">{field.name}</dt>
            <dd dir="ltr">
              {field.missing || text === "" ? <span className="empty-value">{field.missing ? "Missing" : "Empty"}</span>
                : text.length > 500 ? (
                  <details><summary>{text.slice(0, 240)}…</summary>{text}</details>
                ) : text}
            </dd>
          </div>
        );
      })}
    </dl>
  );
}

export function Details({
  selected, rows, navigation, agents, reference, snapshotId, mandatory,
  onToggleMandatory, onSnapshot, returnFocus, onSelect, onClose,
}: Props) {
  const [displayed, setDisplayed] = useState<MatrixRow | null>(selected);
  const [copyState, setCopyState] = useState<{ kind: string; ok: boolean; text: string } | null>(null);
  const closeRef = useRef<HTMLButtonElement>(null);
  const bodyRef = useRef<HTMLDivElement>(null);

  useEffect(() => {
    if (selected) setDisplayed(selected);
    setCopyState(null);
    bodyRef.current?.scrollTo({ top: 0 });
  }, [selected, snapshotId]);

  const current = selected ?? displayed;
  const snapshot = current && reference
    ? reference.history.find((item) => item.id === (snapshotId ?? reference.current[rowKey(current)]?.id)
      && rowKey(item.row) === rowKey(current))
    : undefined;
  const unavailable = Boolean(snapshotId && reference && !snapshot);
  const row = snapshot?.row ?? current;
  const detail = snapshotDetail(reference, snapshot);
  const historical = Boolean(row && snapshot && reference?.current[rowKey(row)]?.id !== snapshot.id);

  async function copy(kind: string, text: string, success: string) {
    try {
      await navigator.clipboard.writeText(text);
      setCopyState({ kind, ok: true, text: success });
    } catch {
      setCopyState({ kind, ok: false, text: "Couldn’t copy automatically. Select the text and copy it manually." });
    }
  }

  const guide = row ? guides[row.check] : undefined;
  const index = row ? navigation.findIndex((item) => rowKey(item) === rowKey(row)) : -1;
  const previous = index > 0 ? navigation[index - 1] : undefined;
  const next = index >= 0 && index < navigation.length - 1 ? navigation[index + 1] : undefined;
  const history = row && reference ? reference.history.filter((item) => rowKey(item.row) === rowKey(row)).slice().reverse() : [];
  const collector = row && detail && row.verdict === "PASS" ? collectorConfig(row, detail) : "";

  function share() {
    if (!row) return;
    const url = new URL(window.location.href);
    url.hash = `evidence=${rowKey(row)}${snapshot ? `&snapshot=${snapshot.id}` : ""}`;
    window.history.replaceState(null, "", url);
    void copy("link", url.toString(), "Link copied.");
  }

  function codeBlock(kind: string, text: string) {
    return (
      <div className="code-block">
        <pre dir="ltr"><code>{text}</code></pre>
        <Button size="small" onClick={() => void copy(kind, text, "Copied.")}>
          {copyState?.kind === kind && copyState.ok ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
          {copyState?.kind === kind && copyState.ok ? "Copied" : "Copy"}
        </Button>
      </div>
    );
  }

  return (
    <Dialog.Root open={selected !== null} onOpenChange={(open) => { if (!open) onClose(); }}>
      <Dialog.Portal>
        <Dialog.Backdrop className="backdrop" />
        <Dialog.Viewport className="detail-viewport">
          <Dialog.Popup
            className="detail-dialog"
            initialFocus={closeRef}
            finalFocus={() => returnFocus.current?.isConnected ? returnFocus.current : true}
          >
            {row && (
              <>
                <header className="detail-header">
                  <div className="detail-heading">
                    <Dialog.Description className="detail-agent">
                      {agentName(row.agent)} <span className="numeric">{unavailable ? "" : row.agent_version || "Version unknown"}</span>
                    </Dialog.Description>
                    <Dialog.Title className="detail-title">{checkTitle(row.check)}</Dialog.Title>
                  </div>
                  <div className="detail-controls">
                    {!unavailable && (
                      <IconButton onClick={share} aria-label="Copy link to this saved result" title="Copy link to this saved result">
                        {copyState?.kind === "link" && copyState.ok ? <Check size={17} aria-hidden="true" /> : <Link2 size={17} aria-hidden="true" />}
                      </IconButton>
                    )}
                    <Dialog.Close ref={closeRef} className="icon-button" aria-label="Close result details">
                      <X size={19} aria-hidden="true" />
                    </Dialog.Close>
                  </div>
                </header>

                <div className="cross-agent" role="group" aria-label="Same check across agents">
                  {agents.map((agent) => {
                    const other = rows.find((item) => item.agent === agent && item.check === row.check);
                    if (!other) return null;
                    return (
                      <button type="button" key={agent} className="cross-agent-item"
                        aria-current={other.agent === row.agent && !historical ? "true" : undefined}
                        onClick={() => onSelect(other)}>
                        <span>{agentName(agent)}</span>
                        <VerdictBadge verdict={other.verdict} />
                      </button>
                    );
                  })}
                </div>

                <div className="detail-body" ref={bodyRef}>
                  {unavailable ? (
                    <div className="state-panel" role="alert">
                      <h2>This saved result is unavailable</h2>
                      <p>The link refers to a result that could not be found. Open the current result to see the latest test.</p>
                      <Button variant="primary" onClick={() => onSelect(current!)}>Open current result</Button>
                    </div>
                  ) : (
                    <>
                      {historical && current && (
                        <div className="history-banner" role="status">
                          <span>Earlier result · {agentName(row.agent)} {row.agent_version} · {dateLabel(detail?.conditions.captured_at ?? "")}</span>
                          <button type="button" className="text-button" onClick={() => onSelect(current)}>Open current result</button>
                        </div>
                      )}
                      <div className="detail-layout">
                        <div className="detail-finding">
                          <div className="finding-meta">
                            <VerdictBadge verdict={row.verdict} />
                            {priorities[row.check] && <span>{priorities[row.check]}</span>}
                            {detail && <span>{detail.conditions.os} · {dateLabel(detail.conditions.captured_at)}</span>}
                          </div>
                          <p>{detail?.finding || finding(row)}</p>
                          {(row.evidence?.observed || row.reason) && <p className="finding-detail">{finding(row)}</p>}
                          {!detail?.records.length && row.evidence?.excerpt && row.evidence.excerpt !== (row.evidence.observed || row.reason) && (
                            <p className="small-note"><code dir="ltr">{row.evidence.excerpt}</code></p>
                          )}
                          {row.fix && <p><strong>Suggested fix for the agent:</strong> {sentence(row.fix)}</p>}
                        </div>

                        <aside className="detail-aside">
                          {requirements[row.check] && (
                            <section>
                              <h3>What this test looks for</h3>
                              <p>{requirements[row.check]}</p>
                            </section>
                          )}
                          {detail && detail.notes.length > 0 && (
                            <section className="tradeoff">
                              <h3>Keep in mind</h3>
                              {detail.notes.map((note) => <p key={note}>{note}</p>)}
                            </section>
                          )}
                          {guide && row.verdict === "FAIL" && (
                            <section>
                              <h3>Why this matters</h3>
                              <p>{guide.impact}</p>
                            </section>
                          )}
                          {detail && (
                            <details className="reproduce" open>
                              <summary>How this was tested</summary>
                              <dl className="conditions">
                                <div><dt>Test</dt><dd>{scenarioLabels[detail.conditions.scenario] ?? detail.conditions.scenario}</dd></div>
                                <div><dt>Model</dt><dd>{detail.conditions.model === "Scripted local model" ? "Local model with predefined responses" : detail.conditions.model}</dd></div>
                                <div><dt>Mode</dt><dd>{detail.conditions.mode === "Headless CLI" ? "Command line, without interactive input" : detail.conditions.mode}</dd></div>
                                <div><dt>Operating system</dt><dd title={detail.conditions.os_source}>{detail.conditions.os}</dd></div>
                                <div>
                                  <dt>Captured</dt>
                                  <dd title={detail.conditions.date_source}>{dateLabel(detail.conditions.captured_at)}</dd>
                                </div>
                              </dl>
                              <h4 className="settings-title">Agent settings</h4>
                              <dl className="settings">
                                {Object.entries(detail.conditions.settings).map(([key, value]) => (
                                  <div key={key}><dt dir="ltr">{key}</dt><dd dir="ltr">{value}</dd></div>
                                ))}
                              </dl>
                              <Button size="small" onClick={(event) => {
                                const dialog = event.currentTarget.closest('[role="dialog"]');
                                const section = dialog?.querySelector<HTMLElement>(".config-section");
                                const body = bodyRef.current;
                                if (section && body) {
                                  const editor = section.querySelector("details");
                                  if (editor) editor.open = true;
                                  body.scrollTop += section.getBoundingClientRect().top - body.getBoundingClientRect().top;
                                  section.focus({ preventScroll: true });
                                }
                              }}>Edit and export settings</Button>
                              <p className="small-note">{detail.conditions.settings_source}.{" "}
                                <a href={`https://github.com/ParthKadam11/Btell/blob/main/${detail.conditions.script}`} target="_blank" rel="noreferrer">View test script</a>
                              </p>
                            </details>
                          )}
                          <CheckBox checked={mandatory.includes(row.check)} onCheckedChange={() => onToggleMandatory(row.check)} label="Required by my team">
                            Required by my team
                          </CheckBox>
                          {history.length > 0 && (
                            <details className="reproduce">
                              <summary>Test history ({history.length})</summary>
                              <ul className="history-list">
                                {history.map((item) => {
                                  const itemDetail = snapshotDetail(reference, item);
                                  return (
                                    <li key={item.id}>
                                      <button type="button" aria-current={item.id === snapshot?.id ? "true" : undefined}
                                        onClick={() => onSnapshot(item.row, item.id)}>
                                        <span>{item.row.agent_version} · {dateLabel(itemDetail?.conditions.captured_at ?? "")}</span>
                                        <VerdictBadge verdict={item.row.verdict} />
                                        {reference?.current[rowKey(row)]?.id === item.id && <span className="small-note">Current</span>}
                                      </button>
                                    </li>
                                  );
                                })}
                              </ul>
                            </details>
                          )}
                          {row.reproduce && (
                            <details className="reproduce">
                              <summary>Run this test again</summary>
                              <code className="command" dir="ltr">{row.reproduce}</code>
                              <Button size="small"
                                onClick={() => void copy("command", row.reproduce ?? "", "Command copied.")}>
                                {copyState?.kind === "command" && copyState.ok ? <Check size={14} aria-hidden="true" /> : <Copy size={14} aria-hidden="true" />}
                                {copyState?.kind === "command" && copyState.ok ? "Copied" : "Copy command"}
                              </Button>
                            </details>
                          )}
                        </aside>

                        <div className="detail-evidence">
                          <div className="evidence-section">
                            {detail && (
                              <>
                                <section className="proof-section">
                                  <h3>What was recorded</h3>
                                  {detail.comparison.length > 0 && (
                                    <div className="table-scroll">
                                      <table className="data-table">
                                        <thead><tr><th scope="col">Field</th><th scope="col">Telemetry</th><th scope="col">{detail.comparison[0].source}</th></tr></thead>
                                        <tbody>
                                          {detail.comparison.map((item) => (
                                            <tr key={item.label}><th scope="row"><code>{item.label}</code></th><td><code>{item.telemetry}</code></td><td><code>{item.other}</code></td></tr>
                                          ))}
                                        </tbody>
                                      </table>
                                    </div>
                                  )}
                                  {detail.records.length > 0 && (
                                    <ul className="evidence-records">
                                      {detail.records.map((record, recordIndex) => (
                                        <li className="evidence-record proof-record" key={recordIndex}>
                                          <div className="record-heading">
                                            <code dir="ltr">{record.name}</code>
                                            <span className="record-meta">{record.kind}{record.count ? ` × ${record.count}` : ""}</span>
                                          </div>
                                          <ProofFields fields={record.fields} />
                                        </li>
                                      ))}
                                    </ul>
                                  )}
                                  {detail.records.length === 0 && (
                                    <p className="missing-note">{row.check === "cost-source-unmarked" && row.verdict === "NOT-EVALUATED" ? "No cost field was found in this capture." : "No matching record was found in this capture."}</p>
                                  )}
                                  <details className="reproduce">
                                    <summary>Exact test criteria</summary>
                                    <p className="proof-rule">{detail.rule}</p>
                                  </details>
                                  {detail.supporting.map((source) => (
                                    <div className="supporting-record" key={source.path}>
                                      <div className="record-heading">
                                        <h4>{source.title}</h4>
                                        <a href={fileUrl(snapshot?.files[source.path] ?? source.path)} target="_blank" rel="noreferrer">
                                          Open file<ArrowUpRight size={13} aria-hidden="true" /><span className="sr-only"> (opens in a new tab)</span>
                                        </a>
                                      </div>
                                      <ProofFields fields={source.fields} />
                                    </div>
                                  ))}
                                </section>

                                <section className="usage-section">
                                  <h3>{row.verdict === "PASS" ? "How to use this data" : row.verdict === "NOT-EVALUATED" ? "How to track this yourself" : "How to work around this"}</h3>
                                  <p>{detail.usage}</p>
                                  {detail.query && (
                                    <details className="reproduce">
                                      <summary>SQL query</summary>
                                      <p className="small-note">This example query expects a <code>telemetry</code> table with columns for <code>kind</code>, <code>name</code>, <code>attributes</code>, and any identifiers it selects. Adjust the table and column names to match your database.</p>
                                      {codeBlock("query", detail.query)}
                                    </details>
                                  )}
                                  {collector && <CollectorEditor key={`collector/${rowKey(row)}/${snapshot?.id ?? ""}`} initial={collector} />}
                                </section>
                                <Configuration key={`configuration/${rowKey(row)}/${snapshot?.id ?? ""}`} row={row} detail={detail} />
                              </>
                            )}
                            <Evidence key={`${rowKey(row)}/${snapshot?.id ?? ""}`} row={row} files={snapshot?.files} proof={detail?.records} />
                          </div>
                        </div>
                      </div>
                    </>
                  )}
                </div>

                <footer className="detail-footer">
                  <div className="copy-status" role="status">
                    {copyState && (
                      <>
                        {copyState.text}
                        {!copyState.ok && copyState.kind === "link" && <code className="command">{window.location.href}</code>}
                      </>
                    )}
                  </div>
                  {index >= 0 && (
                    <div className="detail-navigation" role="group" aria-label="Browse results">
                      <IconButton aria-label="Previous result" disabled={!previous} onClick={() => previous && onSelect(previous)}>
                        <ChevronLeft size={18} className="directional" aria-hidden="true" />
                      </IconButton>
                      <span className="numeric">{index + 1} / {navigation.length}</span>
                      <IconButton aria-label="Next result" disabled={!next} onClick={() => next && onSelect(next)}>
                        <ChevronRight size={18} className="directional" aria-hidden="true" />
                      </IconButton>
                    </div>
                  )}
                </footer>
              </>
            )}
          </Dialog.Popup>
        </Dialog.Viewport>
      </Dialog.Portal>
    </Dialog.Root>
  );
}
