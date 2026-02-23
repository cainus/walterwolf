package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"
	"time"
)

func main() {
	runOnce := flag.Bool("run-once", false, "Run exactly one iteration (review + fix), no confirmation pass")
	dryRun := flag.Bool("dry-run", false, "Review only, never fix")
	jsonOutput := flag.Bool("json", false, "Output NDJSON progress events")
	maxMinutes := flag.Int("max-minutes", 0, "Stop after this many minutes (0 = no limit)")
	skipVersionCheck := flag.Bool("skip-version-check", false, "Skip claude CLI version verification (unsafe: allows unverified --allowedTools behavior)")
	flag.Parse()

	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error getting working directory: %v\n", err)
		os.Exit(1)
	}

	cfg, err := LoadConfig(dir)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error loading config: %v\n", err)
		os.Exit(1)
	}

	w := os.Stdout
	var onProgress ProgressFunc
	if *jsonOutput {
		onProgress = JSONProgress(w)
	} else {
		onProgress = TextProgress(w)
	}

	executor := NewExecutor(cfg, w, onProgress, *skipVersionCheck)
	prompt := ReviewPrompt(cfg)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if !*jsonOutput {
		PrintBanner(w)
	}

	var deadline time.Time
	if *maxMinutes > 0 {
		deadline = time.Now().Add(time.Duration(*maxMinutes) * time.Minute)
	}

	result := RunLoop(ctx, LoopOptions{
		Dir:      dir,
		Prompt:   prompt,
		Executor: executor,
		Output:   w,
		RunOnce:  *runOnce,
		DryRun:   *dryRun,
		JSON:     *jsonOutput,
		Deadline: deadline,
	})

	if !*jsonOutput {
		PrintDone(w)
	}

	if result.Error != nil {
		os.Exit(1)
	}
	if result.TimeLimitExceeded {
		os.Exit(3)
	}
	if !result.Clean {
		os.Exit(2)
	}
}
