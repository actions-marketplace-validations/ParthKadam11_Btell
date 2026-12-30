// Runs the WebAssembly evaluator used by the site and compares it with the published matrix and the CLI.
import { spawnSync } from "node:child_process";
import { readdirSync, readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const build = join(root, "web", "public", "evaluator");
createRequire(import.meta.url)(join(build, "wasm_exec.js"));
const runtime = new globalThis.Go();
const { instance } = await WebAssembly.instantiate(readFileSync(join(build, "btell.wasm")), runtime.importObject);
runtime.run(instance);

const published = JSON.parse(readFileSync(join(root, "site", "results.json"), "utf8"));
let drift = 0;
const differ = (...parts) => { console.error(...parts); drift += 1; };

for (const agent of new Set(published.results.map((row) => row.agent))) {
  const base = join(root, "runs", agent);
  const files = readdirSync(base).flatMap((scenario) => ["otlp.json", "meta.json"].map((name) => ({
    path: `${scenario}/${name}`,
    text: readFileSync(join(base, scenario, name), "utf8"),
  })));
  const browser = JSON.parse(globalThis.btellEvaluate(JSON.stringify(files)));
  const proc = spawnSync("go", ["run", "./cmd/btell", "check", "--capture", `runs/${agent}`, "--json"], { cwd: root, encoding: "utf8" });
  if (proc.status !== 0) throw new Error(proc.stderr || `btell check failed for ${agent}`);
  if (JSON.stringify(browser) !== JSON.stringify(JSON.parse(proc.stdout))) differ(agent, "browser and CLI reports differ");
  if (browser.checks_version !== published.checks_version) differ(agent, "checks version differs");
  const rows = published.results.filter((row) => row.agent === agent);
  if (rows.length !== browser.results.length) differ(agent, "number of checks differs");
  for (const row of rows) {
    const got = browser.results.find((item) => item.check === row.check);
    if (!got || got.verdict !== row.verdict || JSON.stringify(got.evidence) !== JSON.stringify(row.evidence)) {
      differ(agent, row.check, "browser", got?.verdict, "published", row.verdict);
    }
  }
}

if (drift) {
  console.error("parity drift", drift);
  process.exit(1);
}
console.log("browser, CLI, and published results match");
process.exit(0);
