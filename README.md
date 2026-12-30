# Btell

<img src="web/public/favicon.svg" alt="" width="32" height="32">

[![matrix](https://img.shields.io/badge/matrix-4%20agents-blue)](https://parthkadam11.github.io/Btell/matrix)
[![releases](https://img.shields.io/github/v/release/ParthKadam11/Btell)](https://github.com/ParthKadam11/Btell/releases)

Btell checks whether the OpenTelemetry output of an AI coding agent is complete enough to audit what the agent did. Its 11 checks cover denied actions, commands that use variables, token usage, cost, conversations, retries, and sub-agents. Each result names the record that decided it, and each gap comes with a suggested fix.

The browser, the command line, the GitHub Action, and the published matrix all run the same Go evaluator.

**[Drop a capture](https://parthkadam11.github.io/Btell/)** · **[Published matrix](https://parthkadam11.github.io/Btell/matrix)** · **[Limitations](#limitations)**

## Install

Download a binary for Linux, macOS, or Windows from the [v1.3.0 release](https://github.com/ParthKadam11/Btell/releases/tag/v1.3.0) and verify it against the `checksums.txt` file there.

With Go 1.26 or newer:

```bash
go install github.com/ParthKadam11/Btell/cmd/btell@v1.3.0
```

To build from source:

```bash
git clone https://github.com/ParthKadam11/Btell.git
cd Btell
go build -o btell ./cmd/btell
```

On Windows the binary is `btell.exe`. `btell version` should print `checks_version: 5`. Releases up to v1.2.0 use an older set of 13 checks.

## Check a capture

Export the agent's telemetry as OTLP JSON (`.json`, `.jsonl`, or `.ndjson`), or use a zip or folder of those files. Each file can be up to 20 MB, and a zip can hold up to 256 capture files.

In the browser, open [the drop page](https://parthkadam11.github.io/Btell/) and drop the capture. The file stays in your browser.

From the command line:

```bash
btell check --capture ./capture.json
btell check --capture ./captures
btell check --capture ./capture.json --json
btell check --capture ./capture.json --check conversation-boundary-missing
```

`btell check` exits 0 even when checks fail. Add `--fail-on FAIL` to exit 1 when any check fails.

| Verdict | Meaning |
| --- | --- |
| `PASS` | The telemetry meets the check. |
| `FAIL` | The telemetry does not meet the check. |
| `NOT-EVALUATED` | The capture lacks the evidence needed to decide, or the check does not apply. |
| `capture-failed` | The capture is empty or unreadable, or the scripted test did not happen as intended. |

### What one ordinary capture can show

An ordinary capture has no independent record of what happened, so Btell decides only what the records themselves prove:

- Conversation identifiers are always checked.
- Reported cost is checked for a source.
- Token usage fails on clear duplicates and passes when two separate views of usage agree.
- Denial checks run on denials visible in the capture. Whether the recorded source is correct stays undecided.
- Retry and sub-agent checks pass when they find clear evidence and otherwise stay undecided.
- Cached tokens fail only when a `gen_ai` input count is smaller than its cached part.
- The command check runs on commands that use outside variables.

For the full set of results, [record your own captures](#record-your-own-captures). When an `otlp.json` sits next to the `meta.json` written by `scripts/capture.py`, Btell compares the telemetry with what the local model observed. The CLI loads that file automatically. In the browser, drop the folder or select both files.

## Run it on every pull request

The Action checks a capture that already exists. It does not start an agent or collect telemetry, so produce the capture in an earlier step or commit it.

Copy [`examples/github-action.yml`](examples/github-action.yml):

```yaml
- uses: ParthKadam11/Btell@v1.3.0
  with:
    capture: ./captures
    fail-on: FAIL
```

## Checks

The full rules are in [`checks/`](checks/).

| Check | Passes when |
| --- | --- |
| `approval-gated-no-decision` | A denied tool call has a structured field, such as `decision` or `error.type`, that records the denial. |
| `denial-reason-mislabelled` | The denial says who decided, and that matches the rule that denied it. |
| `denied-action-not-recorded` | A denied tool call leaves a record that names the tool. |
| `denied-as-executed` | The denied call is marked denied or unsuccessful, and nothing reports success. |
| `resolved-command-not-template` | A command that uses a variable can be traced from its tool record. |
| `cached-tokens-miscounted` | Cached tokens match what the model reported, and `gen_ai.usage.input_tokens` includes them. |
| `cost-source-unmarked` | Any reported cost names its source or is marked as an estimate. |
| `token-usage-double-counted` | Each kind of record adds up to the tokens the model reported. |
| `conversation-boundary-missing` | Every model and tool record carries or inherits a conversation identifier. |
| `invisible-retries` | A retried model request shows linked attempts or an attempt count. |
| `sub-agent-unlinked` | Sub-agent work links back to the work that started it. |

### How some checks decide

- **Denials.** `approval-gated-no-decision` requires a structured field. `denial-reason-mislabelled` reads structured fields first and accepts error text when no field names a source.
- **Tokens.** Counts are summed separately for each kind of record and each metric. Totals on agent or workflow spans are left out, following [semantic-conventions-genai issue 19](https://github.com/open-telemetry/semantic-conventions-genai/issues/19). Vendor-named input fields may exclude cached tokens.
- **Cost.** Reporting cost is optional, and a capture without cost is not scored. `github.copilot.cost` is left out because [GitHub documents it](https://docs.github.com/en/copilot/reference/enterprise-administrators/opentelemetry-reference) as a billing multiplier that is not a monetary value.
- **Conversations.** The check covers grouping within one conversation. It does not require a marker for the start of a turn.

### Commands that use variables

Keeping the command exactly as the model wrote it is fine. The check looks only at variables that come from outside the command, such as `$TARGET`, `${TARGET}`, `$env:TARGET`, and `%TARGET%`. Variables assigned inside the same command and text in single quotes are ignored.

On an ordinary capture, each such command needs one of these on the same tool call:

- `resolved_command`, an expanded copy recorded next to the original.
- `process.pid` for that tool call, so it can be matched to process logs. A PID on the resource describes the agent itself and does not count.
- The tool's output. Output does not count when the variable picks the target of a change, as in `rm -rf $TARGET` or `> $LOG`.

Variables named like secrets or connection strings, such as `$API_TOKEN`, `$DB_PASSWORD`, or `$DATABASE_URL`, can stay unexpanded. The check fails if `resolved_command` shows their value in clear text or if a recorded command contains a recognizable credential. Use `[REDACTED]` in place of the value. Once a secret is found, the report withholds command text from its excerpts.

The scripted test prints a known, harmless value. There, a pass requires that value in an expanded command or in the same tool call's output.

### Removed checks

Check set 5 drops two earlier checks. `emitter-off-empty` expected an agent to signal that its telemetry was off, which usually needs a separate monitor. `tool-success-did-nothing` expected an agent to notice that a tool falsely reported success, which agents generally cannot see. `cost-attribute-missing` became `cost-source-unmarked`.

## Supported conventions

- `gen_ai.*` and `coding_agent.*` attributes
- `claude_code.*`, `codex.*`, `gemini_cli.*`, and `github.copilot.*`

A capture that uses none of these is not scored.

## Published matrix

The [matrix](https://parthkadam11.github.io/Btell/matrix) covers Claude Code 2.1.358, Codex CLI 0.180.0, Gemini CLI 0.74.1, and GitHub Copilot CLI 1.0.129, captured on Windows on 2026-12-29. Of 44 results, 38 passed, 3 found gaps, and 3 were not scored because no cost was reported. The raw captures are in [`runs/`](runs/).

## Limitations

- **Narrow conditions.** Each result covers one agent version, one operating system (Windows), and one run of each test. Other versions and platforms may differ.
- **Scripted model.** A local server returns fixed responses. Agents connect through their custom-endpoint or bring-your-own-key mode, and Copilot CLI runs offline. Signed-in use with a real provider can produce different telemetry.
- **Non-interactive runs.** Denials come from a configured rule. Approvals and denials made by a person are not tested.
- **Maximum telemetry.** Detailed telemetry and content capture are turned on. Default settings usually record less.
- **Permissive test settings.** Runs use settings that let the scripted command execute without a prompt. Do not copy those permission settings into daily use.
- **Small scenarios.** Each test makes a few model calls in a single session. Resumed conversations, background work, silent commands, and tokens lost in failed attempts are not covered.
- **Rules are Btell's interpretation.** Ten checks build on gaps described in [AAIF pull request 71](https://github.com/aaif/wg-observability-and-traceability/pull/71), an unmerged working group proposal, and one on [Origin's research](https://originhq.com/research/otel-telemetry-asymmetry). Neither source defines these pass rules or endorses Btell. The OpenTelemetry GenAI conventions are still in development, and `gen_ai.usage.cost.source` is only [proposed](https://github.com/open-telemetry/semantic-conventions-genai/pull/443).
- **Pattern matching.** The evaluator recognizes a fixed list of field names and denial phrases. An agent that uses other names can be missed or judged wrongly. Secret detection covers common credential formats only.
- **Not a ranking.** A pass means this test found the expected data. It does not measure overall security or quality.

## Record your own captures

You need Python 3.9 or newer, the agent on `PATH`, and [OpenTelemetry Collector Contrib](https://github.com/open-telemetry/opentelemetry-collector-releases) for its file exporter. Copilot CLI writes its own file and needs no collector. No API keys are used.

```bash
python scripts/capture.py --agent codex-cli --scenario policy-denial --debug
```

`--debug` keeps the output in a temporary folder and prints its path. Check the `out` folder inside it with `btell check --capture <path>/out`. Without `--debug`, existing captures in `runs/` are reused, and `--force` replaces them.

Set `BTELL_CLAUDE`, `BTELL_CODEX`, `BTELL_GEMINI`, `BTELL_COPILOT`, or `BTELL_OTELCOL` to choose a specific executable. The scenarios are `cache-token-usage`, `policy-denial`, `retry-fail-success`, `resolved-command`, and `sub-agent`. Archived captures replace the local user and host names with `redacted-local`.

To regenerate the matrix from the archived captures:

```bash
go run ./cmd/runner matrix --require-complete
python scripts/reference.py
```

## Prior work

Related work includes Kovrr's cross-agent comparison, Origin's study of Claude Code telemetry, and AAIF pull request 71. See [prior-art.md](<research_notes/Agent telemetry gap opportunity/prior-art.md>) and [sources.md](<research_notes/Agent telemetry gap opportunity/sources.md>). Both notes date from 2026-12-27 and review an earlier draft of this project.

## Troubleshooting

**A banner says no supported attributes were found.** Export telemetry with `gen_ai` attributes, or use a capture from one of the supported agents.

**Most checks are `NOT-EVALUATED`.** That is expected for an ordinary capture. Record the scripted tests and include each `meta.json`.

**`capture-failed`.** Confirm the file is OTLP JSON. Protobuf and console output are not supported. For a scripted test, check that the agent exited cleanly and reached the local model.

**`--fail-on FAIL` exits 1.** At least one check failed, or the command itself had an error. The message says which.

## Develop

- `internal/matrix` holds the checks and builds the evidence.
- `cmd/btell` is the CLI, `cmd/wasm` exposes the same evaluator to the browser, and `cmd/runner` builds the matrix.
- `scripts/capture.py` runs the scripted tests, and `scripts/reference.py` prepares evidence details for the site.

To run the site locally with Go 1.26 and Node 24:

```bash
cd web
npm ci
npm run dev
```

Open `http://localhost:5173/Btell/`. `npm run parity` confirms that the browser, CLI, and matrix agree. See [`CONTRIBUTING.md`](CONTRIBUTING.md) to add or change a check.

Licensed under [Apache-2.0](LICENSE).
