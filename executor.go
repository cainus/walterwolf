package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/shlex"
)

func init() {
	if !json.Valid([]byte(ReviewJSONSchema)) {
		panic("ReviewJSONSchema is not valid JSON")
	}
}

// MinClaudeCLIVersion is the minimum version of the claude CLI that is known
// to treat --allowedTools as a restrictive whitelist (not additive).
// Update this when verifying newer versions.
const MinClaudeCLIVersion = "2.0.0"

// MaxClaudeCLIVersion is the maximum version of the claude CLI that has been
// verified to treat --allowedTools as a restrictive whitelist.
const MaxClaudeCLIVersion = "2.1.50"

// checkClaudeCLIVersion verifies the installed claude CLI version is within
// the range that is known to treat --allowedTools as a restrictive whitelist.
// Returns an error if the version cannot be determined or is outside the
// verified range. Callers must treat the error as a hard failure to prevent
// running with --dangerously-skip-permissions when --allowedTools behavior
// has not been verified. Use --skip-version-check to override.
func checkClaudeCLIVersion() error {
	out, err := exec.Command(defaultClaudeCLIPath, "--version").Output()
	if err != nil {
		return fmt.Errorf("could not determine claude CLI version: %w", err)
	}
	version := strings.TrimSpace(string(out))
	// claude --version outputs something like "2.1.34 (Claude Code)"
	// Extract just the version number.
	if idx := strings.IndexByte(version, ' '); idx != -1 {
		version = version[:idx]
	}
	if version == "" {
		return fmt.Errorf("could not parse claude CLI version from output")
	}
	cmpMin, err := compareVersions(version, MinClaudeCLIVersion)
	if err != nil {
		return fmt.Errorf("comparing claude CLI version: %w", err)
	}
	if cmpMin < 0 {
		return fmt.Errorf("claude CLI version %s is older than minimum verified version %s; --allowedTools behavior may differ", version, MinClaudeCLIVersion)
	}
	cmpMax, err := compareVersions(version, MaxClaudeCLIVersion)
	if err != nil {
		return fmt.Errorf("comparing claude CLI version: %w", err)
	}
	if cmpMax > 0 {
		return fmt.Errorf("claude CLI version %s is newer than maximum verified version %s; --allowedTools behavior should be re-verified", version, MaxClaudeCLIVersion)
	}
	return nil
}

// compareVersions compares two semver-like version strings (e.g., "2.1.34").
// Returns -1 if a < b, 0 if a == b, 1 if a > b.
// Returns an error if any segment of either version string cannot be parsed as an integer.
func compareVersions(a, b string) (int, error) {
	aParts := strings.Split(a, ".")
	bParts := strings.Split(b, ".")
	for i := 0; i < len(aParts) || i < len(bParts); i++ {
		var aNum, bNum int
		if i < len(aParts) {
			val, err := strconv.Atoi(aParts[i])
			if err != nil {
				return 0, fmt.Errorf("cannot parse version segment %q in %q", aParts[i], a)
			}
			aNum = val
		}
		if i < len(bParts) {
			val, err := strconv.Atoi(bParts[i])
			if err != nil {
				return 0, fmt.Errorf("cannot parse version segment %q in %q", bParts[i], b)
			}
			bNum = val
		}
		if aNum < bNum {
			return -1, nil
		}
		if aNum > bNum {
			return 1, nil
		}
	}
	return 0, nil
}

// DefaultCommandTimeout is the maximum time a single CLI invocation (review or fix)
// is allowed to run when the caller's context has no deadline.
const DefaultCommandTimeout = 30 * time.Minute

const ReviewJSONSchema = `{"type":"object","required":["issues","summary"],"properties":{"issues":{"type":"array","items":{"type":"object","required":["level","file","description"],"properties":{"level":{"type":"string","enum":["critical","serious","minor","info"]},"file":{"type":"string"},"line":{"type":"integer"},"description":{"type":"string"}}}},"summary":{"type":"string"}}}`

const SafetyConstraints = `SAFETY CONSTRAINTS - You MUST follow these rules:
- NEVER run git push --force or git push -f
- NEVER use --no-verify on any git command
- NEVER commit directly to main or master branches
- NEVER delete branches without explicit user permission
- Leave all changes uncommitted unless explicitly told otherwise`

const DefaultReviewPrompt = `Perform a thorough code review of all source files in the current working directory. Examine:

1. **Critical issues**: Security vulnerabilities, data loss risks, crashes, race conditions, authentication/authorization flaws
2. **Serious issues**: Logic errors, resource leaks, unhandled errors, broken functionality, performance problems that affect correctness
3. **Minor issues**: Code style inconsistencies, missing documentation, suboptimal patterns, minor performance improvements
4. **Info**: Suggestions, best practice recommendations, potential future improvements

For each issue found, report the severity level, the file path, the line number (if applicable), and a clear description of the problem and how to fix it.

If the code is clean and has no issues, return an empty issues array with a summary confirming the code is clean.`

