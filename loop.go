package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"time"
)

const (
	MaxIterations          = 5
	ConsecutiveCleanNeeded = 2
	// TotalPasses is MaxIterations plus the final report-only review pass.
	TotalPasses = MaxIterations + 1
)

type LoopOptions struct {
	Dir      string
	Prompt   string
	Executor Executor
	Output   io.Writer
	RunOnce  bool
	DryRun   bool
	JSON     bool
	Deadline time.Time // zero value means no limit
}

type LoopResult struct {
	TotalIterations   int
	FinalResult       *ReviewResult
	Clean             bool
	Error             error
	TimeLimitExceeded bool
}

// emitEvent writes a JSON-encoded event to the errWriter. Both marshaling errors
// (e.g., non-serializable values) and write errors (e.g., broken pipe) are captured
// in the errWriter so callers can check ew.writeErr() at strategic points.
func emitEvent(ew *errWriter, event map[string]interface{}) {
	if ew.err != nil {
		return
	}
	if err := json.NewEncoder(ew).Encode(event); err != nil {
		ew.err = err
	}
}

// errWriter wraps an io.Writer and captures the first write error encountered.
// Subsequent writes after an error are no-ops. This allows callers to check for
// write failures at strategic points rather than after every individual write.
type errWriter struct {
	w   io.Writer
	err error
}

func (ew *errWriter) Write(p []byte) (int, error) {
	if ew.err != nil {
		return 0, ew.err
	}
	n, err := ew.w.Write(p)
	if err != nil {
		ew.err = err
	}
	return n, err
}

// writeErr returns the first write error encountered, wrapped with context.
func (ew *errWriter) writeErr() error {
	if ew.err != nil {
		return fmt.Errorf("writing output: %w", ew.err)
	}
	return nil
}

func issueCounts(r *ReviewResult) map[string]int {
	counts := r.CountByLevel()
	// Ensure all four levels are present so the JSON is predictable.
	for _, lvl := range []string{LevelCritical, LevelSerious, LevelMinor, LevelInfo} {
		if _, ok := counts[lvl]; !ok {
			counts[lvl] = 0
		}
	}
	return counts
}

// loopState holds shared state for the review-fix loop, eliminating duplicated
// output logic between RunLoop and runOnce.
type loopState struct {
	ew   *errWriter
	w    io.Writer
	opts LoopOptions
}

// emitReviewStart emits the review_start event or prints the iteration header.
func (ls *loopState) emitReviewStart(iteration, max int) {
	if ls.opts.JSON {
		emitEvent(ls.ew, map[string]interface{}{"type": "review_start", "iteration": iteration, "max": max})
	} else {
		PrintIterationHeader(ls.w, iteration, max)
		PrintReviewStart(ls.w)
	}
}

// emitReviewError emits an error event or prints an error message.
func (ls *loopState) emitReviewError(iteration int, err error) {
	if ls.opts.JSON {
		emitEvent(ls.ew, map[string]interface{}{"type": "error", "iteration": iteration, "message": err.Error()})
	} else {
		PrintError(ls.w, err.Error())
	}
}

// emitReviewDone emits the review_done event or prints the review result.
func (ls *loopState) emitReviewDone(iteration int, result *ReviewResult, clean bool) {
	if ls.opts.JSON {
		emitEvent(ls.ew, map[string]interface{}{
			"type":      "review_done",
			"iteration": iteration,
			"issues":    issueCounts(result),
			"summary":   result.Summary,
			"clean":     clean,
		})
	} else {
		PrintReviewResult(ls.w, result)
	}
}

// emitDone emits the done event (JSON mode only).
func (ls *loopState) emitDone(clean bool, iterations int) {
	if ls.opts.JSON {
		emitEvent(ls.ew, map[string]interface{}{"type": "done", "clean": clean, "iterations": iterations})
	}
}

// emitFixStart emits the fix_start event or prints the fix start message.
func (ls *loopState) emitFixStart(iteration, count int) {
	if ls.opts.JSON {
		emitEvent(ls.ew, map[string]interface{}{"type": "fix_start", "iteration": iteration, "count": count})
	} else {
		PrintFixStart(ls.w, count)
	}
}

