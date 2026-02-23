package main

import (
	"io"
	"testing"
)

func TestNewExecutor_DefaultClaude(t *testing.T) {
	cfg := Config{}
	exec := NewExecutor(cfg, io.Discard, nil, false)
	if _, ok := exec.(*ClaudeExecutor); !ok {
		t.Errorf("expected *ClaudeExecutor, got %T", exec)
	}
}

func TestNewExecutor_CustomCommand(t *testing.T) {
	cfg := Config{Command: "golangci-lint run"}
	exec := NewExecutor(cfg, io.Discard, nil, false)
	if _, ok := exec.(*CommandExecutor); !ok {
		t.Errorf("expected *CommandExecutor, got %T", exec)
	}
}

func TestNewExecutor_SkipVersionCheck(t *testing.T) {
	cfg := Config{}
	exec := NewExecutor(cfg, io.Discard, nil, true)
	ce, ok := exec.(*ClaudeExecutor)
	if !ok {
		t.Fatalf("expected *ClaudeExecutor, got %T", exec)
	}
	if !ce.SkipVersionCheck {
		t.Error("expected SkipVersionCheck to be true")
	}
}

func TestNewExecutor_CommandSkipVersionCheck(t *testing.T) {
	cfg := Config{Command: "golangci-lint run"}
	exec := NewExecutor(cfg, io.Discard, nil, true)
	ce, ok := exec.(*CommandExecutor)
	if !ok {
		t.Fatalf("expected *CommandExecutor, got %T", exec)
	}
	if !ce.SkipVersionCheck {
		t.Error("expected SkipVersionCheck to be true")
	}
}

func TestReviewPrompt_Default(t *testing.T) {
	cfg := Config{}
	prompt := ReviewPrompt(cfg)
	if prompt != DefaultReviewPrompt {
		t.Errorf("expected default prompt, got %q", prompt)
	}
}

func TestReviewPrompt_Custom(t *testing.T) {
	cfg := Config{Prompt: "check security only"}
	prompt := ReviewPrompt(cfg)
	if prompt != "check security only" {
		t.Errorf("expected custom prompt, got %q", prompt)
	}
}

func TestReviewPrompt_CommandIgnoresPrompt(t *testing.T) {
	cfg := Config{Prompt: "custom prompt", Command: "some command"}
	prompt := ReviewPrompt(cfg)
	// When command is set, prompt is still returned (used for fix step)
	if prompt != "custom prompt" {
		t.Errorf("expected custom prompt, got %q", prompt)
	}
}
