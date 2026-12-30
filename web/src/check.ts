import type { OwnFile, OwnResult } from "./types";

export type Inventory = {
  records: number;
  operation_records: number;
  found: { name: string; records: number }[];
  missing: string[];
};

export type OwnReport = {
  checks_version: string;
  detected: string[];
  banner?: string;
  inventory: Inventory;
  needed_scenarios?: string[];
  results: OwnResult[];
};

type GoRuntime = { importObject: WebAssembly.Imports; run(instance: WebAssembly.Instance): Promise<void> };
type Host = { Go?: new () => GoRuntime; btellEvaluate?: (input: string) => string };

const host = globalThis as unknown as Host;
const unavailable = "The checks could not be loaded. Reload the page and try again.";
let loading: Promise<void> | null = null;

function loadScript(src: string) {
  return new Promise<void>((resolve, reject) => {
    const script = document.createElement("script");
    script.src = src;
    script.onload = () => resolve();
    script.onerror = () => reject(new Error(unavailable));
    document.head.appendChild(script);
  });
}

// The browser runs the same Go evaluator as the CLI, compiled to WebAssembly.
async function load() {
  const base = `${import.meta.env.BASE_URL}evaluator/`;
  if (!host.Go) await loadScript(`${base}wasm_exec.js`);
  if (!host.Go) throw new Error(unavailable);
  const response = await fetch(`${base}btell.wasm`);
  if (!response.ok) throw new Error(unavailable);
  const runtime = new host.Go();
  const { instance } = await WebAssembly.instantiate(await response.arrayBuffer(), runtime.importObject);
  void runtime.run(instance);
}

export function isCaptureFile(path: string) {
  return /\.(json|jsonl|ndjson)$/i.test(path);
}

export async function evaluateReport(files: OwnFile[]): Promise<OwnReport> {
  loading ??= load().catch(() => {
    loading = null;
    throw new Error(unavailable);
  });
  await loading;
  const output = host.btellEvaluate?.(JSON.stringify(files));
  if (!output) throw new Error("The checks could not read this capture.");
  return JSON.parse(output) as OwnReport;
}

export function detectedLabel(detected: string[]) {
  return detected.length ? detected.join(", ") : "none";
}

export function checkCommand(target: string, check: string) {
  const quoted = /\s/.test(target) ? `"${target}"` : target;
  return `btell check --capture ${quoted} --check ${check}`;
}
