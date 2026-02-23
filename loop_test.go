package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type mockExecutor struct {
	reviewResults []*ReviewResult
	reviewErrors  []error
	fixErrors     []error
	reviewCalls   int
	fixCalls      int
}

func (m *mockExecutor) Review(ctx context.Context, dir string, prompt string) (*ReviewResult, error) {
	i := m.reviewCalls
	m.reviewCalls++
	if i < len(m.reviewErrors) && m.reviewErrors[i] != nil {
		return nil, m.reviewErrors[i]
	}
	if i < len(m.reviewResults) {
		return m.reviewResults[i], nil
	}
	return &ReviewResult{Summary: "all clean"}, nil
}

func (m *mockExecutor) Fix(ctx context.Context, dir string, issues []Issue) error {
	i := m.fixCalls
	m.fixCalls++
	if i < len(m.fixErrors) && m.fixErrors[i] != nil {
		return m.fixErrors[i]
	}
	return nil
}

func cleanResult() *ReviewResult {
	return &ReviewResult{
		Issues:  []Issue{{Level: LevelInfo, File: "main.go", Description: "looks fine"}},
		Summary: "all clean",
	}
}

func dirtyResult() *ReviewResult {
	return &ReviewResult{
		Issues: []Issue{
			{Level: LevelCritical, File: "main.go", Line: 10, Description: "SQL injection"},
			{Level: LevelMinor, File: "utils.go", Description: "unused import"},
		},
		Summary: "found issues",
	}
}

func TestLoop_ImmediateCleanTwoPass(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{cleanResult(), cleanResult()},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
	})

	if !result.Clean {
		t.Error("expected clean result")
	}
	if result.Error != nil {
		t.Errorf("unexpected error: %v", result.Error)
	}
	if mock.reviewCalls != 2 {
		t.Errorf("expected 2 review calls, got %d", mock.reviewCalls)
	}
	if mock.fixCalls != 0 {
		t.Errorf("expected 0 fix calls, got %d", mock.fixCalls)
	}
	if result.TotalIterations != 2 {
		t.Errorf("expected 2 iterations, got %d", result.TotalIterations)
	}
}

func TestLoop_DirtyThenCleanThenClean(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{dirtyResult(), cleanResult(), cleanResult()},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
	})

	if !result.Clean {
		t.Error("expected clean result")
	}
	if mock.reviewCalls != 3 {
		t.Errorf("expected 3 review calls, got %d", mock.reviewCalls)
	}
	if mock.fixCalls != 1 {
		t.Errorf("expected 1 fix call, got %d", mock.fixCalls)
	}
	if result.TotalIterations != 3 {
		t.Errorf("expected 3 iterations, got %d", result.TotalIterations)
	}
}

func TestLoop_CleanThenDirtyResetsCounter(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{
			cleanResult(),  // iteration 1: clean, consecutiveClean=1
			dirtyResult(),  // iteration 2: dirty, resets counter, fix
			cleanResult(),  // iteration 3: clean, consecutiveClean=1
			cleanResult(),  // iteration 4: clean, consecutiveClean=2, done
		},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
	})

	if !result.Clean {
		t.Error("expected clean result")
	}
	if mock.reviewCalls != 4 {
		t.Errorf("expected 4 review calls, got %d", mock.reviewCalls)
	}
	if mock.fixCalls != 1 {
		t.Errorf("expected 1 fix call, got %d", mock.fixCalls)
	}
	if result.TotalIterations != 4 {
		t.Errorf("expected 4 iterations, got %d", result.TotalIterations)
	}
}

func TestLoop_ExhaustedIterationsReportOnly(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{
			dirtyResult(), // 1: dirty, fix
			dirtyResult(), // 2: dirty, fix
			dirtyResult(), // 3: dirty, fix
			dirtyResult(), // 4: dirty, fix
			dirtyResult(), // 5: dirty, fix
			dirtyResult(), // 6: report-only
		},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
	})

	if result.Clean {
		t.Error("expected dirty result")
	}
	if mock.reviewCalls != 6 {
		t.Errorf("expected 6 review calls, got %d", mock.reviewCalls)
	}
	if mock.fixCalls != 5 {
		t.Errorf("expected 5 fix calls, got %d", mock.fixCalls)
	}
	if result.TotalIterations != 6 {
		t.Errorf("expected 6 iterations, got %d", result.TotalIterations)
	}
}

func TestLoop_RunOnce_Dirty(t *testing.T) {
	mock := &mockExecutor{
		// First review finds issues, fix runs, second review confirms post-fix state
		reviewResults: []*ReviewResult{dirtyResult(), cleanResult()},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
		RunOnce:  true,
	})

	if !result.Clean {
		t.Error("expected clean result after post-fix review")
	}
	if mock.reviewCalls != 2 {
		t.Errorf("expected 2 review calls (initial + post-fix), got %d", mock.reviewCalls)
	}
	if mock.fixCalls != 1 {
		t.Errorf("expected 1 fix call, got %d", mock.fixCalls)
	}
	if result.TotalIterations != 2 {
		t.Errorf("expected 2 iterations, got %d", result.TotalIterations)
	}
}

