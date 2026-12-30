# Contributing a check

A check is a cited claim about coding-agent telemetry. It merges only when the YAML, the evaluator, and the archived evidence all agree.

## YAML shape

Add one file under `checks/`. The loader requires `id`, `gap`, and `source`.

```yaml
id: denied-action-not-recorded
gap: a denied action leaves no record
source: AAIF PR 71
applies_to: [span, log]
assert: |
  A denied tool call must leave a span or log record that names the tool.
evidence: tool call record + the tool call the stub model requested
```

- `id` is the stable check name used by the CLI, the matrix, and the site.
- `gap` is the failure the check looks for.
- `source` is the citation. A check without a citation does not merge.
- `applies_to` lists the record kinds the check reads.
- `assert` is the rule in plain language. The site shows it as the exact test criteria.
- `evidence` names what a reviewer should be able to see.

## Evidence requirement

Every published `PASS` or `FAIL` must come from an archived live capture under `runs/`. A missing or empty capture is `capture-failed`. Synthetic fixtures belong in unit tests only.

When an ordinary capture cannot prove the answer, return `NOT-EVALUATED`. A capture without a supported convention is never a `FAIL`.

## Implementation

1. Add the YAML file under `checks/`.
2. Add the check to the catalog in `internal/matrix/catalog.go` with its scenario, expected line, fix line, and evaluator.
3. Write the evaluator in `internal/matrix/`. Attach the records and fields it relied on, because the site displays exactly those.
4. Add passing and failing cases to `internal/matrix/evaluate_test.go`.
5. Add the wording to `scripts/reference.py` and to `guide.ts`, `capture.ts`, `shared.tsx`, and `reference.ts` in `web/src/`.
6. If the check needs a new scenario, add it to `scripts/capture.py` and validate its `meta.json` in `Metadata.problem` in `internal/matrix/evaluate.go`.

The browser runs the same Go code through `cmd/wasm`, so there is no second evaluator to update.

## Rule set version

Bump `ChecksVersion` in `internal/matrix/catalog.go` when a change alters how an existing capture is scored.

## Setup

Install Go 1.26.12, Node 24, and Python 3.9 or newer. `make tools` installs the lint tools. On Windows, the quality script is `scripts/check.ps1`, and the race detector needs a C compiler on `PATH`.

## Verify

```bash
go test ./...
go run ./cmd/runner matrix --require-complete
python scripts/reference.py
cd web
npm ci
npm run build
npm run parity
```

Use local stub models for captures. Do not call real-model APIs.
