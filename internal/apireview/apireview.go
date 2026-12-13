// Package apireview runs a code review of a pull request through the Anthropic Messages API. It
// sends a prompt and a system prompt, lets the model read a checkout through three read-only tools,
// and reports the outcome as one JSON object shaped like the result of `claude -p --output-format
// json`.
package apireview

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

const (
	defaultModel    = "claude-sonnet-5-5"
	defaultEffort   = "high"
	defaultTimeout  = 20 * time.Minute
	defaultMaxTurns = 60

	maxInputFileBytes = 4 << 20

	exitOK      = 0
	exitError   = 1
	exitTimeout = 124
)

const helpText = `usage: api-review --prompt-file <path> --system-file <path> [--model <id>] [--effort <level>]
                  [--timeout <duration>] [--max-turns <n>] [--root <dir>]

Reviews with the Anthropic Messages API: the prompt file is the user message, the system file the
system prompt (a leading YAML front matter block is dropped), and the model may read the files below
--root with three read-only tools. One JSON object goes to standard output. Exit status: 0 success,
1 error, 124 --timeout expired. Credentials come from the environment (ANTHROPIC_API_KEY, or the
ANTHROPIC_FEDERATION_RULE_ID, ANTHROPIC_ORGANIZATION_ID and ANTHROPIC_IDENTITY_TOKEN_FILE variables).
`

var efforts = []string{"low", "medium", "high", "xhigh", "max"}

type config struct {
	promptFile string
	systemFile string
	model      string
	effort     string
	timeout    time.Duration
	maxTurns   int
	root       string
}

// output is the JSON object printed on standard output.
type output struct {
	Type           string  `json:"type"`
	Subtype        string  `json:"subtype"`
	IsError        bool    `json:"is_error"`
	APIErrorStatus *int    `json:"api_error_status"`
	Result         string  `json:"result"`
	NumTurns       int     `json:"num_turns"`
	TotalCostUSD   float64 `json:"total_cost_usd"`
	Usage          usage   `json:"usage"`
}

// Main runs the command line and returns the exit status.
func Main(args []string, stdout, stderr io.Writer) int {
	cfg, err := parseFlags(args)
	if errors.Is(err, flag.ErrHelp) {
		_, _ = io.WriteString(stdout, helpText)
		return exitOK
	}
	if err != nil {
		return emit(stdout, stderr, output{Subtype: "error_during_execution", IsError: true, Result: err.Error()}, exitError)
	}
	ctx, cancel := context.WithTimeout(context.Background(), cfg.timeout)
	defer cancel()
	system, prompt, err := readPrompts(cfg)
	if err != nil {
		return emit(stdout, stderr, output{Subtype: "error_during_execution", IsError: true, Result: err.Error()}, exitError)
	}
	box, err := newConfiner(cfg.root)
	if err != nil {
		return emit(stdout, stderr, output{Subtype: "error_during_execution", IsError: true, Result: err.Error()}, exitError)
	}
	defer box.release()
	client := anthropic.NewClient()
	rep := newRunner(&client, cfg, box, system, prompt, stderr).run(ctx)
	return finish(ctx, stdout, stderr, cfg, rep)
}

func parseFlags(args []string) (config, error) {
	cfg := config{}
	fs := flag.NewFlagSet("api-review", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&cfg.promptFile, "prompt-file", "", "")
	fs.StringVar(&cfg.systemFile, "system-file", "", "")
	fs.StringVar(&cfg.model, "model", defaultModel, "")
	fs.StringVar(&cfg.effort, "effort", defaultEffort, "")
	fs.DurationVar(&cfg.timeout, "timeout", defaultTimeout, "")
	fs.IntVar(&cfg.maxTurns, "max-turns", defaultMaxTurns, "")
	fs.StringVar(&cfg.root, "root", ".", "")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return cfg, err
		}
		return cfg, fmt.Errorf("%w (see --help)", err)
	}
	switch {
	case fs.NArg() != 0:
		return cfg, fmt.Errorf("unexpected argument %q", fs.Arg(0))
	case cfg.promptFile == "" || cfg.systemFile == "":
		return cfg, errors.New("--prompt-file and --system-file are required")
	case !slices.Contains(efforts, cfg.effort):
		return cfg, fmt.Errorf("--effort is one of %s", strings.Join(efforts, ", "))
	case cfg.timeout <= 0:
		return cfg, errors.New("--timeout must be positive")
	case cfg.maxTurns < 1:
		return cfg, errors.New("--max-turns must be at least 1")
	}
	if _, err := priceFor(cfg.model); err != nil {
		return cfg, err
	}
	return cfg, nil
}

// readPrompts reads the two input files; the system prompt loses its front matter.
func readPrompts(cfg config) (system, prompt string, err error) {
	system, err = readText(cfg.systemFile)
	if err != nil {
		return "", "", err
	}
	system = stripFrontMatter(system)
	if strings.TrimSpace(system) == "" {
		return "", "", fmt.Errorf("%s: the system prompt is empty", cfg.systemFile)
	}
	prompt, err = readText(cfg.promptFile)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(prompt) == "" {
		return "", "", fmt.Errorf("%s: the prompt is empty", cfg.promptFile)
	}
	return system, prompt, nil
}

func readText(path string) (string, error) {
	f, err := os.Open(filepath.Clean(path))
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxInputFileBytes+1))
	if err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if len(data) > maxInputFileBytes {
		return "", fmt.Errorf("%s is over %d MiB", path, maxInputFileBytes>>20)
	}
	return string(data), nil
}

// finish prints the report of a run and returns the exit status.
func finish(ctx context.Context, stdout, stderr io.Writer, cfg config, rep runReport) int {
	out := output{
		Type:         "result",
		Subtype:      "success",
		Result:       rep.text,
		NumTurns:     rep.turns,
		TotalCostUSD: rep.cost,
		Usage:        rep.usage,
	}
	if rep.err == nil {
		return emit(stdout, stderr, out, exitOK)
	}
	out.IsError = true
	out.Subtype = "error_during_execution"
	code := exitError
	var apiErr *anthropic.Error
	switch {
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		out.Result = fmt.Sprintf("timed out after %s", cfg.timeout)
		code = exitTimeout
	case errors.As(rep.err, &apiErr):
		status := apiErr.StatusCode
		out.APIErrorStatus = &status
		out.Result = apiErr.Message
		if out.Result == "" {
			out.Result = apiErr.Error()
		}
	default:
		out.Result = rep.err.Error()
		if errors.Is(rep.err, errMaxTurns) {
			out.Subtype = "error_max_turns"
		}
	}
	return emit(stdout, stderr, out, code)
}

// emit prints out as the one JSON object of the run, the error on standard error too when there is
// one, and returns code.
func emit(stdout, stderr io.Writer, out output, code int) int {
	out.Type = "result"
	if out.IsError {
		_, _ = fmt.Fprintf(stderr, "api-review: %s\n", out.Result)
	}
	enc := json.NewEncoder(stdout)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(out); err != nil {
		_, _ = fmt.Fprintf(stderr, "api-review: write the result: %v\n", err)
		return exitError
	}
	return code
}
