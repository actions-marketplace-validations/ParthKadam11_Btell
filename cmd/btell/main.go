// Command btell checks an OpenTelemetry capture against the Btell checks.
package main

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"runtime/debug"
	"strings"

	"github.com/ParthKadam11/Btell/internal/matrix"
)

// productVersion is set from the release tag at build time.
var productVersion = ""

func version() string {
	if productVersion != "" {
		return productVersion
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" && info.Main.Version != "(devel)" {
		return strings.TrimPrefix(info.Main.Version, "v")
	}
	return "dev"
}

var (
	errUsage        = errors.New("usage: btell check --capture <file-or-directory> [--check <id>] [--json] [--fail-on FAIL]\n       btell version")
	errUnknownCheck = errors.New("unknown check")
	errUnknownFail  = errors.New("unknown --fail-on value")
	errChecksFailed = errors.New("one or more checks failed")
	errNoCaptures   = errors.New("no .json, .jsonl, or .ndjson captures found")
	errZipPath      = errors.New("zip entry escapes the archive")
	errCaptureLarge = errors.New("capture is larger than 20 MB")
	errZipTooMany   = errors.New("zip contains more than 256 capture files")
)

const (
	maxCaptureBytes = 20 << 20
	maxZipFiles     = 256
)

func main() {
	err := run(os.Args[1:])
	if err != nil {
		_, _ = fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && (args[0] == "version" || args[0] == "--version" || args[0] == "-version") {
		_, err := fmt.Fprintf(os.Stdout, "btell %s\nchecks_version: %s\n", version(), matrix.ChecksVersion)
		return err
	}
	if len(args) == 0 || args[0] != "check" {
		return errUsage
	}
	flags := flag.NewFlagSet("check", flag.ContinueOnError)
	capture := flags.String("capture", "", "OTLP JSON file or directory of captures")
	checkID := flags.String("check", "", "optional check id")
	asJSON := flags.Bool("json", false, "print JSON results")
	failOn := flags.String("fail-on", "", "exit 1 when any result matches this verdict")
	err := flags.Parse(args[1:])
	if err != nil {
		return err
	}
	if *capture == "" {
		return errUsage
	}
	files, err := readCapture(*capture)
	if err != nil {
		return err
	}
	report := matrix.EvaluateOwnReport(files)
	if *checkID != "" {
		filtered := report.Results[:0]
		for _, result := range report.Results {
			if result.Check == *checkID {
				filtered = append(filtered, result)
			}
		}
		if len(filtered) == 0 {
			return fmt.Errorf("%w: %s", errUnknownCheck, *checkID)
		}
		report.Results = filtered
		report.NeededScenarios = nil
	}
	if *asJSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		err = encoder.Encode(report)
	} else {
		err = printReport(report)
	}
	if err != nil {
		return err
	}
	return failIfNeeded(report.Results, *failOn)
}

func printReport(report matrix.OwnReport) error {
	_, err := fmt.Fprintf(os.Stdout, "checks_version: %s\ndetected: %s\n", report.ChecksVersion, matrix.DetectedLabel(report.Detected))
	if err != nil {
		return err
	}
	_, err = fmt.Fprintf(os.Stdout, "inventory: %d records, %d operation records\n", report.Inventory.Records, report.Inventory.OperationRecords)
	if err != nil {
		return err
	}
	if len(report.Inventory.Missing) > 0 {
		_, err = fmt.Fprintf(os.Stdout, "missing_fields: %s\n", strings.Join(report.Inventory.Missing, ", "))
		if err != nil {
			return err
		}
	}
	if report.Banner != "" {
		_, err = fmt.Fprintln(os.Stdout, report.Banner)
		if err != nil {
			return err
		}
	}
	for _, result := range report.Results {
		line := fmt.Sprintf("%s %s\n  %s\n", result.Verdict, result.Check, result.Evidence.Observed)
		if result.Evidence.Note != "" {
			line += "  note: " + result.Evidence.Note + "\n"
		}
		if result.Fix != "" {
			line += "  fix: " + result.Fix + "\n"
		}
		_, printErr := fmt.Fprint(os.Stdout, line)
		if printErr != nil {
			return printErr
		}
	}
	if len(report.NeededScenarios) > 0 {
		_, err = fmt.Fprintln(os.Stdout, "needed_scenarios:")
		if err != nil {
			return err
		}
		for _, scenario := range report.NeededScenarios {
			_, err = fmt.Fprintf(os.Stdout, "  %s\n", scenario)
			if err != nil {
				return err
			}
		}
	}
	return nil
}