// emitTimeLimitExceeded emits the time_limit_exceeded event or prints a message.
func (ls *loopState) emitTimeLimitExceeded(iteration int) {
	if ls.opts.JSON {
		emitEvent(ls.ew, map[string]interface{}{"type": "time_limit_exceeded", "iteration": iteration})
	} else {
		PrintTimeLimitExceeded(ls.w)
	}
}

// emitWarning emits a warning event or prints a warning message.
func (ls *loopState) emitWarning(iteration int, msg string) {
	if ls.opts.JSON {
		emitEvent(ls.ew, map[string]interface{}{"type": "warning", "iteration": iteration, "message": msg})
	} else {
		PrintWarning(ls.w, msg)
	}
}

// emitFixDone emits the fix_done event or prints the fix done message.
func (ls *loopState) emitFixDone(iteration int) {
	if ls.opts.JSON {
		emitEvent(ls.ew, map[string]interface{}{"type": "fix_done", "iteration": iteration})
	} else {
		PrintFixDone(ls.w)
	}
}

func RunLoop(ctx context.Context, opts LoopOptions) LoopResult {
	if opts.RunOnce || opts.DryRun {
		return runOnce(ctx, opts)
	}

	ew := &errWriter{w: opts.Output}
	ls := &loopState{ew: ew, w: ew, opts: opts}
	consecutiveClean := 0
	iteration := 0
	var lastResult *ReviewResult

	for iteration < MaxIterations {
		// Exit promptly on context cancellation to avoid launching a CLI
		// invocation that will just fail.
		if ctx.Err() != nil {
			return LoopResult{TotalIterations: iteration, Error: ctx.Err()}
		}
		if err := ew.writeErr(); err != nil {
			return LoopResult{TotalIterations: iteration, Error: err}
		}
		iteration++

		ls.emitReviewStart(iteration, TotalPasses)

		result, err := opts.Executor.Review(ctx, opts.Dir, opts.Prompt)
		if err != nil {
			ls.emitReviewError(iteration, err)
			return LoopResult{TotalIterations: iteration, Error: err}
		}
		lastResult = result

		// A review is "clean" when it has no critical or serious issues.
		// Minor and info issues are reported but do not block the loop.
		// This definition is consistent with IsClean(), the final
		// report-only pass, and runOnce.
		cs := result.CriticalAndSerious()
		clean := result.IsClean()
		ls.emitReviewDone(iteration, result, clean)
		if err := ew.writeErr(); err != nil {
			return LoopResult{TotalIterations: iteration, Error: err}
		}

		if clean {
			consecutiveClean++
			if consecutiveClean >= ConsecutiveCleanNeeded {
				if !opts.JSON {
					PrintCleanReview(ls.w, true)
				}
				ls.emitDone(true, iteration)
				if err := ew.writeErr(); err != nil {
					return LoopResult{TotalIterations: iteration, Error: err}
				}
				return LoopResult{
					TotalIterations: iteration,
					FinalResult:     result,
					Clean:           true,
				}
			}
			if !opts.JSON {
				PrintCleanReview(ls.w, false)
			}
			continue
		}

		// Dirty review: reset counter
		consecutiveClean = 0

		if opts.DryRun {
			if !opts.JSON {
				PrintDryRunSkip(ls.w)
			}
			continue
		}

		ls.emitFixStart(iteration, len(cs))

		if err := opts.Executor.Fix(ctx, opts.Dir, cs); err != nil {
			ls.emitReviewError(iteration, err)
			return LoopResult{TotalIterations: iteration, Error: err}
		}

		ls.emitFixDone(iteration)
		if err := ew.writeErr(); err != nil {
			return LoopResult{TotalIterations: iteration, Error: err}
		}

		// Check time limit after fixes, before starting next round.
		if !opts.Deadline.IsZero() && time.Now().After(opts.Deadline) {
			ls.emitTimeLimitExceeded(iteration)
			ls.emitDone(false, iteration)
			if err := ew.writeErr(); err != nil {
				return LoopResult{TotalIterations: iteration, Error: err}
			}
			return LoopResult{
				TotalIterations:   iteration,
				FinalResult:       lastResult,
				Clean:             false,
				TimeLimitExceeded: true,
			}
		}
	}

	// Exhausted iterations: final report-only pass
	if ctx.Err() != nil {
		return LoopResult{TotalIterations: iteration, Error: ctx.Err()}
	}
	if err := ew.writeErr(); err != nil {
		return LoopResult{TotalIterations: iteration, Error: err}
	}
	iteration++

	ls.emitReviewStart(iteration, TotalPasses)

	result, err := opts.Executor.Review(ctx, opts.Dir, opts.Prompt)
	if err != nil {
		ls.emitReviewError(iteration, err)
		return LoopResult{TotalIterations: iteration, Error: err}
	}
	lastResult = result

	// Use the same clean definition as the main loop: no critical/serious issues.
	clean := result.IsClean()
	if clean {
		if !opts.JSON {
			PrintCleanReview(ls.w, true)
		}
		ls.emitReviewDone(iteration, result, true)
		ls.emitDone(true, iteration)
		if err := ew.writeErr(); err != nil {
			return LoopResult{TotalIterations: iteration, Error: err}
		}
		return LoopResult{
			TotalIterations: iteration,
			FinalResult:     result,
			Clean:           true,
		}
	}

	ls.emitReviewDone(iteration, result, false)
	ls.emitDone(false, iteration)
	if !opts.JSON {
		PrintReportOnly(ls.w, result)
	}
	if err := ew.writeErr(); err != nil {
		return LoopResult{TotalIterations: iteration, Error: err}
	}
	return LoopResult{
		TotalIterations: iteration,
		FinalResult:     lastResult,
		Clean:           false,
	}
}

