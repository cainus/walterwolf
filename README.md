# walterwolf

![walterwolf](ww.jpg)

walterwolf is a command line utility that runs claude in a loop, doing a code review and fixing the items it finds in each iteration. It runs for 5 iterations or until there are 2 clean consecutive runs.

This is useful as a command line utility to force a clear, unbiased, unrushed context for each iteration to get the best criticisms and the best fixes. You can call it from a skill and get similar results though.

## Usage

```bash
walterwolf                    # Full review+fix loop (up to 5 iterations)
walterwolf --dry-run          # Review only, no fixes
walterwolf --run-once         # Single review+fix pass
walterwolf --json             # NDJSON progress events
walterwolf --max-minutes=10   # Stop after 10 minutes (exit code 3)
```

## Install

```bash
go install github.com/cainus/walterwolf@latest
```

## Configuration

Create a `.walterwolf` file (TOML) in your project root:

```toml
# Custom review prompt (optional)
prompt = "Focus on security vulnerabilities only"

# Use an external command for review instead of Claude (optional)
command = "golangci-lint run --out-format json"
```
