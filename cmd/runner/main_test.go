package main

import (
	"os"
	"testing"

	"github.com/ParthKadam11/Btell/internal/matrix"
)

func TestMissingCapturesAreNeverDecided(t *testing.T) {
	t.Chdir(t.TempDir())
	err := os.MkdirAll("checks", 0o750)
	if err != nil {
		t.Fatal(err)
	}
	err = os.WriteFile("checks/test.yaml", []byte("id: denied-as-executed\ngap: test\nsource: test\n"), 0o600)
	if err != nil {
		t.Fatal(err)
	}
	err = run([]string{"matrix"})
	if err != nil {
		t.Fatal(err)
	}
	contents, err := os.ReadFile(resultsPath)
	if err != nil {
		t.Fatal(err)
	}
	rows, err := decodeMatrix(contents)
	if err != nil {
		t.Fatal(err)
	}
	if len(rows) != len(agents) {
		t.Fatalf("rows = %d, want %d", len(rows), len(agents))
	}
	for _, row := range rows {
		if row.Verdict != matrix.VerdictCaptureFailed {
			t.Fatalf("row without a capture was decided: %+v", row)
		}
	}
	if run([]string{"matrix", "--require-complete"}) == nil {
		t.Fatal("incomplete matrix was accepted")
	}
}

func TestOnlyOptionalChecksMayStayUndecided(t *testing.T) {
	var row matrixRow
	row.Check, row.Verdict = matrix.CheckCostSourceUnmarked, matrix.VerdictNotEvaluated
	err := requireComplete([]matrixRow{row})
	if err != nil {
		t.Fatal(err)
	}
	row.Check = matrix.CheckUsageDoubleCounted
	if requireComplete([]matrixRow{row}) == nil {
		t.Fatal("undecided required check was accepted")
	}
}
