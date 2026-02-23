package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// StreamLine represents a single NDJSON line from `claude -p --verbose --output-format stream-json`.
// Lines with Type "assistant" carry messages with tool_use content blocks.
// The final line with Type "result" contains the same fields as ClaudeEnvelope.
type StreamLine struct {
	Type    string          `json:"type"` // "system", "assistant", "user", "result"
	Message json.RawMessage `json:"message"`

	// result fields (same as ClaudeEnvelope):
	Subtype          string          `json:"subtype"`
	IsError          bool            `json:"is_error"`
	Result           string          `json:"result"`
	StructuredOutput json.RawMessage `json:"structured_output"`
}

// AssistantMessage is the parsed content of a StreamLine.Message for "assistant" lines.
type AssistantMessage struct {
	Content []ContentBlock `json:"content"`
}

// ContentBlock describes a content block within an assistant message.
type ContentBlock struct {
	Type  string          `json:"type"`  // "tool_use", "text"
	Name  string          `json:"name"`  // tool name for tool_use blocks (e.g., "Read", "Edit", "Grep")
	Text  string          `json:"text"`  // text content for text blocks
	Input json.RawMessage `json:"input"` // tool arguments for tool_use blocks
}

// ProgressFunc is called for each content block in assistant messages during streaming.
type ProgressFunc func(block ContentBlock)

// TextProgress returns a ProgressFunc that writes human-readable progress to w.
func TextProgress(w io.Writer) ProgressFunc {
	return func(block ContentBlock) {
		switch block.Type {
		case "tool_use":
			if block.Name != "" {
				fmt.Fprintf(w, "    %s\n", toolSummary(block))
			}
		case "text":
			if block.Text != "" {
				fmt.Fprintf(w, "    %s\n", block.Text)
			}
		}
	}
}

// JSONProgress returns a ProgressFunc that emits NDJSON events to w.
func JSONProgress(w io.Writer) ProgressFunc {
	return func(block ContentBlock) {
		switch block.Type {
		case "tool_use":
			if block.Name != "" {
				json.NewEncoder(w).Encode(map[string]interface{}{
					"type":    "tool_use",
					"tool":    block.Name,
					"summary": toolSummary(block),
				})
			}
		case "text":
			if block.Text != "" {
				json.NewEncoder(w).Encode(map[string]interface{}{
					"type": "assistant_text",
					"text": block.Text,
				})
			}
		}
	}
}

// processReviewStream reads NDJSON from reader, reports progress via onProgress,
// and returns the parsed ReviewResult from the final result line.
func processReviewStream(reader io.Reader, onProgress ProgressFunc) (*ReviewResult, error) {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024) // 10MB max line

	var resultLine *StreamLine

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var sl StreamLine
		if err := json.Unmarshal(line, &sl); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: skipping unparseable stream line: %s\n", string(line))
			continue
		}

		switch sl.Type {
		case "assistant":
			emitProgress(sl.Message, onProgress)
		case "result":
			resultLine = &sl
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("reading stream: %w", err)
	}

	if resultLine == nil {
		return nil, fmt.Errorf("stream ended without a result line")
	}

	if resultLine.IsError {
		return nil, fmt.Errorf("claude returned error: %s", resultLine.Result)
	}

	if len(resultLine.StructuredOutput) == 0 || string(resultLine.StructuredOutput) == "null" {
		return nil, fmt.Errorf("claude response has no structured_output field")
	}

	var result ReviewResult
	if err := json.Unmarshal(resultLine.StructuredOutput, &result); err != nil {
		return nil, fmt.Errorf("parsing structured_output: %w", err)
	}
	return &result, nil
}

// processFixStream reads NDJSON from reader, reports progress via onProgress,
// and checks the final result line for errors.
func processFixStream(reader io.Reader, onProgress ProgressFunc) error {
	scanner := bufio.NewScanner(reader)
	scanner.Buffer(make([]byte, 0, 1024*1024), 10*1024*1024) // 10MB max line

	var resultLine *StreamLine

	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}

		var sl StreamLine
		if err := json.Unmarshal(line, &sl); err != nil {
			fmt.Fprintf(os.Stderr, "Warning: skipping unparseable stream line: %s\n", string(line))
			continue
		}

		switch sl.Type {
		case "assistant":
			emitProgress(sl.Message, onProgress)
		case "result":
			resultLine = &sl
		}
	}

	if err := scanner.Err(); err != nil {
		return fmt.Errorf("reading stream: %w", err)
	}

	if resultLine == nil {
		return fmt.Errorf("stream ended without a result line")
	}

	if resultLine.IsError {
		return fmt.Errorf("claude returned error: %s", resultLine.Result)
	}

	return nil
}

// toolSummary returns a short one-line description of a tool_use block,
// including key arguments when available (e.g. "Read: main.go").
func toolSummary(block ContentBlock) string {
	if len(block.Input) == 0 {
		return block.Name
	}

	var fields map[string]json.RawMessage
	if err := json.Unmarshal(block.Input, &fields); err != nil {
		return block.Name
	}

	str := func(key string) string {
		raw, ok := fields[key]
		if !ok {
			return ""
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return ""
		}
		return s
	}

	switch block.Name {
	case "Read", "Edit", "Write":
		if fp := str("file_path"); fp != "" {
			return fmt.Sprintf("%s: %s", block.Name, fp)
		}
	case "Glob":
		if p := str("pattern"); p != "" {
			return fmt.Sprintf("%s: %s", block.Name, p)
		}
	case "Grep":
		pattern := str("pattern")
		if pattern == "" {
			break
		}
		suffix := ""
		if g := str("glob"); g != "" {
			suffix = " in " + g
		} else if p := str("path"); p != "" {
			suffix = " in " + p
		}
		return fmt.Sprintf(`%s: "%s"%s`, block.Name, pattern, suffix)
	case "Bash":
		if cmd := str("command"); cmd != "" {
			if len(cmd) > 60 {
				cmd = cmd[:57] + "..."
			}
			return fmt.Sprintf("%s: %s", block.Name, cmd)
		}
	case "Task":
		if p := str("prompt"); p != "" {
			if len(p) > 60 {
				p = p[:57] + "..."
			}
			return fmt.Sprintf("%s: %s", block.Name, p)
		}
	}

	return block.Name
}

// emitProgress extracts content blocks from assistant messages and calls
// onProgress for each tool_use or text block.
func emitProgress(messageJSON json.RawMessage, onProgress ProgressFunc) {
	if len(messageJSON) == 0 || onProgress == nil {
		return
	}

	var msg AssistantMessage
	if err := json.Unmarshal(messageJSON, &msg); err != nil {
		return
	}

	for _, block := range msg.Content {
		onProgress(block)
	}
}
