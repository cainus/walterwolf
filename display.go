package main

import (
	"fmt"
	"io"
	"strings"
)

const WolfBanner = `
 ▄▀▄   ▄▀▄    walterwolf
 █ ▀▄▄▄▀ █    ══════════
 ▀█ ▀ ▀ █▀    Code Review Assistant
  █▄ ▄ ▄█
   ▀▀▄▀▀
     ▀`

func PrintBanner(w io.Writer) {
	fmt.Fprintln(w, WolfBanner)
	fmt.Fprintln(w)
}

func PrintIterationHeader(w io.Writer, iteration, maxIterations int) {
	fmt.Fprintf(w, "── Iteration %d/%d ──\n", iteration, maxIterations)
}

func PrintFinalReportHeader(w io.Writer) {
	fmt.Fprintln(w, "── Final Review ──")
}

func PrintReviewStart(w io.Writer) {
	fmt.Fprintln(w, "  Reviewing code...")
}

func PrintReviewResult(w io.Writer, result *ReviewResult) {
	counts := result.CountByLevel()
	fmt.Fprintf(w, "  Issues: %d critical, %d serious, %d minor, %d info\n",
		counts[LevelCritical], counts[LevelSerious], counts[LevelMinor], counts[LevelInfo])
	if result.Summary != "" {
		fmt.Fprintf(w, "  Summary: %s\n", result.Summary)
	}
}

func PrintCleanReview(w io.Writer, isConfirmation bool) {
	if isConfirmation {
		fmt.Fprintln(w, "  ✓ Confirmation pass: still clean. Done!")
	} else {
		fmt.Fprintln(w, "  ✓ Clean review. Running confirmation pass...")
	}
}

func PrintFixStart(w io.Writer, count int) {
	fmt.Fprintf(w, "  Fixing %d critical/serious issue(s)...\n", count)
}

func PrintFixDone(w io.Writer) {
	fmt.Fprintln(w, "  Fixes applied (uncommitted).")
}

func PrintReportOnly(w io.Writer, result *ReviewResult) {
	fmt.Fprintf(w, "\n── Final Report (issues remain after %d iterations) ──\n", MaxIterations)
	for _, issue := range result.Issues {
		loc := issue.File
		if issue.Line > 0 {
			loc = fmt.Sprintf("%s:%d", issue.File, issue.Line)
		}
		fmt.Fprintf(w, "  [%s] %s: %s\n",
			strings.ToUpper(issue.Level), loc, issue.Description)
	}
	fmt.Fprintf(w, "\n  Summary: %s\n", result.Summary)
}

func PrintTimeLimitExceeded(w io.Writer) {
	fmt.Fprintln(w, "  Time limit exceeded. Stopping.")
}

func PrintDryRunSkip(w io.Writer) {
	fmt.Fprintln(w, "  (dry-run: skipping fixes)")
}

func PrintWarning(w io.Writer, msg string) {
	fmt.Fprintf(w, "  WARNING: %s\n", msg)
}

func PrintError(w io.Writer, msg string) {
	fmt.Fprintf(w, "  ERROR: %s\n", msg)
}

func PrintDone(w io.Writer) {
	fmt.Fprintln(w, "\nDone.")
}
