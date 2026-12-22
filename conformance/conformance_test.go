package conformance_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/concertalis/config/conformance"
)

func TestAll(t *testing.T) {
	t.Parallel()

	conformance.All(t)
}

func TestConfigModuleIsFrameworkFree(t *testing.T) {
	t.Parallel()

	if err := conformance.FrameworkFree(".."); err != nil {
		t.Fatal(err)
	}
}

func TestFrameworkFreeRejectsFrameworkDistribution(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	mod := "module example.com/adapter\n\ngo 1.27\n\nrequire github.com/concertalis/concertalis v0.1.0\n"
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte(mod), 0o600); err != nil {
		t.Fatalf("write go.mod: %v", err)
	}
	if err := conformance.FrameworkFree(dir); err == nil {
		t.Fatal("FrameworkFree accepted a module that requires the framework distribution")
	}
}

func TestReportCollectsFailures(t *testing.T) {
	t.Parallel()

	report := &conformance.Report{}
	report.Errorf("first")
	report.Errorf("second")
	if err := report.Err(); err == nil {
		t.Fatal("report.Err returned nil after failures")
	}
	empty := &conformance.Report{}
	if err := empty.Err(); err != nil {
		t.Fatalf("empty report.Err = %v, want nil", err)
	}
}
