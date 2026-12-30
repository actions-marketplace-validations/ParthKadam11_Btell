import { useEffect, useMemo, useRef, useState } from "react";
import { Menu } from "@base-ui/react/menu";
import {
  ArrowUpRight, Columns3, Download, List, Search, X,
} from "lucide-react";
import { loadMatrix, loadReference } from "./data";
import { Panels } from "./Panels";
import type { Panel } from "./Panels";
import { fieldSummary, keyOf } from "./reference";
import type { Reference } from "./reference";
import { Details } from "./Details";
import { Page, PageIntro } from "./Page";
import { finding } from "./capture";
import { agentName, checkTitle, downloadRows, guides } from "./guide";
import {
  allVerdicts, categories, groupChecks, rowKey, VerdictBadge, verdictLabels,
} from "./shared";
import type { MatrixRow, Verdict } from "./types";
import { Button, CheckBox, ExclusiveToggleGroup, IconButton, SelectField, TextInput } from "./ui";

const repository = "https://github.com/ParthKadam11/Btell";

function matches(row: MatrixRow, query: string) {
  const guide = guides[row.check];
  const text = `${row.agent} ${agentName(row.agent)} ${row.agent_version ?? ""} ${row.check} ${row.verdict} ${verdictLabels[row.verdict]} ${row.reason ?? ""} ${guide?.title ?? ""} ${guide?.impact ?? ""}`.toLowerCase();
  return query.trim().toLowerCase().split(/\s+/).filter(Boolean).every((term) => text.includes(term));
}

function hashKey() {
  const hash = window.location.hash;
  if (!hash.startsWith("#evidence=")) return null;
  const value = hash.slice("#evidence=".length).split("&")[0];
  try {
    return decodeURIComponent(value);
  } catch {
    return value;
  }
}

function hashSnapshot() {
  const hash = window.location.hash;
  if (!hash.startsWith("#evidence=")) return null;
  return new URLSearchParams(hash.slice(1)).get("snapshot");
}

type Scope = "all" | "different" | "shared" | "mandatory";

function readFilters() {
  const params = new URLSearchParams(window.location.search);
  const result = params.get("result") ?? "all";
  const scope = params.get("scope") ?? "all";
  return {
    query: params.get("q") ?? "",
    agent: params.get("agent") ?? "all",
    category: categories.some((item) => item.title === params.get("category")) ? params.get("category")! : "all",
    verdict: (allVerdicts.includes(result as Verdict) ? result : "all") as "all" | Verdict,
    scope: (["different", "shared", "mandatory"].includes(scope) ? scope : "all") as Scope,
    view: (params.get("view") === "list" ? "list" : "compare") as "compare" | "list",
  };
}

function readMandatory() {
  const params = new URLSearchParams(window.location.search);
  let value = params.get("required");
  if (value === null) {
    try { value = localStorage.getItem("btell-mandatory"); } catch { /* Storage may be unavailable. */ }
  }
  return [...new Set((value ?? "").split(",").filter((check) => check in guides))];
}

