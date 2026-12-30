import { useEffect, useMemo, useRef, useState } from "react";
import { FileUp } from "lucide-react";
import { sentence } from "./capture";
import { checkCommand, detectedLabel, evaluateReport, isCaptureFile } from "./check";
import type { OwnReport } from "./check";
import { groupChecks, VerdictBadge } from "./shared";
import { checkTitle } from "./guide";
import { Page, PageIntro } from "./Page";
import type { OwnFile } from "./types";
import { Button } from "./ui";
import { unzip } from "./unzip";

const matrixPath = `${import.meta.env.BASE_URL}matrix`;
const exampleAgent = "codex-cli";
const exampleFiles = ["cache-token-usage", "policy-denial", "retry-fail-success", "resolved-command", "sub-agent"]
  .flatMap((scenario) => [`${scenario}/otlp.json`, `${scenario}/meta.json`]);
const maxBytes = 20 * 1024 * 1024;

function decodeBytes(bytes: Uint8Array) {
  const encoding = bytes[0] === 0xff && bytes[1] === 0xfe ? "utf-16le"
    : bytes[0] === 0xfe && bytes[1] === 0xff ? "utf-16be" : "utf-8";
  return new TextDecoder(encoding).decode(bytes);
}

async function readFile(file: File, path = file.name): Promise<OwnFile> {
  if (file.size > maxBytes) throw new Error("Choose a file smaller than 20 MB.");
  return { path, text: decodeBytes(new Uint8Array(await file.arrayBuffer())) };
}

async function readZip(file: File): Promise<OwnFile[]> {
  if (file.size > maxBytes) throw new Error("Choose a file smaller than 20 MB.");
  const unpacked = await unzip(await file.arrayBuffer());
  return unpacked.filter((item) => isCaptureFile(item.path)).map((item) => ({ path: item.path, text: decodeBytes(item.bytes) }));
}

async function readEntry(entry: FileSystemEntry, prefix = ""): Promise<OwnFile[]> {
  if (entry.isFile) {
    if (!isCaptureFile(entry.name)) return [];
    const file = await new Promise<File>((resolve, reject) => (entry as FileSystemFileEntry).file(resolve, reject));
    return [await readFile(file, `${prefix}${file.name}`)];
  }
  if (!entry.isDirectory) return [];
  const reader = (entry as FileSystemDirectoryEntry).createReader();
  const children: FileSystemEntry[] = [];
  for (;;) {
    const batch = await new Promise<FileSystemEntry[]>((resolve, reject) => reader.readEntries(resolve, reject));
    if (!batch.length) break;
    children.push(...batch);
  }
  const nested = await Promise.all(children.map((child) => readEntry(child, `${prefix}${entry.name}/`)));
  return nested.flat();
}

const isZip = (name: string) => name.toLowerCase().endsWith(".zip");
const message = (err: unknown) => err instanceof Error ? err.message : "Could not read this capture.";