// MaxFixIssues is the maximum number of issues sent to Claude in a single Fix prompt
// to avoid exceeding CLI input limits.
const MaxFixIssues = 50

// defaultClaudeCLIPath is the default path to the claude CLI binary, resolved via PATH.
const defaultClaudeCLIPath = "claude"

// ReviewAllowedTools returns the list of tools Claude can use during review (read-only).
// It returns a fresh slice on each call to prevent callers from mutating shared state.
//
// TRUST ASSUMPTION: These tools are passed via --allowedTools alongside
// --dangerously-skip-permissions. The current claude CLI treats --allowedTools
// as a restrictive whitelist, meaning only the tools listed here are available.
// If a future claude CLI release changes --allowedTools to be additive (i.e.,
// grants the listed tools ON TOP of an unrestricted baseline), this would
// silently grant the subprocess full access. Any claude CLI upgrade should be
// verified against this assumption. checkClaudeCLIVersion() is called before
// first use to detect version changes.
//
// TOOL PATTERN SAFETY: The "Bash(git diff:*)" syntax is parsed by the claude
// CLI's --allowedTools logic, NOT by a shell. The "*" is a prefix match on the
// tool's argument string within the claude CLI's tool dispatch — it is NOT shell
// glob expansion. The claude CLI validates that the Bash tool invocation starts
// with "git diff" before allowing execution. Command chaining (e.g., "git diff; rm -rf /")
// is not possible because the CLI passes the entire argument as a single command
// to its Bash tool, which uses exec-style invocation, not sh -c. This has been
// verified for versions MinClaudeCLIVersion through MaxClaudeCLIVersion.
func ReviewAllowedTools() []string {
	return []string{
		"Read",
		"Glob",
		"Grep",
		"Bash(git diff:*)",
		"Bash(git log:*)",
		"Bash(git status:*)",
	}
}

// FixAllowedTools returns the list of tools Claude can use during fix (read-write).
// It returns a fresh slice on each call to prevent callers from mutating shared state.
//
// TRUST ASSUMPTION: Same as ReviewAllowedTools — see comment there.
func FixAllowedTools() []string {
	return []string{
		"Read",
		"Edit",
		"Write",
		"Glob",
		"Grep",
		"Bash(git diff:*)",
		"Bash(git log:*)",
		"Bash(git status:*)",
	}
}

type Executor interface {
	Review(ctx context.Context, dir string, prompt string) (*ReviewResult, error)
	Fix(ctx context.Context, dir string, issues []Issue) error
}

// ClaudeExecutor calls claude CLI for both review and fix.
type ClaudeExecutor struct {
	Output           io.Writer
	OnProgress       ProgressFunc
	SkipVersionCheck bool
	versionOnce      sync.Once
	versionErr       error
}

// withDefaultTimeout returns a context with DefaultCommandTimeout if the parent
// context has no deadline set. The caller must call the returned cancel function.
func withDefaultTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	if _, ok := ctx.Deadline(); ok {
		return context.WithCancel(ctx)
	}
	return context.WithTimeout(ctx, DefaultCommandTimeout)
}

// formatExecError extracts stderr from an *exec.ExitError to provide actionable
// diagnostic information when a command fails.
//
// This function is intended for use with cmd.Output() where cmd.Stderr is nil,
// so that Go auto-populates exec.ExitError.Stderr. It is used only by
// CommandExecutor.Review, which follows this pattern.
//
// ClaudeExecutor.Review and ClaudeExecutor.Fix use a different approach: they
// set cmd.Stderr to a custom writer and read stderr manually. Do not use
// formatExecError in those methods — exitErr.Stderr will be empty.
func formatExecError(err error, prefix string) error {
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		stderr := strings.TrimSpace(string(exitErr.Stderr))
		if stderr != "" {
			return fmt.Errorf("%s: %w\nstderr: %s", prefix, err, stderr)
		}
	}
	return fmt.Errorf("%s: %w", prefix, err)
}

func (e *ClaudeExecutor) ensureVersionChecked() error {
	e.versionOnce.Do(func() {
		e.versionErr = checkClaudeCLIVersion()
	})
	if e.versionErr != nil && !e.SkipVersionCheck {
		return fmt.Errorf("claude CLI version check failed: %w (use --skip-version-check to override)", e.versionErr)
	}
	return nil
}