// runOnce performs a single review-fix pass using the shared loopState helpers,
// avoiding duplication of the output and error-handling logic in RunLoop.
func runOnce(ctx context.Context, opts LoopOptions) LoopResult {
	ew := &errWriter{w: opts.Output}
	ls := &loopState{ew: ew, w: ew, opts: opts}

	ls.emitReviewStart(1, 1)

	result, err := opts.Executor.Review(ctx, opts.Dir, opts.Prompt)
	if err != nil {
		ls.emitReviewError(1, err)
		return LoopResult{TotalIterations: 1, Error: err}
	}

	// Use the same clean definition as RunLoop: no critical/serious issues.
	clean := result.IsClean()
	ls.emitReviewDone(1, result, clean)

	if clean {
		if !opts.JSON {
			PrintCleanReview(ls.w, true)
		}
		ls.emitDone(true, 1)
		if err := ew.writeErr(); err != nil {
			return LoopResult{TotalIterations: 1, Error: err}
		}
		return LoopResult{
			TotalIterations: 1,
			FinalResult:     result,
			Clean:           true,
		}
	}

	if opts.DryRun {
		if !opts.JSON {
			PrintDryRunSkip(ls.w)
		}
		ls.emitDone(false, 1)
		if err := ew.writeErr(); err != nil {
			return LoopResult{TotalIterations: 1, Error: err}
		}
		return LoopResult{
			TotalIterations: 1,
			FinalResult:     result,
			Clean:           false,
		}
	}

	cs := result.CriticalAndSerious()
	if len(cs) == 0 {
		ls.emitWarning(1, "review found issues but none matched critical/serious levels; no fixes will be attempted")
		ls.emitDone(false, 1)
		if err := ew.writeErr(); err != nil {
			return LoopResult{TotalIterations: 1, Error: err}
		}
		return LoopResult{
			TotalIterations: 1,
			FinalResult:     result,
			Clean:           false,
		}
	}

	ls.emitFixStart(1, len(cs))

	if err := opts.Executor.Fix(ctx, opts.Dir, cs); err != nil {
		ls.emitReviewError(1, err)
		return LoopResult{TotalIterations: 1, Error: err}
	}

	ls.emitFixDone(1)

	// Re-run review after fix so FinalResult reflects the post-fix state.
	// Without this, consumers of FinalResult would see stale pre-fix issues.
	ls.emitReviewStart(2, 2)
	postFixResult, err := opts.Executor.Review(ctx, opts.Dir, opts.Prompt)
	if err != nil {
		ls.emitReviewError(2, err)
		return LoopResult{TotalIterations: 2, Error: err}
	}
	postFixClean := postFixResult.IsClean()
	ls.emitReviewDone(2, postFixResult, postFixClean)
	ls.emitDone(postFixClean, 2)
	if err := ew.writeErr(); err != nil {
		return LoopResult{TotalIterations: 2, Error: err}
	}
	return LoopResult{
		TotalIterations: 2,
		FinalResult:     postFixResult,
		Clean:           postFixClean,
	}
}
