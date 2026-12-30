package checks_test

import (
	"testing"

	"github.com/ParthKadam11/Btell/internal/checks"
)

func TestLoadAllChecks(t *testing.T) {
	t.Parallel()

	loaded, err := checks.LoadAll("../../checks")
	if err != nil {
		t.Fatalf("LoadAll: %v", err)
	}
	if len(loaded) != 11 {
		t.Fatalf("loaded = %d, want 11", len(loaded))
	}
}
