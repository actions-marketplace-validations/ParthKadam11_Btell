// Compiles the Go evaluator to WebAssembly so the browser runs the same checks as the CLI.
import { execFileSync } from "node:child_process";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const root = join(dirname(fileURLToPath(import.meta.url)), "..");
const out = join(root, "web", "public", "evaluator");
mkdirSync(out, { recursive: true });

const go = (args, env = {}) => execFileSync("go", args, { cwd: root, encoding: "utf8", env: { ...process.env, ...env }, stdio: ["ignore", "pipe", "inherit"] });
try {
  go(["build", "-trimpath", "-ldflags=-s -w", "-o", join(out, "btell.wasm"), "./cmd/wasm"], { GOOS: "js", GOARCH: "wasm", CGO_ENABLED: "0" });
} catch (error) {
  console.error("Building the browser evaluator needs Go 1.26 or later on PATH.");
  process.exit(1);
}
// Toolchain files in the module cache are read-only, so copy their contents only.
writeFileSync(join(out, "wasm_exec.js"), readFileSync(join(go(["env", "GOROOT"]).trim(), "lib", "wasm", "wasm_exec.js")));