func (e *ClaudeExecutor) Review(ctx context.Context, dir string, prompt string) (*ReviewResult, error) {
	if err := e.ensureVersionChecked(); err != nil {
		return nil, err
	}

	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()

	args := []string{
		"-p",
		"--verbose",
		"--output-format", "stream-json",
		"--json-schema", ReviewJSONSchema,
		"--append-system-prompt", SafetyConstraints,
		"--dangerously-skip-permissions",
		"--allowedTools", strings.Join(ReviewAllowedTools(), ","),
		"--", prompt,
	}

	cmd := exec.CommandContext(ctx, defaultClaudeCLIPath, args...)
	cmd.Dir = dir
	cmd.Env = minimalEnv("")

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("creating stdout pipe: %w", err)
	}

	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("starting claude review: %w", err)
	}

	result, streamErr := processReviewStream(stdout, e.OnProgress)

	// Drain any remaining stdout to prevent the child process from blocking
	// on a full pipe buffer, which would cause cmd.Wait() to hang.
	io.Copy(io.Discard, stdout)

	if waitErr := cmd.Wait(); waitErr != nil {
		stderr := strings.TrimSpace(stderrBuf.String())
		if streamErr != nil {
			if stderr != "" {
				return nil, fmt.Errorf("running claude review: %w\nprocess error: %v\nstderr: %s", streamErr, waitErr, stderr)
			}
			return nil, fmt.Errorf("running claude review: %w\nprocess error: %v", streamErr, waitErr)
		}
		if stderr != "" {
			return nil, fmt.Errorf("running claude review: %w\nstderr: %s", waitErr, stderr)
		}
		return nil, fmt.Errorf("running claude review: %w", waitErr)
	}

	if streamErr != nil {
		return nil, streamErr
	}
	return result, nil
}

func (e *ClaudeExecutor) Fix(ctx context.Context, dir string, issues []Issue) error {
	if err := e.ensureVersionChecked(); err != nil {
		return err
	}

	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()

	if len(issues) > MaxFixIssues {
		fmt.Fprintf(e.Output, "Warning: %d issues found but only the first %d will be fixed (MaxFixIssues=%d)\n",
			len(issues), MaxFixIssues, MaxFixIssues)
		issues = issues[:MaxFixIssues]
	}
	issuesJSON, err := json.Marshal(issues)
	if err != nil {
		return fmt.Errorf("marshaling issues: %w", err)
	}

	// Write issues to a temp file inside a private temp directory to avoid
	// exceeding OS argument length limits (e.g., ARG_MAX is 256KB on macOS)
	// and to prevent other users from observing review contents.
	tmpDir, err := os.MkdirTemp("", "walterwolf-*")
	if err != nil {
		return fmt.Errorf("creating temp directory for issues: %w", err)
	}
	defer os.RemoveAll(tmpDir)

	tmpPath := filepath.Join(tmpDir, "issues.json")
	if err := os.WriteFile(tmpPath, issuesJSON, 0600); err != nil {
		return fmt.Errorf("writing issues to temp file: %w", err)
	}

	absPath, err := filepath.Abs(tmpPath)
	if err != nil {
		return fmt.Errorf("resolving temp file path: %w", err)
	}

	prompt := "Fix the following code review issues. Leave all changes uncommitted. " +
		"Do not commit anything. " +
		"Read the issues from the JSON file path in the WALTERWOLF_ISSUES_FILE environment variable."
	args := []string{
		"-p",
		"--verbose",
		"--output-format", "stream-json",
		"--append-system-prompt", SafetyConstraints,
		"--dangerously-skip-permissions",
		"--allowedTools", strings.Join(FixAllowedTools(), ","),
		"--", prompt,
	}

	cmd := exec.CommandContext(ctx, defaultClaudeCLIPath, args...)
	cmd.Dir = dir
	cmd.Env = minimalEnv(absPath)

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return fmt.Errorf("creating stdout pipe: %w", err)
	}

	var stderrBuf bytes.Buffer
	cmd.Stderr = &stderrBuf

	if err := cmd.Start(); err != nil {
		return fmt.Errorf("starting claude fix: %w", err)
	}

	streamErr := processFixStream(stdout, e.OnProgress)

	// Drain any remaining stdout to prevent the child process from blocking
	// on a full pipe buffer, which would cause cmd.Wait() to hang.
	io.Copy(io.Discard, stdout)

	if waitErr := cmd.Wait(); waitErr != nil {
		stderr := strings.TrimSpace(stderrBuf.String())
		if streamErr != nil {
			if stderr != "" {
				return fmt.Errorf("running claude fix: %w\nprocess error: %v\nstderr: %s", streamErr, waitErr, stderr)
			}
			return fmt.Errorf("running claude fix: %w\nprocess error: %v", streamErr, waitErr)
		}
		if stderr != "" {
			return fmt.Errorf("running claude fix: %w\nstderr: %s", waitErr, stderr)
		}
		return fmt.Errorf("running claude fix: %w", waitErr)
	}

	return streamErr
}