func failIfNeeded(results []matrix.OwnResult, failOn string) error {
	if failOn == "" {
		return nil
	}
	if !strings.EqualFold(failOn, string(matrix.VerdictFail)) {
		return fmt.Errorf("%w: %s", errUnknownFail, failOn)
	}
	for _, result := range results {
		if result.Verdict == matrix.VerdictFail {
			return errChecksFailed
		}
	}
	return nil
}

func readCapture(root string) ([]matrix.OwnFile, error) {
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		if strings.EqualFold(filepath.Ext(root), ".zip") {
			return readZip(root)
		}
		data, readErr := readUserFile(root)
		if readErr != nil {
			return nil, readErr
		}
		return withMetadata(root, data), nil
	}
	var files []matrix.OwnFile
	err = filepath.WalkDir(root, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return nil
		}
		name := entry.Name()
		if !captureName(name) {
			return nil
		}
		data, readErr := readUserFile(filePath)
		if readErr != nil {
			return readErr
		}
		relative, relErr := filepath.Rel(root, filePath)
		if relErr != nil {
			return relErr
		}
		files = append(files, matrix.OwnFile{Path: filepath.ToSlash(relative), Data: data})
		return nil
	})
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%w in %s", errNoCaptures, root)
	}
	return files, nil
}

// withMetadata adds the ground truth that a controlled capture keeps beside it.
func withMetadata(root string, data []byte) []matrix.OwnFile {
	files := []matrix.OwnFile{{Path: filepath.Base(root), Data: data}}
	if filepath.Base(root) != "otlp.json" {
		return files
	}
	meta, err := readUserFile(filepath.Join(filepath.Dir(root), "meta.json"))
	if _, ok := matrix.ParseMetadata(meta); err == nil && ok {
		files = append(files, matrix.OwnFile{Path: "meta.json", Data: meta})
	}
	return files
}

func captureName(name string) bool {
	lower := strings.ToLower(name)
	return strings.HasSuffix(lower, ".json") || strings.HasSuffix(lower, ".jsonl") || strings.HasSuffix(lower, ".ndjson")
}

func readZip(root string) ([]matrix.OwnFile, error) {
	reader, err := zip.OpenReader(root)
	if err != nil {
		return nil, err
	}
	defer func() { _ = reader.Close() }()
	var files []matrix.OwnFile
	for _, entry := range reader.File {
		if entry.FileInfo().IsDir() || !captureName(entry.Name) {
			continue
		}
		clean := path.Clean(strings.ReplaceAll(entry.Name, "\\", "/"))
		if clean == ".." || strings.HasPrefix(clean, "../") || path.IsAbs(clean) {
			return nil, fmt.Errorf("%w: %s", errZipPath, entry.Name)
		}
		opened, openErr := entry.Open()
		if openErr != nil {
			return nil, openErr
		}
		if entry.UncompressedSize64 > maxCaptureBytes {
			_ = opened.Close()
			return nil, fmt.Errorf("%w: %s", errCaptureLarge, clean)
		}
		data, readErr := io.ReadAll(io.LimitReader(opened, maxCaptureBytes+1))
		closeErr := opened.Close()
		if readErr != nil {
			return nil, readErr
		}
		if closeErr != nil {
			return nil, closeErr
		}
		if len(data) > maxCaptureBytes {
			return nil, fmt.Errorf("%w: %s", errCaptureLarge, clean)
		}
		files = append(files, matrix.OwnFile{Path: clean, Data: data})
		if len(files) > maxZipFiles {
			return nil, errZipTooMany
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("%w in %s", errNoCaptures, root)
	}
	return files, nil
}

func readUserFile(path string) ([]byte, error) {
	clean := filepath.Clean(path)
	abs, err := filepath.Abs(clean)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Dir(abs))
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	info, err := root.Stat(filepath.Base(abs))
	if err != nil {
		return nil, err
	}
	if info.Size() > maxCaptureBytes {
		return nil, fmt.Errorf("%w: %s", errCaptureLarge, path)
	}
	return root.ReadFile(filepath.Base(abs))
}