function App() {
  const [initial] = useState(readFilters);
  const [rows, setRows] = useState<MatrixRow[]>([]);
  const [reference, setReference] = useState<Reference | null>(null);
  const [snapshotId, setSnapshotId] = useState<string | null>(hashSnapshot);
  const [panel, setPanel] = useState<Panel>(null);
  const [scope, setScope] = useState<Scope>(initial.scope);
  const [mandatory, setMandatory] = useState<string[]>(readMandatory);
  const [shareStatus, setShareStatus] = useState("");
  const [loading, setLoading] = useState(true);
  const [error, setError] = useState("");
  const [attempt, setAttempt] = useState(0);
  const [agent, setAgent] = useState(initial.agent);
  const [category, setCategory] = useState(initial.category);
  const [verdict, setVerdict] = useState<"all" | Verdict>(initial.verdict);
  const [query, setQuery] = useState(initial.query);
  const [view, setView] = useState<"compare" | "list">(initial.view);
  const [selected, setSelected] = useState<MatrixRow | null>(null);
  useEffect(() => { document.title = "Btell · Results for four coding agents"; }, []);
  const searchRef = useRef<HTMLInputElement>(null);
  const returnFocus = useRef<HTMLElement | null>(null);

  useEffect(() => {
    let cancelled = false;
    setLoading(true);
    setError("");
    Promise.all([loadMatrix(), loadReference()]).then(([loaded, details]) => {
      if (cancelled) return;
      if (!Array.isArray(loaded.rows)) throw new Error("The results file has an unexpected format.");
      setRows(loaded.rows);
      setReference(details);
      setSnapshotId(hashSnapshot());
      const key = hashKey();
      if (key) setSelected(loaded.rows.find((row) => rowKey(row) === key) ?? null);
      setLoading(false);
    }).catch((loadError: unknown) => {
      if (cancelled) return;
      setError(loadError instanceof Error ? loadError.message : "The results could not be loaded.");
      setLoading(false);
    });
    return () => { cancelled = true; };
  }, [attempt]);

  useEffect(() => {
    const onHashChange = () => {
      const key = hashKey();
      const id = hashSnapshot();
      const archived = id ? reference?.history.find((item) => item.id === id && rowKey(item.row) === key)?.row : undefined;
      setSnapshotId(id);
      setSelected(key ? rows.find((row) => rowKey(row) === key) ?? archived ?? null : null);
    };
    window.addEventListener("hashchange", onHashChange);
    return () => window.removeEventListener("hashchange", onHashChange);
  }, [rows, reference]);

  useEffect(() => {
    const url = new URL(window.location.href);
    const values: Record<string, string> = {
      q: query,
      agent: agent === "all" ? "" : agent,
      category: category === "all" ? "" : category,
      result: verdict === "all" ? "" : verdict,
      scope: scope === "all" ? "" : scope,
      view: view === "compare" ? "" : view,
      required: mandatory.join(","),
    };
    for (const [key, value] of Object.entries(values)) {
      if (value || (key === "required" && url.searchParams.has("required"))) url.searchParams.set(key, value);
      else url.searchParams.delete(key);
    }
    if (url.href !== window.location.href) window.history.replaceState(null, "", url);
    setShareStatus("");
  }, [query, agent, category, verdict, scope, view, mandatory]);

  useEffect(() => {
    const restore = () => {
      const filters = readFilters();
      setQuery(filters.query);
      setAgent(filters.agent);
      setCategory(filters.category);
      setVerdict(filters.verdict);
      setScope(filters.scope);
      setView(filters.view);
      setMandatory(readMandatory());
    };
    window.addEventListener("popstate", restore);
    return () => window.removeEventListener("popstate", restore);
  }, []);

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "/" || event.metaKey || event.ctrlKey || event.altKey || selected) return;
      const target = event.target;
      if (target instanceof HTMLElement && (target.isContentEditable || target.closest("input, textarea, select, [role='menu'], [role='combobox'], [role='listbox']"))) return;
      event.preventDefault();
      searchRef.current?.focus();
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [selected]);

  const agents = useMemo(() => {
    const order = ["claude-code", "codex-cli", "gemini-cli", "copilot-cli"];
    return [...new Set(rows.map((row) => row.agent))].sort((a, b) => {
      const ai = order.indexOf(a);
      const bi = order.indexOf(b);
      if (ai === -1 && bi === -1) return a.localeCompare(b);
      if (ai === -1) return 1;
      if (bi === -1) return -1;
      return ai - bi;
    });
  }, [rows]);

  const visibleAgents = useMemo(
    () => agent === "all" ? agents : agents.filter((name) => name === agent),
    [agent, agents],
  );
  const availableCategories = useMemo(() => groupChecks([...new Set(rows.map((row) => row.check))]), [rows]);
  const sharedGaps = useMemo(() => new Set([...new Set(rows.map((row) => row.check))].filter((check) => {
    const items = rows.filter((row) => row.check === check);
    return items.length === agents.length && items.every((row) => row.verdict === "FAIL");
  })), [rows, agents]);
  const differences = useMemo(() => new Set([...new Set(rows.map((row) => row.check))].filter((check) =>
    new Set(rows.filter((row) => row.check === check).map((row) => row.verdict)).size > 1,
  )), [rows]);

  const scoped = useMemo(() => rows.filter((row) => {
    if (scope === "different" && !differences.has(row.check)) return false;
    if (scope === "shared" && !sharedGaps.has(row.check)) return false;
    if (scope === "mandatory" && !mandatory.includes(row.check)) return false;
    if (agent !== "all" && row.agent !== agent) return false;
    if (category !== "all") {
      const known = categories.find((item) => item.title === category);
      if (known ? !known.checks.includes(row.check) : categories.some((item) => item.checks.includes(row.check))) return false;
    }
    if (matches(row, query)) return true;
    const fields = fieldSummary(reference?.current[rowKey(row)]?.detail)
      .flatMap((group) => [group.name, ...group.fields]).join(" ");
    const combined = `${row.agent} ${agentName(row.agent)} ${checkTitle(row.check)} ${fields}`.toLowerCase();
    return query.trim().toLowerCase().split(/\s+/).every((term) => combined.includes(term));
  }), [rows, agent, category, query, scope, differences, sharedGaps, mandatory, reference]);
  const filtered = useMemo(
    () => scoped.filter((row) => verdict === "all" || row.verdict === verdict),
    [scoped, verdict],
  );
  const groups = useMemo(() => groupChecks([...new Set(filtered.map((row) => row.check))]), [filtered]);
  const ordered = useMemo(() => groups.flatMap((group) =>
    group.checks.flatMap((check) =>
      visibleAgents.flatMap((name) => filtered.filter((row) => row.check === check && row.agent === name)),
    ),
  ), [groups, filtered, visibleAgents]);

  const hasFilters = agent !== "all" || category !== "all" || verdict !== "all" || scope !== "all" || query.trim() !== "";
  const ready = !loading && !error;
  const unresolved = rows.filter((row) => row.verdict === "capture-failed").length;

  function clearFilters() {
    setAgent("all");
    setCategory("all");
    setVerdict("all");
    setQuery("");
    setScope("all");
  }

  function updateMandatory(checks: string[]) {
    setMandatory(checks);
    try { localStorage.setItem("btell-mandatory", checks.join(",")); } catch { /* Keep selection for this visit. */ }
  }

  function toggleMandatory(check: string) {
    updateMandatory(mandatory.includes(check) ? mandatory.filter((item) => item !== check) : [...mandatory, check]);
  }

  function openRow(row: MatrixRow) {
    if (!selected) {
      returnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    }
    openSnapshot(row, reference?.current[rowKey(row)]?.id ?? null);
  }

  function openSnapshot(row: MatrixRow, id: string | null) {
    if (!selected && !returnFocus.current?.isConnected) {
      returnFocus.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    }
    const current = rows.find((item) => rowKey(item) === rowKey(row)) ?? row;
    setPanel(null);
    setSelected(current);
    setSnapshotId(id);
    const url = new URL(window.location.href);
    url.hash = `evidence=${rowKey(row)}${id ? `&snapshot=${id}` : ""}`;
    window.history.replaceState(null, "", url);
  }

  function closeRow() {
    setSelected(null);
    setSnapshotId(null);
    if (window.location.hash.startsWith("#evidence=")) {
      window.history.replaceState(null, "", window.location.pathname + window.location.search);
    }
  }

  function versionOf(name: string) {
    return rows.find((row) => row.agent === name && row.agent_version)?.agent_version;
  }

  const filterOptions: ("all" | Verdict)[] = [
    "all", "FAIL", "PASS",
    ...allVerdicts.filter((item) => item !== "PASS" && item !== "FAIL" &&
      (rows.some((row) => row.verdict === item) || verdict === item)),
  ];

  return (
    <Page current="matrix">
      <PageIntro title="Results for four coding agents">
        Each agent ran five scripted tests against a local model, with detailed telemetry turned on. Select a result to see the records that decided it.
      </PageIntro>
        {loading && (
          <div className="loading-state" role="status">
            <span className="sr-only">Loading results…</span>
            <div className="skeleton skeleton-table" aria-hidden="true" />
          </div>
        )}

        {error && (
          <section className="state-panel error-state" role="alert">
            <h2>Couldn’t load the results</h2>
            <p>Check your connection and try again. {error}</p>
            <Button variant="primary" onClick={() => setAttempt((value) => value + 1)}>Try again</Button>
          </section>
        )}

        {ready && rows.length === 0 && (
          <section className="state-panel">
            <h2>No results available yet</h2>
            <a className="button" href={repository} target="_blank" rel="noreferrer">Open repository<ArrowUpRight size={16} aria-hidden="true" /></a>
          </section>
        )}

        {ready && rows.length > 0 && (
          <div className="reference-layout">
            <div className="mobile-category">
              <SelectField
                id="category-filter"
                label="Category"
                value={category}
                onChange={setCategory}
                options={[{ value: "all", label: "All checks" }, ...availableCategories.map((group) => ({ value: group.title, label: group.title }))]}
              />
            </div>
            <ExclusiveToggleGroup
              className="category-nav"
              label="Check categories"
              value={category}
              onChange={setCategory}
              options={[
                { value: "all", label: <><span>All checks</span><span className="numeric">{new Set(rows.map((row) => row.check)).size}</span></> },
                ...availableCategories.map((group) => ({
                  value: group.title,
                  label: <><span>{group.title}</span><span className="numeric">{group.checks.length}</span></>,
                })),
              ]}
            />
            <div className="page-actions">
              <Button onClick={() => setPanel("fields")}>Compare recorded fields</Button>
              <Button onClick={() => setPanel("history")}>Test history</Button>
              <Button onClick={() => setPanel("coverage")}>Supported agents</Button>
            </div>
            <section className="results-section" id="results" aria-label="Telemetry results">
              <div className="toolbar" role="search" aria-label="Filter results">
                <div className="search-field">
                  <Search size={17} aria-hidden="true" />
                  <label className="sr-only" htmlFor="result-search">Search results</label>
                  <TextInput
                    ref={searchRef}
                    id="result-search"
                    type="search"
                    value={query}
                    onChange={(event) => setQuery(event.target.value)}
                    onKeyDown={(event) => {
                      if (event.key === "Escape" && query) {
                        event.preventDefault();
                        setQuery("");
                      }
                    }}
                    placeholder="Search by action or field"
                    aria-keyshortcuts="/"
                  />
                  {query && (
                    <IconButton className="clear-search" aria-label="Clear search" onClick={() => { setQuery(""); searchRef.current?.focus(); }}>
                      <X size={15} aria-hidden="true" />
                    </IconButton>
                  )}
                </div>
                <SelectField
                  id="agent-filter"
                  label="Agent"
                  value={agent}
                  onChange={setAgent}
                  options={[{ value: "all", label: "All agents" }, ...agents.map((name) => ({ value: name, label: agentName(name) }))]}
                />
                <Menu.Root>
                  <Menu.Trigger className="button export-button" disabled={filtered.length === 0}>
                    <Download size={16} aria-hidden="true" />Export
                  </Menu.Trigger>
                  <Menu.Portal>
                    <Menu.Positioner className="menu-positioner" sideOffset={6} align="start">
                      <Menu.Popup className="menu">
                        <Menu.Item className="menu-item" onClick={() => downloadRows(ordered, "csv")}>Download CSV</Menu.Item>
                        <Menu.Item className="menu-item" onClick={() => downloadRows(ordered, "json")}>Download JSON</Menu.Item>
                      </Menu.Popup>
                    </Menu.Positioner>
                  </Menu.Portal>
                </Menu.Root>
              </div>

              <ExclusiveToggleGroup
                className="filter-group"
                label="Filter by result"
                value={verdict}
                onChange={setVerdict}
                options={filterOptions.map((option) => {
                  const count = option === "all" ? scoped.length : scoped.filter((row) => row.verdict === option).length;
                  const label = option === "all" ? "All" : option === "FAIL" ? "Gaps" : verdictLabels[option];
                  return { value: option, label: <>{label}<span className="filter-count numeric">{count}</span></> };
                })}
                itemClassName="filter-button"
              />
              <div className="page-actions">
                {hasFilters && <Button onClick={clearFilters}>Clear filters</Button>}
                <Button onClick={() => {
                  const url = new URL(window.location.href);
                  url.searchParams.set("required", mandatory.join(","));
                  url.hash = "";
                  navigator.clipboard.writeText(url.toString()).then(
                    () => setShareStatus("Link to these filters copied."),
                    () => { window.history.replaceState(null, "", url); setShareStatus("Copy the address from your browser."); },
                  );
                }}>Copy link to this view</Button>
                <ExclusiveToggleGroup
                  className="segmented"
                  label="Display view"
                  value={view}
                  onChange={setView}
                  options={[
                    { value: "compare", label: <Columns3 size={16} aria-hidden="true" />, ariaLabel: "Matrix", title: "Matrix" },
                    { value: "list", label: <List size={17} aria-hidden="true" />, ariaLabel: "List", title: "List" },
                  ]}
                />
              </div>

              <div className="scope-toolbar">
                <SelectField
                  id="scope-filter"
                  label="Compare checks"
                  className="compact-select"
                  value={scope}
                  onChange={(value) => setScope(value as Scope)}
                  options={[
                    { value: "all", label: "Show all checks" },
                    { value: "different", label: "Differences between agents" },
                    { value: "shared", label: "Checks all agents failed" },
                    { value: "mandatory", label: "Required checks only" },
                  ]}
                />
                <Button onClick={() => setPanel("mandatory")}>
                  Choose required checks{mandatory.length ? ` (${mandatory.length})` : ""}
                </Button>
                <span className="small-note" role="status">{shareStatus}</span>
              </div>
              <p className="results-explanation">
                <strong>Passed</strong> means the recorded data met the check. <strong>Gap found</strong> means it did not. <strong>Not scored</strong> means the check did not apply.
                Use the checkboxes to mark the checks your team requires. <button type="button" className="text-button" onClick={() => setPanel("coverage")}>Read the limits of these tests</button>
              </p>

              <p className="sr-only" aria-live="polite">{filtered.length} {filtered.length === 1 ? "result" : "results"}</p>
              {unresolved > 0 && <p className="unresolved">{unresolved} {unresolved === 1 ? "result has" : "results have"} no usable capture</p>}

              {filtered.length === 0 ? (
                <div className="state-panel empty-state">
                  <h2>No matching results</h2>
                  <p>{scope === "mandatory" && mandatory.length === 0
                    ? "Choose the checks your team requires, or clear the filters to see all results."
                    : "Try a different search or clear the filters to see all results."}</p>
                  <Button onClick={clearFilters}>Clear filters</Button>
                </div>
              ) : view === "compare" ? (
                <div className="comparison-container">
                  <table className="comparison-table">
                    <caption className="sr-only">Telemetry results for each check and coding agent</caption>
                    <thead>
                      <tr>
                        <th scope="col" className="check-column"><span className="table-agent">Check</span></th>
                        {visibleAgents.map((name) => {
                          const agentRows = rows.filter((row) => row.agent === name);
                          const chosen = agentRows.filter((row) => mandatory.includes(row.check));
                          const required = chosen.filter((row) => row.verdict !== "NOT-EVALUATED");
                          const skipped = chosen.length - required.length;
                          const passed = required.filter((row) => row.verdict === "PASS").length;
                          return (
                            <th scope="col" key={name}>
                              <span className="table-agent">{agentName(name)}</span>
                              <span className="table-agent-meta numeric">
                                <span>{versionOf(name) || "Unknown"}</span>
                                {required.length > 0 && <span className={passed === required.length ? "required-pass" : "required-fail"}>
                                  {passed} of {required.length} required checks passed
                                </span>}
                                {skipped > 0 && <span>{skipped} not scored</span>}
                              </span>
                            </th>
                          );
                        })}
                      </tr>
                    </thead>
                    {groups.map((group) => (
                      <tbody key={group.title}>
                        <tr className="group-row">
                          <th scope="rowgroup" colSpan={visibleAgents.length + 1}>{group.title}</th>
                        </tr>
                        {group.checks.map((check) => (
                          <tr key={check} className="check-row">
                            <th scope="row" className="check-column">
                              <div className="check-label">
                                <CheckBox checked={mandatory.includes(check)} onCheckedChange={() => toggleMandatory(check)}
                                  label={`Mark as required: ${checkTitle(check)}`} />
                                <div>
                                  {checkTitle(check)}
                                  {sharedGaps.has(check) && <span className="check-note">All agents failed</span>}
                                  {check === "cost-source-unmarked" && <span className="check-note">Only when cost is reported</span>}
                                </div>
                              </div>
                            </th>
                            {visibleAgents.map((name) => {
                              const row = filtered.find((item) => item.agent === name && item.check === check);
                              return (
                                <td key={name}>
                                  {row ? (
                                    <button type="button" className={`result-cell result-${row.verdict === "PASS" ? "pass" : row.verdict === "FAIL" ? "fail" : "pending"}`}
                                      onClick={() => openRow(row)}
                                      aria-label={`${agentName(name)}: ${checkTitle(check)}, ${verdictLabels[row.verdict]}. ${row.reason ?? ""} View details`}>
                                      <VerdictBadge verdict={row.verdict} />
                                    </button>
                                  ) : (
                                    <span className="no-match"><span aria-hidden="true">—</span><span className="sr-only">No matching result</span></span>
                                  )}
                                </td>
                              );
                            })}
                          </tr>
                        ))}
                      </tbody>
                    ))}
                  </table>

                  <div className="mobile-comparison">
                    {groups.map((group) => (
                      <section className="mobile-group" key={group.title} aria-label={group.title}>
                        <h2>{group.title}</h2>
                        <ul>
                          {group.checks.map((check) => (
                            <li key={check}>
                              <h3><CheckBox checked={mandatory.includes(check)} onCheckedChange={() => toggleMandatory(check)}
                                label={`Mark as required: ${checkTitle(check)}`}>
                                {checkTitle(check)}
                              </CheckBox></h3>
                              <div className={visibleAgents.length === 1 ? "mobile-results single" : "mobile-results"}>
                                {visibleAgents.map((name) => {
                                  const row = filtered.find((item) => item.agent === name && item.check === check);
                                  if (!row) return null;
                                  return (
                                    <button type="button" className="mobile-result" key={name} onClick={() => openRow(row)}>
                                      <span className="mobile-agent">{agentName(name)}</span>
                                      <VerdictBadge verdict={row.verdict} />
                                      {row.reason && <span className="mobile-reason">{finding(row)}</span>}
                                    </button>
                                  );
                                })}
                              </div>
                            </li>
                          ))}
                        </ul>
                      </section>
                    ))}
                  </div>
                </div>
              ) : (
                <div className="list-container">
                  {groups.map((group) => (
                    <section className="list-group" key={group.title} aria-label={group.title}>
                      <h2>{group.title}</h2>
                      <ul>
                        {ordered.filter((row) => group.checks.includes(row.check)).map((row) => (
                          <li key={rowKey(row)}>
                            <button type="button" className="list-row" onClick={() => openRow(row)}>
                              <span className="list-main">
                                <span className="list-title">{checkTitle(row.check)}</span>
                                <span className="list-impact">{finding(row)}</span>
                              </span>
                              <span className="list-agent">{agentName(row.agent)}</span>
                              <span className="list-status"><VerdictBadge verdict={row.verdict} /></span>
                            </button>
                          </li>
                        ))}
                      </ul>
                    </section>
                  ))}
                </div>
              )}

              <div className="mobile-versions">
                {visibleAgents.map((name) => (
                  <span key={name}>{agentName(name)} <code>{versionOf(name) || "Unknown"}</code></span>
                ))}
              </div>
            </section>
          </div>
        )}
      <Panels panel={panel} onClose={() => setPanel(null)} rows={rows} agents={agents} reference={reference}
        mandatory={mandatory} setMandatory={updateMandatory}
        onOpen={(row, id) => openSnapshot(row, id ?? reference?.current[keyOf(row)]?.id ?? null)} />
      <Details selected={selected} rows={rows} navigation={ordered} agents={agents}
        reference={reference} snapshotId={snapshotId} mandatory={mandatory}
        onToggleMandatory={toggleMandatory} onSnapshot={openSnapshot}
        returnFocus={returnFocus} onSelect={openRow} onClose={closeRow} />
    </Page>
  );
}

export default App;