// CommandExecutor runs a user-specified shell command for review and delegates
// fix to ClaudeExecutor.
//
// SECURITY NOTE: The Command field is parsed using shell-word splitting
// (google/shlex) and executed via exec.Command (not via sh -c). This supports
// quoted arguments (e.g., paths with spaces) while avoiding full shell
// interpretation. The command comes from the .walterwolf config file in the
// project directory. Users should only run walterwolf in repositories they
// trust, as a malicious .walterwolf file could specify a harmful command.
//
// NOTE: The prompt parameter in Review is unused for CommandExecutor because the
// external command controls its own behavior. The prompt config option only
// affects ClaudeExecutor reviews.
type CommandExecutor struct {
	Command          string
	Output           io.Writer
	OnProgress       ProgressFunc
	SkipVersionCheck bool
}

func (e *CommandExecutor) Review(ctx context.Context, dir string, _ string) (*ReviewResult, error) {
	ctx, cancel := withDefaultTimeout(ctx)
	defer cancel()

	parts, err := shlex.Split(e.Command)
	if err != nil {
		return nil, fmt.Errorf("parsing review command: %w", err)
	}
	if len(parts) == 0 {
		return nil, fmt.Errorf("running review command: empty command")
	}
	cmd := exec.CommandContext(ctx, parts[0], parts[1:]...)
	cmd.Dir = dir
	// NOTE: cmd.Env is intentionally left unset (inherits parent environment).
	// Unlike ClaudeExecutor (which uses minimalEnv to sandbox the claude CLI),
	// CommandExecutor runs a user-specified command from the .walterwolf config.
	// The user chose this command and may need arbitrary env vars (e.g., linter
	// configs, language runtimes). Restricting the environment here would break
	// legitimate use cases. Users should only run walterwolf in trusted repos,
	// as a malicious .walterwolf config is already a trust boundary violation.
	output, err := cmd.Output()
	if err != nil {
		return nil, formatExecError(err, "running review command")
	}
	return ParseCommandReviewOutput(output)
}

func (e *CommandExecutor) Fix(ctx context.Context, dir string, issues []Issue) error {
	claude := &ClaudeExecutor{Output: e.Output, OnProgress: e.OnProgress, SkipVersionCheck: e.SkipVersionCheck}
	return claude.Fix(ctx, dir, issues)
}

// minimalEnv constructs a minimal environment for the claude CLI subprocess,
// passing only the variables it needs rather than the entire parent environment.
// This avoids leaking most secrets (tokens, credentials) from reaching child processes.
//
// SECURITY NOTE: ANTHROPIC_API_KEY must be passed through for the claude CLI to
// authenticate with the Anthropic API. This means the API key is accessible to the
// subprocess. The risk is mitigated by:
//   - --allowedTools restricts the subprocess to a small set of read/write tools
//   - Network access tools (WebFetch, etc.) are not in the allowed list
//   - The subprocess cannot exfiltrate the key without network tools
//
// If the --allowedTools whitelist is ever compromised (see TRUST ASSUMPTION in
// ReviewAllowedTools), the API key would be at risk of exfiltration. The version
// check in checkClaudeCLIVersion() provides an early warning if the CLI changes.
func minimalEnv(issuesFile string) []string {
	// Variables needed for basic process operation and the claude CLI.
	passthrough := []string{
		"PATH",
		"HOME",
		"USER",
		"SHELL",
		"TMPDIR",
		"LANG",
		"LC_ALL",
		"TERM",
		"XDG_CONFIG_HOME",
		"XDG_DATA_HOME",
		"XDG_STATE_HOME",
		"XDG_CACHE_HOME",
		"CLAUDE_CONFIG_DIR",
		"ANTHROPIC_API_KEY",
		// Proxy variables needed for corporate/enterprise environments.
		"HTTP_PROXY",
		"HTTPS_PROXY",
		"NO_PROXY",
		"http_proxy",
		"https_proxy",
		"no_proxy",
	}
	env := make([]string, 0, len(passthrough)+1)
	for _, key := range passthrough {
		if val, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+val)
		}
	}
	if issuesFile != "" {
		env = append(env, "WALTERWOLF_ISSUES_FILE="+issuesFile)
	}
	return env
}


func NewExecutor(cfg Config, w io.Writer, onProgress ProgressFunc, skipVersionCheck bool) Executor {
	if cfg.Command != "" {
		return &CommandExecutor{Command: cfg.Command, Output: w, OnProgress: onProgress, SkipVersionCheck: skipVersionCheck}
	}
	return &ClaudeExecutor{Output: w, OnProgress: onProgress, SkipVersionCheck: skipVersionCheck}
}

func ReviewPrompt(cfg Config) string {
	if cfg.Prompt != "" {
		return cfg.Prompt
	}
	return DefaultReviewPrompt
}
