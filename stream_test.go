package main

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestProcessReviewStream(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"system","subtype":"init","cwd":"/tmp"}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}`,
		`{"type":"user","message":{"role":"user","content":[{"tool_use_id":"123","type":"tool_result","content":"file contents"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Grep"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"analysis..."}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"done","structured_output":{"issues":[{"level":"critical","file":"main.go","description":"test issue"}],"summary":"found 1 issue"}}`,
	}, "\n")

	var buf bytes.Buffer
	result, err := processReviewStream(strings.NewReader(ndjson), TextProgress(&buf))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(result.Issues) != 1 {
		t.Fatalf("expected 1 issue, got %d", len(result.Issues))
	}
	if result.Issues[0].Level != "critical" {
		t.Errorf("expected critical, got %s", result.Issues[0].Level)
	}
	if result.Issues[0].File != "main.go" {
		t.Errorf("expected main.go, got %s", result.Issues[0].File)
	}
	if result.Summary != "found 1 issue" {
		t.Errorf("expected 'found 1 issue', got %q", result.Summary)
	}

	// Check progress output includes tool names and text
	output := buf.String()
	if !strings.Contains(output, "    Read\n") {
		t.Errorf("expected progress to contain '    Read', got %q", output)
	}
	if !strings.Contains(output, "    Grep\n") {
		t.Errorf("expected progress to contain '    Grep', got %q", output)
	}
	if !strings.Contains(output, "    analysis...\n") {
		t.Errorf("expected progress to contain assistant text '    analysis...', got %q", output)
	}
}

func TestProcessReviewStream_Error(t *testing.T) {
	ndjson := `{"type":"result","subtype":"error","is_error":true,"result":"something went wrong","structured_output":null}`

	_, err := processReviewStream(strings.NewReader(ndjson), nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "something went wrong") {
		t.Errorf("expected error message to contain 'something went wrong', got %q", err.Error())
	}
}

func TestProcessReviewStream_NoResult(t *testing.T) {
	ndjson := `{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}`

	_, err := processReviewStream(strings.NewReader(ndjson), nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "stream ended without a result line") {
		t.Errorf("expected 'stream ended without a result line', got %q", err.Error())
	}
}

func TestProcessFixStream(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Edit"}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Write"}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"fixes applied"}`,
	}, "\n")

	var buf bytes.Buffer
	err := processFixStream(strings.NewReader(ndjson), TextProgress(&buf))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "    Read\n") {
		t.Errorf("expected progress to contain '    Read', got %q", output)
	}
	if !strings.Contains(output, "    Edit\n") {
		t.Errorf("expected progress to contain '    Edit', got %q", output)
	}
	if !strings.Contains(output, "    Write\n") {
		t.Errorf("expected progress to contain '    Write', got %q", output)
	}
}

func TestProcessFixStream_Error(t *testing.T) {
	ndjson := `{"type":"result","subtype":"error","is_error":true,"result":"fix failed"}`

	err := processFixStream(strings.NewReader(ndjson), nil)
	if err == nil {
		t.Fatal("expected error, got nil")
	}
	if !strings.Contains(err.Error(), "fix failed") {
		t.Errorf("expected error message to contain 'fix failed', got %q", err.Error())
	}
}

func TestToolSummary(t *testing.T) {
	tests := []struct {
		name     string
		block    ContentBlock
		expected string
	}{
		{"Read with path", ContentBlock{Type: "tool_use", Name: "Read", Input: json.RawMessage(`{"file_path":"main.go"}`)}, "Read: main.go"},
		{"Edit with path", ContentBlock{Type: "tool_use", Name: "Edit", Input: json.RawMessage(`{"file_path":"stream.go","old_string":"x","new_string":"y"}`)}, "Edit: stream.go"},
		{"Write with path", ContentBlock{Type: "tool_use", Name: "Write", Input: json.RawMessage(`{"file_path":"new.go"}`)}, "Write: new.go"},
		{"Glob with pattern", ContentBlock{Type: "tool_use", Name: "Glob", Input: json.RawMessage(`{"pattern":"**/*.go"}`)}, "Glob: **/*.go"},
		{"Grep with pattern and glob", ContentBlock{Type: "tool_use", Name: "Grep", Input: json.RawMessage(`{"pattern":"SQL injection","glob":"*.go"}`)}, `Grep: "SQL injection" in *.go`},
		{"Grep with pattern and path", ContentBlock{Type: "tool_use", Name: "Grep", Input: json.RawMessage(`{"pattern":"TODO","path":"/src"}`)}, `Grep: "TODO" in /src`},
		{"Grep with pattern only", ContentBlock{Type: "tool_use", Name: "Grep", Input: json.RawMessage(`{"pattern":"TODO"}`)}, `Grep: "TODO"`},
		{"Bash with command", ContentBlock{Type: "tool_use", Name: "Bash", Input: json.RawMessage(`{"command":"go test ./..."}`)}, "Bash: go test ./..."},
		{"Bash truncates long command", ContentBlock{Type: "tool_use", Name: "Bash", Input: json.RawMessage(`{"command":"echo aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}`)}, "Bash: echo aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa..."},
		{"Task with prompt", ContentBlock{Type: "tool_use", Name: "Task", Input: json.RawMessage(`{"prompt":"Analyze this code"}`)}, "Task: Analyze this code"},
		{"Unknown tool", ContentBlock{Type: "tool_use", Name: "CustomTool", Input: json.RawMessage(`{"foo":"bar"}`)}, "CustomTool"},
		{"No input", ContentBlock{Type: "tool_use", Name: "Read"}, "Read"},
		{"Empty input", ContentBlock{Type: "tool_use", Name: "Read", Input: json.RawMessage(`{}`)}, "Read"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := toolSummary(tt.block)
			if got != tt.expected {
				t.Errorf("toolSummary() = %q, want %q", got, tt.expected)
			}
		})
	}
}