func TestLoop_RunOnce_Clean(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{cleanResult()},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
		RunOnce:  true,
	})

	if !result.Clean {
		t.Error("expected clean result")
	}
	if mock.reviewCalls != 1 {
		t.Errorf("expected 1 review call, got %d", mock.reviewCalls)
	}
	if mock.fixCalls != 0 {
		t.Errorf("expected 0 fix calls, got %d", mock.fixCalls)
	}
}

func TestLoop_DryRun(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{dirtyResult()},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
		DryRun:   true,
	})

	if result.Clean {
		t.Error("expected dirty result")
	}
	if mock.reviewCalls != 1 {
		t.Errorf("expected 1 review call, got %d", mock.reviewCalls)
	}
	if mock.fixCalls != 0 {
		t.Errorf("expected 0 fix calls, got %d", mock.fixCalls)
	}
}

func TestLoop_ReviewError(t *testing.T) {
	mock := &mockExecutor{
		reviewErrors: []error{errors.New("claude failed")},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
	})

	if result.Error == nil {
		t.Fatal("expected error, got nil")
	}
	if mock.reviewCalls != 1 {
		t.Errorf("expected 1 review call, got %d", mock.reviewCalls)
	}
}

func TestLoop_FixError(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{dirtyResult()},
		fixErrors:     []error{errors.New("fix failed")},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
	})

	if result.Error == nil {
		t.Fatal("expected error, got nil")
	}
	if mock.fixCalls != 1 {
		t.Errorf("expected 1 fix call, got %d", mock.fixCalls)
	}
}

func TestLoop_DryRunRunOnce(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{dirtyResult()},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
		RunOnce:  true,
		DryRun:   true,
	})

	if result.Clean {
		t.Error("expected dirty result")
	}
	if mock.reviewCalls != 1 {
		t.Errorf("expected 1 review call, got %d", mock.reviewCalls)
	}
	if mock.fixCalls != 0 {
		t.Errorf("expected 0 fix calls, got %d", mock.fixCalls)
	}
}

// parseNDJSON parses newline-delimited JSON from a buffer into a slice of maps.
func parseNDJSON(t *testing.T, buf *bytes.Buffer) []map[string]interface{} {
	t.Helper()
	var events []map[string]interface{}
	scanner := bufio.NewScanner(buf)
	for scanner.Scan() {
		line := scanner.Text()
		if line == "" {
			continue
		}
		var event map[string]interface{}
		if err := json.Unmarshal([]byte(line), &event); err != nil {
			t.Fatalf("failed to parse JSON line %q: %v", line, err)
		}
		events = append(events, event)
	}
	return events
}

func TestLoop_JSON_DirtyThenClean(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{dirtyResult(), cleanResult(), cleanResult()},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
		JSON:     true,
	})

	if !result.Clean {
		t.Fatal("expected clean result")
	}
	if result.TotalIterations != 3 {
		t.Errorf("expected 3 iterations, got %d", result.TotalIterations)
	}

	events := parseNDJSON(t, &buf)

	// Expected sequence:
	// review_start(1), review_done(1,dirty), fix_start(1), fix_done(1),
	// review_start(2), review_done(2,clean),
	// review_start(3), review_done(3,clean), done
	expectedTypes := []string{
		"review_start", "review_done", "fix_start", "fix_done",
		"review_start", "review_done",
		"review_start", "review_done", "done",
	}
	if len(events) != len(expectedTypes) {
		t.Fatalf("expected %d events, got %d: %v", len(expectedTypes), len(events), events)
	}
	for i, expected := range expectedTypes {
		if events[i]["type"] != expected {
			t.Errorf("event %d: expected type %q, got %q", i, expected, events[i]["type"])
		}
	}

	// Check first review_done is dirty
	if events[1]["clean"] != false {
		t.Error("expected first review_done to be dirty")
	}
	// Check last done event
	if events[len(events)-1]["clean"] != true {
		t.Error("expected done event to be clean")
	}
}

func TestLoop_JSON_Error(t *testing.T) {
	mock := &mockExecutor{
		reviewErrors: []error{errors.New("claude failed: timeout")},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
		JSON:     true,
	})

	if result.Error == nil {
		t.Fatal("expected error, got nil")
	}

	events := parseNDJSON(t, &buf)

	// Expected: review_start, error
	if len(events) != 2 {
		t.Fatalf("expected 2 events, got %d: %v", len(events), events)
	}
	if events[0]["type"] != "review_start" {
		t.Errorf("expected review_start, got %q", events[0]["type"])
	}
	if events[1]["type"] != "error" {
		t.Errorf("expected error event, got %q", events[1]["type"])
	}
	if events[1]["message"] != "claude failed: timeout" {
		t.Errorf("expected error message 'claude failed: timeout', got %q", events[1]["message"])
	}
}