export default function Drop() {
  useEffect(() => { document.title = "Btell · Test your harness"; }, []);
  const [report, setReport] = useState<OwnReport | null>(null);
  const [label, setLabel] = useState("");
  const [target, setTarget] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [dragging, setDragging] = useState(false);
  const [copied, setCopied] = useState("");
  const latest = useRef(0);

  async function run(load: () => Promise<OwnFile[]>, name: string, commandTarget: string) {
    const id = ++latest.current;
    setError("");
    setReport(null);
    setCopied("");
    setLabel(name);
    setTarget(commandTarget);
    setBusy(true);
    try {
      const files = await load();
      if (!files.length) throw new Error("No .json, .jsonl, or .ndjson files were found.");
      const next = await evaluateReport(files);
      if (id === latest.current) setReport(next);
    } catch (err) {
      if (id === latest.current) setError(message(err));
    } finally {
      if (id === latest.current) setBusy(false);
    }
  }

  function importList(list: FileList | File[] | undefined) {
    if (!list || list.length === 0) return;
    const files = [...list];
    const folder = files[0].webkitRelativePath.split("/")[0];
    if (files[0].webkitRelativePath) {
      void run(() => Promise.all(files.filter((file) => isCaptureFile(file.name)).map((file) => readFile(file, file.webkitRelativePath))), folder, folder);
    } else if (files.length === 1) {
      const file = files[0];
      void run(async () => isZip(file.name) ? readZip(file) : [await readFile(file)], file.name, file.name);
    } else {
      void run(() => Promise.all(files.map((file) => readFile(file))), `${files.length} files`, ".");
    }
  }

  function loadExample() {
    void run(() => Promise.all(exampleFiles.map(async (path) => {
      const response = await fetch(`${import.meta.env.BASE_URL}runs/${exampleAgent}/${path}`);
      if (!response.ok) throw new Error("The example capture is unavailable.");
      return { path, text: decodeBytes(new Uint8Array(await response.arrayBuffer())) };
    })), `Codex CLI example, five scripted tests with their meta.json files`, `runs/${exampleAgent}`);
  }

  const results = report?.results ?? null;
  const count = (verdict: string) => results?.filter((item) => item.verdict === verdict).length ?? 0;
  const failed = count("FAIL");
  const passed = count("PASS");
  const unscored = count("NOT-EVALUATED");
  const broken = count("capture-failed");
  const needed = report?.needed_scenarios ?? [];
  const groups = useMemo(() => groupChecks((results ?? []).map((item) => item.check)).map((group) => ({
    title: group.title,
    rows: group.checks.flatMap((check) => (results ?? []).filter((item) => item.check === check)),
  })), [results]);

  const headline = report?.banner ? "This capture cannot be scored"
    : report && report.inventory.records === 0 ? "No telemetry records were found"
    : failed + passed === 0 ? "This capture could not decide any check"
    : failed === 0 ? `No gaps in ${passed} scored ${passed === 1 ? "check" : "checks"}`
    : `${failed} ${failed === 1 ? "gap" : "gaps"} in ${failed + passed} scored ${failed + passed === 1 ? "check" : "checks"}`;

  return (
    <Page current="home">
      <PageIntro title="Test your harness">
        Drop an OpenTelemetry capture from a coding agent. Btell runs 11 checks in your browser and shows the record behind each result.
      </PageIntro>
        <label
          className={`drop-zone${dragging ? " drop-zone-active" : ""}`}
          onDragOver={(event) => { event.preventDefault(); setDragging(true); }}
          onDragLeave={() => setDragging(false)}
          onDrop={(event) => {
            event.preventDefault();
            setDragging(false);
            const items = [...event.dataTransfer.items];
            const entries = items.map((item) => item.webkitGetAsEntry?.()).filter(Boolean) as FileSystemEntry[];
            if (entries.some((entry) => entry.isDirectory)) {
              const single = entries.length === 1;
              void run(async () => (await Promise.all(entries.map((entry) => readEntry(entry)))).flat(),
                single ? entries[0].name : `${entries.length} items`, single ? entries[0].name : ".");
              return;
            }
            importList(event.dataTransfer.files);
          }}
        >
          <FileUp size={28} aria-hidden="true" />
          <span className="drop-zone-title">Drop a capture here</span>
          <span className="drop-zone-copy">OTLP JSON, a zip, or a folder of captures. The file stays in your browser.</span>
          <span className="button button-primary">Choose a file</span>
          <input className="sr-only" type="file" multiple accept=".json,.jsonl,.ndjson,.zip,application/json,application/zip" onChange={(event) => {
            importList(event.target.files ?? undefined);
            event.target.value = "";
          }} />
        </label>
        <div className="page-actions">
          <label className="button">
            Choose a folder
            <input className="sr-only" type="file" multiple {...{ webkitdirectory: "", directory: "" }} onChange={(event) => {
              importList(event.target.files ?? undefined);
              event.target.value = "";
            }} />
          </label>
          <Button disabled={busy} onClick={loadExample}>Try the Codex CLI example</Button>
        </div>
        {busy && <p className="evidence-loading" role="status">Checking {label}…</p>}
        {!results && !busy && (
          <ol className="drop-steps">
            <li className="drop-step"><strong>1. Export telemetry</strong><span>Save collector output as OTLP JSON, or record Btell's scripted tests with their meta.json files.</span></li>
            <li className="drop-step"><strong>2. Drop the file</strong><span>The checks run in this browser. Nothing is uploaded.</span></li>
            <li className="drop-step"><strong>3. Read the report</strong><span>Each result shows the deciding record. Gaps include a suggested fix.</span></li>
          </ol>
        )}
        {error && <p className="evidence-error" role="alert">{error}</p>}
        {results && report && (
          <section className="drop-results" aria-live="polite">
            <p className="report-meta">Checks version {report.checks_version} · Detected: {detectedLabel(report.detected)}</p>
            {report.banner && <p className="convention-banner" role="status">{report.banner}</p>}
            <h2>{headline}</h2>
            <div className="report-summary">
              <span className="report-stat">{failed} {failed === 1 ? "gap" : "gaps"}</span>
              <span className="report-stat">{passed} passed</span>
              <span className="report-stat">{unscored} not scored</span>
              {broken > 0 && <span className="report-stat">{broken} failed to load</span>}
            </div>
            <p>{label}. {report.inventory.records === 0 ? "Choose a file that contains OTLP JSON." : "A check is scored only when the capture holds enough evidence to decide it."}</p>
            {report.inventory.records > 0 && (
              <section className="report-inventory">
                <h3>Fields in this capture</h3>
                <p className="small-note">{report.inventory.records} {report.inventory.records === 1 ? "record" : "records"}, {report.inventory.operation_records} from model or tool calls.</p>
                {report.inventory.missing.length > 0 && <p>Not found: {report.inventory.missing.join(", ")}</p>}
                {report.inventory.found.length > 0 && <p className="small-note">Found: {report.inventory.found.map((item) => `${item.name} (${item.records})`).join(", ")}</p>}
              </section>
            )}
            {needed.length > 0 && (
              <section className="report-inventory">
                <h3>What the unscored checks need</h3>
                <ul>
                  {needed.map((scenario) => <li key={scenario}>{sentence(scenario.replace(/^needs /, ""))}</li>)}
                </ul>
                <p className="small-note">
                  Some checks need to know what really happened. <a href="https://github.com/ParthKadam11/Btell#record-your-own-captures" target="_blank" rel="noreferrer">Record the scripted tests</a> and include each meta.json.
                </p>
              </section>
            )}
            {report.inventory.records > 0 && !report.banner && groups.map((group) => (
              <section key={group.title} className="report-group">
                <h3>{group.title}</h3>
                {group.rows.map((row) => (
                  <article className="report-card" key={row.check}>
                    <div className="report-card-head">
                      <h4>{checkTitle(row.check)}</h4>
                      <VerdictBadge verdict={row.verdict} />
                    </div>
                    <p>{sentence(row.evidence.observed)}</p>
                    {row.evidence.excerpt && <p className="evidence-reason"><code dir="ltr">{row.evidence.excerpt}</code></p>}
                    {row.evidence.span_name && (
                      <p className="small-note">
                        {row.evidence.record_kind ? sentence(row.evidence.record_kind).slice(0, -1) : "Record"}: <code dir="ltr">{row.evidence.span_name}</code>
                        {row.evidence.span_id ? <> · <code dir="ltr">{row.evidence.span_id}</code></> : null}
                        {row.capture && row.capture !== target ? <> · <code dir="ltr">{row.capture}</code></> : null}
                      </p>
                    )}
                    {row.evidence.note && <p className="small-note">{row.evidence.note}</p>}
                    {row.fix && <p><strong>Suggested fix:</strong> {sentence(row.fix)}</p>}
                    <div className="report-command">
                      <code dir="ltr">{checkCommand(target, row.check)}</code>
                      <Button size="small" onClick={() => {
                        void navigator.clipboard.writeText(checkCommand(target, row.check)).then(() => setCopied(row.check), () => setCopied(""));
                      }}>{copied === row.check ? "Copied" : "Copy command"}</Button>
                    </div>
                  </article>
                ))}
              </section>
            ))}
            <p className="drop-next">
              The published results for the four tested agents are in the <a href={matrixPath}>results matrix</a>.
            </p>
          </section>
        )}
    </Page>
  );
}