func TestProcessReviewStream_WithInputDetails(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","id":"1","input":{"file_path":"main.go"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Grep","id":"2","input":{"pattern":"TODO","glob":"*.go"}}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"done","structured_output":{"issues":[],"summary":"all clean"}}`,
	}, "\n")

	var buf bytes.Buffer
	_, err := processReviewStream(strings.NewReader(ndjson), TextProgress(&buf))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	output := buf.String()
	if !strings.Contains(output, "    Read: main.go\n") {
		t.Errorf("expected 'Read: main.go' in output, got %q", output)
	}
	if !strings.Contains(output, `    Grep: "TODO" in *.go`+"\n") {
		t.Errorf("expected 'Grep: \"TODO\" in *.go' in output, got %q", output)
	}
}

func TestJSONProgress(t *testing.T) {
	var buf bytes.Buffer
	progress := JSONProgress(&buf)

	progress(ContentBlock{Type: "tool_use", Name: "Read", Input: json.RawMessage(`{"file_path":"main.go"}`)})
	progress(ContentBlock{Type: "text", Text: "Checking for issues..."})
	progress(ContentBlock{Type: "tool_use", Name: "Grep", Input: json.RawMessage(`{"pattern":"TODO","glob":"*.go"}`)})

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("expected 3 NDJSON lines, got %d: %v", len(lines), lines)
	}

	// Parse and verify each event
	var event0 map[string]interface{}
	if err := json.Unmarshal([]byte(lines[0]), &event0); err != nil {
		t.Fatalf("failed to parse line 0: %v", err)
	}
	if event0["type"] != "tool_use" {
		t.Errorf("event 0: expected type tool_use, got %v", event0["type"])
	}
	if event0["tool"] != "Read" {
		t.Errorf("event 0: expected tool Read, got %v", event0["tool"])
	}
	if event0["summary"] != "Read: main.go" {
		t.Errorf("event 0: expected summary 'Read: main.go', got %v", event0["summary"])
	}

	var event1 map[string]interface{}
	if err := json.Unmarshal([]byte(lines[1]), &event1); err != nil {
		t.Fatalf("failed to parse line 1: %v", err)
	}
	if event1["type"] != "assistant_text" {
		t.Errorf("event 1: expected type assistant_text, got %v", event1["type"])
	}
	if event1["text"] != "Checking for issues..." {
		t.Errorf("event 1: expected text 'Checking for issues...', got %v", event1["text"])
	}

	var event2 map[string]interface{}
	if err := json.Unmarshal([]byte(lines[2]), &event2); err != nil {
		t.Fatalf("failed to parse line 2: %v", err)
	}
	if event2["type"] != "tool_use" {
		t.Errorf("event 2: expected type tool_use, got %v", event2["type"])
	}
	if event2["summary"] != `Grep: "TODO" in *.go` {
		t.Errorf("event 2: expected summary 'Grep: \"TODO\" in *.go', got %v", event2["summary"])
	}
}

func TestProcessReviewStream_JSONProgress(t *testing.T) {
	ndjson := strings.Join([]string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"Read","id":"1","input":{"file_path":"main.go"}}]}}`,
		`{"type":"assistant","message":{"content":[{"type":"text","text":"Looks good so far."}]}}`,
		`{"type":"result","subtype":"success","is_error":false,"result":"done","structured_output":{"issues":[],"summary":"all clean"}}`,
	}, "\n")

	var buf bytes.Buffer
	result, err := processReviewStream(strings.NewReader(ndjson), JSONProgress(&buf))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if result.Summary != "all clean" {
		t.Errorf("expected 'all clean', got %q", result.Summary)
	}

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 2 {
		t.Fatalf("expected 2 NDJSON lines, got %d: %v", len(lines), lines)
	}

	var event0 map[string]interface{}
	json.Unmarshal([]byte(lines[0]), &event0)
	if event0["type"] != "tool_use" {
		t.Errorf("event 0: expected type tool_use, got %v", event0["type"])
	}

	var event1 map[string]interface{}
	json.Unmarshal([]byte(lines[1]), &event1)
	if event1["type"] != "assistant_text" {
		t.Errorf("event 1: expected type assistant_text, got %v", event1["type"])
	}
	if event1["text"] != "Looks good so far." {
		t.Errorf("event 1: expected text 'Looks good so far.', got %v", event1["text"])
	}
}