func TestLoop_JSON_ExhaustedIterations(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{
			dirtyResult(), // 1
			dirtyResult(), // 2
			dirtyResult(), // 3
			dirtyResult(), // 4
			dirtyResult(), // 5
			dirtyResult(), // 6: report-only
		},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
		JSON:     true,
	})

	if result.Clean {
		t.Error("expected dirty result")
	}
	if result.TotalIterations != 6 {
		t.Errorf("expected 6 iterations, got %d", result.TotalIterations)
	}

	events := parseNDJSON(t, &buf)

	// For each of iterations 1-5: review_start, review_done, fix_start, fix_done (4 events each = 20)
	// For iteration 6 (report-only): review_start, review_done, done (3 events)
	// Total: 23 events
	expectedCount := 5*4 + 3
	if len(events) != expectedCount {
		t.Fatalf("expected %d events, got %d", expectedCount, len(events))
	}

	// Verify first event
	if events[0]["type"] != "review_start" {
		t.Errorf("expected first event to be review_start, got %q", events[0]["type"])
	}

	// Verify last event is done with clean=false
	last := events[len(events)-1]
	if last["type"] != "done" {
		t.Errorf("expected last event to be done, got %q", last["type"])
	}
	if last["clean"] != false {
		t.Error("expected done event to have clean=false")
	}

	// Verify all review_done events are dirty
	for _, e := range events {
		if e["type"] == "review_done" && e["clean"] != false {
			t.Errorf("expected all review_done events to be dirty, got clean=true at iteration %v", e["iteration"])
		}
	}
}

func TestLoop_TimeLimitExceeded(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{
			dirtyResult(), dirtyResult(), dirtyResult(),
			dirtyResult(), dirtyResult(), dirtyResult(),
		},
	}
	var buf bytes.Buffer
	// Set deadline in the past so it triggers after the first fix.
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
		Deadline: time.Now().Add(-1 * time.Second),
	})

	if result.Clean {
		t.Error("expected dirty result")
	}
	if !result.TimeLimitExceeded {
		t.Error("expected TimeLimitExceeded to be true")
	}
	if result.Error != nil {
		t.Errorf("unexpected error: %v", result.Error)
	}
	// Should stop after first iteration (review + fix + time check)
	if mock.reviewCalls != 1 {
		t.Errorf("expected 1 review call, got %d", mock.reviewCalls)
	}
	if mock.fixCalls != 1 {
		t.Errorf("expected 1 fix call, got %d", mock.fixCalls)
	}
	if result.TotalIterations != 1 {
		t.Errorf("expected 1 iteration, got %d", result.TotalIterations)
	}
}

func TestLoop_TimeLimitNotExceeded(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{dirtyResult(), cleanResult(), cleanResult()},
	}
	var buf bytes.Buffer
	// Set deadline far in the future so it never triggers.
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
		Deadline: time.Now().Add(1 * time.Hour),
	})

	if !result.Clean {
		t.Error("expected clean result")
	}
	if result.TimeLimitExceeded {
		t.Error("expected TimeLimitExceeded to be false")
	}
	if mock.reviewCalls != 3 {
		t.Errorf("expected 3 review calls, got %d", mock.reviewCalls)
	}
}

func TestLoop_JSON_TimeLimitExceeded(t *testing.T) {
	mock := &mockExecutor{
		reviewResults: []*ReviewResult{
			dirtyResult(), dirtyResult(), dirtyResult(),
		},
	}
	var buf bytes.Buffer
	result := RunLoop(context.Background(), LoopOptions{
		Dir:      "/tmp",
		Prompt:   "review",
		Executor: mock,
		Output:   &buf,
		JSON:     true,
		Deadline: time.Now().Add(-1 * time.Second),
	})

	if !result.TimeLimitExceeded {
		t.Fatal("expected TimeLimitExceeded")
	}

	events := parseNDJSON(t, &buf)

	// Expected: review_start, review_done, fix_start, fix_done, time_limit_exceeded, done
	expectedTypes := []string{
		"review_start", "review_done", "fix_start", "fix_done",
		"time_limit_exceeded", "done",
	}
	if len(events) != len(expectedTypes) {
		t.Fatalf("expected %d events, got %d: %v", len(expectedTypes), len(events), events)
	}
	for i, expected := range expectedTypes {
		if events[i]["type"] != expected {
			t.Errorf("event %d: expected type %q, got %q", i, expected, events[i]["type"])
		}
	}
}
