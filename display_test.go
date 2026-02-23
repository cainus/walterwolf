package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestPrintBanner(t *testing.T) {
	var buf bytes.Buffer
	PrintBanner(&buf)
	output := buf.String()
	if !strings.Contains(output, "walterwolf") {
		t.Error("banner should contain 'walterwolf'")
	}
	if !strings.Contains(output, "▄▀▄") {
		t.Error("banner should contain wolf art")
	}
}

func TestPrintIterationHeader(t *testing.T) {
	var buf bytes.Buffer
	PrintIterationHeader(&buf, 3, 5)
	output := buf.String()
	if !strings.Contains(output, "3/5") {
		t.Errorf("expected iteration 3/5, got %q", output)
	}
}

func TestPrintReviewResult(t *testing.T) {
	var buf bytes.Buffer
	result := &ReviewResult{
		Issues: []Issue{
			{Level: LevelCritical, File: "a.go", Description: "bad"},
			{Level: LevelSerious, File: "b.go", Description: "bad"},
			{Level: LevelMinor, File: "c.go", Description: "meh"},
			{Level: LevelInfo, File: "d.go", Description: "ok"},
			{Level: LevelInfo, File: "e.go", Description: "ok"},
		},
		Summary: "several issues",
	}
	PrintReviewResult(&buf, result)
	output := buf.String()
	if !strings.Contains(output, "1 critical") {
		t.Errorf("expected 1 critical in output: %q", output)
	}
	if !strings.Contains(output, "1 serious") {
		t.Errorf("expected 1 serious in output: %q", output)
	}
	if !strings.Contains(output, "several issues") {
		t.Errorf("expected summary in output: %q", output)
	}
}

func TestPrintReportOnly(t *testing.T) {
	var buf bytes.Buffer
	result := &ReviewResult{
		Issues: []Issue{
			{Level: LevelCritical, File: "main.go", Line: 10, Description: "SQL injection"},
			{Level: LevelMinor, File: "utils.go", Description: "unused import"},
		},
		Summary: "issues remain",
	}
	PrintReportOnly(&buf, result)
	output := buf.String()
	if !strings.Contains(output, "Final Report") {
		t.Error("expected 'Final Report' in output")
	}
	if !strings.Contains(output, "main.go:10") {
		t.Error("expected file:line format for issue with line number")
	}
	if !strings.Contains(output, "[CRITICAL]") {
		t.Error("expected [CRITICAL] in output")
	}
	if !strings.Contains(output, "utils.go") {
		t.Error("expected file without line number")
	}
}

func TestPrintCleanReview_FirstPass(t *testing.T) {
	var buf bytes.Buffer
	PrintCleanReview(&buf, false)
	output := buf.String()
	if !strings.Contains(output, "confirmation") {
		t.Errorf("expected confirmation mention: %q", output)
	}
}

func TestPrintCleanReview_Confirmation(t *testing.T) {
	var buf bytes.Buffer
	PrintCleanReview(&buf, true)
	output := buf.String()
	if !strings.Contains(output, "Done!") {
		t.Errorf("expected 'Done!' in confirmation: %q", output)
	}
}

func TestPrintFixStart(t *testing.T) {
	var buf bytes.Buffer
	PrintFixStart(&buf, 3)
	output := buf.String()
	if !strings.Contains(output, "3") {
		t.Errorf("expected count in output: %q", output)
	}
}

func TestPrintDryRunSkip(t *testing.T) {
	var buf bytes.Buffer
	PrintDryRunSkip(&buf)
	output := buf.String()
	if !strings.Contains(output, "dry-run") {
		t.Errorf("expected dry-run mention: %q", output)
	}
}

func TestPrintTimeLimitExceeded(t *testing.T) {
	var buf bytes.Buffer
	PrintTimeLimitExceeded(&buf)
	output := buf.String()
	if !strings.Contains(output, "Time limit exceeded") {
		t.Errorf("expected time limit message: %q", output)
	}
}
