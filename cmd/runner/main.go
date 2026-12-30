// Command runner builds the published matrix from archived captures.
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"strings"

	"github.com/ParthKadam11/Btell/internal/checks"
	"github.com/ParthKadam11/Btell/internal/matrix"
)

var (
	errUsage            = errors.New("usage: runner matrix [--require-complete]")
	errIncompleteMatrix = errors.New("matrix contains rows without a PASS or FAIL verdict")
	errUnknownCheck     = errors.New("check has no evaluator")
)

const (
	matrixDirMode  = 0o750
	matrixFileMode = 0o600
	resultsPath    = "site/results.json"
)

var agents = []string{"claude-code", "codex-cli", "gemini-cli", "copilot-cli"}

type matrixRow struct {
	Agent        string          `json:"agent"`
	AgentVersion string          `json:"agent_version,omitempty"`
	Check        string          `json:"check"`
	Verdict      matrix.Verdict  `json:"verdict"`
	Capture      string          `json:"capture,omitempty"`
	Reason       string          `json:"reason,omitempty"`
	Evidence     matrix.Evidence `json:"evidence"`
	Fix          string          `json:"fix,omitempty"`
	Proof        *matrix.Proof   `json:"proof,omitempty"`
	Reproduce    string          `json:"reproduce,omitempty"`
}

func main() {
	err := run(os.Args[1:])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	command := strings.Join(args, " ")
	if command != "matrix" && command != "matrix --require-complete" {
		return errUsage
	}
	rows, err := buildMatrix()
	if err != nil {
		return err
	}
	err = writeMatrix(rows)
	if err != nil {
		return err
	}
	if command != "matrix" {
		return requireComplete(rows)
	}
	return nil
}

func buildMatrix() ([]matrixRow, error) {
	loaded, err := checks.LoadAll("checks")
	if err != nil {
		return nil, err
	}
	rows := make([]matrixRow, 0, len(loaded)*len(agents))
	for _, check := range loaded {
		if matrix.ScenarioFor(check.ID) == "" {
			return nil, fmt.Errorf("%w: %s", errUnknownCheck, check.ID)
		}
		for _, agent := range agents {
			rows = append(rows, buildRow(agent, check.ID))
		}
	}
	return rows, nil
}

func readRun(name string) []byte {
	root, err := os.OpenRoot("runs")
	if err != nil {
		return nil
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(strings.TrimPrefix(name, "runs/"))
	if err != nil {
		return nil
	}
	return data
}

func buildRow(agent, check string) matrixRow {
	scenario := matrix.ScenarioFor(check)
	dir := path.Join("runs", agent, scenario)
	capturePath, metaPath := dir+"/otlp.json", dir+"/meta.json"
	row := matrixRow{
		Agent: agent, Check: check, Verdict: matrix.VerdictCaptureFailed, Capture: capturePath,
		Reproduce: fmt.Sprintf("python scripts/capture.py --agent %s --scenario %s --force", agent, scenario),
	}
	row.Evidence.Expected = matrix.ExpectedLine(check)
	metaData := readRun(metaPath)
	meta, ok := matrix.ParseMetadata(metaData)
	if !ok || meta.Agent != agent || meta.Scenario != scenario {
		row.Reason = "capture metadata is missing or does not match this agent and scenario"
		row.Evidence.Observed = row.Reason
		return row
	}
	row.AgentVersion = meta.AgentVersion
	got, proof := matrix.EvaluateWithProof([]matrix.OwnFile{{Path: capturePath, Data: readRun(capturePath)}, {Path: metaPath, Data: metaData}}, check)
	row.Verdict, row.Reason, row.Evidence, row.Fix, row.Proof = got.Verdict, got.Evidence.Observed, got.Evidence, got.Fix, proof
	return row
}

func writeMatrix(rows []matrixRow) error {
	err := os.MkdirAll("site", matrixDirMode)
	if err != nil {
		return fmt.Errorf("create site directory: %w", err)
	}
	data, err := json.MarshalIndent(encodeMatrix(rows), "", " ")
	if err != nil {
		return fmt.Errorf("encode results: %w", err)
	}
	err = os.WriteFile(resultsPath, append(data, '\n'), matrixFileMode)
	if err != nil {
		return fmt.Errorf("write results: %w", err)
	}
	return nil
}

func requireComplete(rows []matrixRow) error {
	var incomplete []string
	for _, row := range rows {
		decided := row.Verdict == matrix.VerdictPass || row.Verdict == matrix.VerdictFail
		optional := row.Verdict == matrix.VerdictNotEvaluated && matrix.Optional(row.Check)
		if !decided && !optional {
			incomplete = append(incomplete, fmt.Sprintf("%s/%s=%s", row.Agent, row.Check, row.Verdict))
		}
	}
	if len(rows) == 0 || len(incomplete) > 0 {
		return fmt.Errorf("%w: %s", errIncompleteMatrix, strings.Join(incomplete, ", "))
	}
	return nil
}
