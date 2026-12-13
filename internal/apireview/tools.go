package apireview

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

const (
	maxToolOutputBytes = 64 << 10
	maxReadLines       = 2000
	maxLineBytes       = 2000
	maxMatchBytes      = 300
	maxGrepMatches     = 200
	maxGrepFileBytes   = 2 << 20
	maxGlobResults     = 500
	maxWalkFiles       = 100000
	maxPatternBytes    = 2000
	binarySniffBytes   = 8192
	readBufferBytes    = 64 << 10
)

// toolDef is one tool the model may call. Every tool only reads, under the root of a confiner.
type toolDef struct {
	name        string
	description string
	properties  map[string]any
	required    []string
	run         func(ctx context.Context, c *confiner, input json.RawMessage) (string, error)
}

var toolDefs = []toolDef{
	{
		name: "glob",
		description: "List the files whose path matches a glob, in lexical order, at most 500. `*` and `?` stay inside one path element, " +
			"`**` crosses elements, `{a,b}` and `[abc]` work. A pattern with no slash is matched against file names at any depth " +
			"(`*.go`); one with a slash is matched against the path below `path` (`internal/**/*_test.go`). " +
			"When `path` is a file, only its file name is matched. Paths are relative to the root and can be passed to read. " +
			"Symbolic links, devices and .git directories are not listed.",
		properties: map[string]any{
			"pattern": map[string]any{"type": "string", "description": "The glob to match."},
			"path":    map[string]any{"type": "string", "description": "Directory to search below, relative to the root. Defaults to the root."},
		},
		required: []string{"pattern"},
		run:      runGlob,
	},
	{
		name: "grep",
		description: "Search the files under the root with a Go regular expression (RE2 syntax; `(?i)` makes it case-insensitive) and " +
			"return `path:line:text` for each matching line, at most 200. Binary files, files over 2 MiB, symbolic links and the " +
			".git directories are skipped, and lines are cut at 2000 bytes before matching. When `path` is a file, `glob` is matched against its file name only.",
		properties: map[string]any{
			"pattern": map[string]any{"type": "string", "description": "The regular expression."},
			"path":    map[string]any{"type": "string", "description": "File or directory to search, relative to the root. Defaults to the root."},
			"glob":    map[string]any{"type": "string", "description": "Only search files matching this glob, as for the glob tool."},
		},
		required: []string{"pattern"},
		run:      runGrep,
	},
	{
		name: "read",
		description: "Read a text file below the root and return its lines numbered from 1. At most 2000 lines and 64 KiB come back per " +
			"call and longer lines are cut at 2000 bytes; the result says when it stopped early and which offset continues. " +
			"Directories, devices, FIFOs, binary files and anything inside a .git directory are refused.",
		properties: map[string]any{
			"path":   map[string]any{"type": "string", "description": "File to read, relative to the root."},
			"offset": map[string]any{"type": "integer", "description": "First line to return, counted from 1. Defaults to 1."},
			"limit":  map[string]any{"type": "integer", "description": "Number of lines to return. Defaults to and is capped at 2000."},
		},
		required: []string{"path"},
		run:      runRead,
	},
}

// toolParams returns the tool definitions as the API takes them: strict schemas that refuse extra
// properties. The order is fixed, since the tools are the start of the cached prefix.
func toolParams() []anthropic.BetaToolUnionParam {
	params := make([]anthropic.BetaToolUnionParam, 0, len(toolDefs))
	for _, def := range toolDefs {
		tool := anthropic.BetaToolParam{
			Name:        def.name,
			Description: anthropic.String(def.description),
			Strict:      anthropic.Bool(true),
			InputSchema: anthropic.BetaToolInputSchemaParam{
				Properties:  def.properties,
				Required:    def.required,
				ExtraFields: map[string]any{"additionalProperties": false},
			},
		}
		params = append(params, anthropic.BetaToolUnionParam{OfTool: &tool})
	}
	return params
}

// execute runs the named tool and returns what goes back to the model. An error, a panic included,
// is a result with isError set, never a failure of the run.
func (c *confiner) execute(ctx context.Context, name string, input json.RawMessage) (out string, isError bool) {
	defer func() {
		if r := recover(); r != nil {
			out, isError = fmt.Sprintf("internal error in tool %s: %v", name, r), true
		}
	}()
	for _, def := range toolDefs {
		if def.name != name {
			continue
		}
		result, err := def.run(ctx, c, input)
		if err != nil {
			return err.Error(), true
		}
		return strings.ToValidUTF8(result, "�"), false
	}
	return fmt.Sprintf("unknown tool %q", name), true
}

func decodeInput(input json.RawMessage, dst any) error {
	dec := json.NewDecoder(bytes.NewReader(input))
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return fmt.Errorf("invalid tool input: %w", err)
	}
	if dec.More() {
		return errors.New("invalid tool input: trailing data")
	}
	return nil
}

// capped collects text up to a byte limit.
type capped struct {
	b     strings.Builder
	limit int
}

// add appends s unless that would pass the limit, and reports whether it did.
func (w *capped) add(s string) bool {
	if w.b.Len()+len(s) > w.limit {
		return false
	}
	w.b.WriteString(s)
	return true
}

type readInput struct {
	Path   string `json:"path"`
	Offset int    `json:"offset"`
	Limit  int    `json:"limit"`
}

func runRead(_ context.Context, c *confiner, input json.RawMessage) (string, error) {
	var in readInput
	if err := decodeInput(input, &in); err != nil {
		return "", err
	}
	if in.Offset < 0 || in.Limit < 0 {
		return "", errors.New("offset and limit must not be negative")
	}
	offset := max(in.Offset, 1)
	limit := in.Limit
	if limit == 0 || limit > maxReadLines {
		limit = maxReadLines
	}
	rel, info, err := c.resolve(in.Path)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return "", fmt.Errorf("%s is a directory: use glob to list its files", in.Path)
	}
	f, err := c.openRegular(rel)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	br := bufio.NewReaderSize(f, readBufferBytes)
	if looksBinary(br) {
		return "", fmt.Errorf("%s is a binary file", in.Path)
	}
	return numberedLines(br, offset, limit)
}

// numberedLines returns the lines from offset on, at most limit of them and maxToolOutputBytes
// bytes, each preceded by its number.
func numberedLines(br *bufio.Reader, offset, limit int) (string, error) {
	out := capped{limit: maxToolOutputBytes}
	n, shown, last := 0, 0, 0
	more := false
	for {
		line, cut, err := readLine(br, maxLineBytes)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", fmt.Errorf("read: %w", err)
		}
		n++
		if n < offset {
			continue
		}
		if shown == limit {
			more = true
			break
		}
		if cut {
			line += " [line cut]"
		}
		if !out.add(fmt.Sprintf("%6d\t%s\n", n, line)) {
			more = true
			break
		}
		shown++
		last = n
	}
	switch {
	case n == 0:
		return "(the file is empty)", nil
	case shown == 0:
		return fmt.Sprintf("(no lines: offset %d is past the end of the file, which has %d lines)", offset, n), nil
	case more:
		return out.b.String() + fmt.Sprintf("[output truncated after line %d: call read again with offset=%d for the rest]", last, last+1), nil
	}
	return out.b.String(), nil
}

// readLine reads one line without its line ending, keeping at most limit bytes of it; cut says
// that more was dropped. It returns io.EOF when nothing is left.
func readLine(br *bufio.Reader, limit int) (line string, cut bool, err error) {
	var kept []byte
	total := 0
	var endsLine bool
	for {
		chunk, readErr := br.ReadSlice('\n')
		total += len(chunk)
		endsLine = len(chunk) > 0 && chunk[len(chunk)-1] == '\n'
		if room := limit - len(kept); room > 0 {
			kept = append(kept, chunk[:min(room, len(chunk))]...)
		}
		if errors.Is(readErr, bufio.ErrBufferFull) {
			continue
		}
		if readErr != nil && (total == 0 || !errors.Is(readErr, io.EOF)) {
			return "", false, readErr
		}
		break
	}
	content := total
	if endsLine {
		content--
	}
	text := strings.TrimRight(string(kept), "\r\n")
	return text, content > limit, nil
}

func looksBinary(br *bufio.Reader) bool {
	head, _ := br.Peek(binarySniffBytes)
	return bytes.IndexByte(head, 0) >= 0
}

type grepInput struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
	Glob    string `json:"glob"`
}

func runGrep(ctx context.Context, c *confiner, input json.RawMessage) (string, error) {
	var in grepInput
	if err := decodeInput(input, &in); err != nil {
		return "", err
	}
	if in.Pattern == "" || len(in.Pattern) > maxPatternBytes {
		return "", fmt.Errorf("pattern must be 1 to %d bytes", maxPatternBytes)
	}
	re, err := regexp.Compile(in.Pattern)
	if err != nil {
		return "", fmt.Errorf("invalid pattern: %w", err)
	}
	glob, err := newFileGlob(in.Glob)
	if err != nil {
		return "", err
	}
	if in.Path == "" {
		in.Path = "."
	}
	s := &grepSearch{c: c, re: re, out: capped{limit: maxToolOutputBytes}}
	limited, err := c.walk(ctx, in.Path, func(rel, sub string) bool {
		if !glob.matches(sub) {
			return true
		}
		return s.file(rel)
	})
	if err != nil {
		return "", err
	}
	var notes []string
	if s.full {
		notes = append(notes, fmt.Sprintf("[truncated at %d matches or %d KiB: narrow the pattern, path or glob]", maxGrepMatches, maxToolOutputBytes>>10))
	}
	if s.large > 0 {
		notes = append(notes, fmt.Sprintf("[skipped %d files over %d MiB]", s.large, maxGrepFileBytes>>20))
	}
	if limited {
		notes = append(notes, fmt.Sprintf("[search stopped after %d files: narrow the path]", maxWalkFiles))
	}
	if s.matches == 0 {
		notes = append([]string{"no matches"}, notes...)
	}
	return s.out.b.String() + strings.Join(notes, "\n"), nil
}

type grepSearch struct {
	c       *confiner
	re      *regexp.Regexp
	out     capped
	matches int
	large   int
	full    bool
}

// file searches one file and returns false once the output is full.
func (s *grepSearch) file(rel string) bool {
	f, err := s.c.openRegular(rel)
	if err != nil {
		return true
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil {
		return true
	}
	if info.Size() > maxGrepFileBytes {
		s.large++
		return true
	}
	br := bufio.NewReaderSize(f, readBufferBytes)
	if looksBinary(br) {
		return true
	}
	for lineNo := 1; ; lineNo++ {
		line, _, lineErr := readLine(br, maxLineBytes)
		if lineErr != nil {
			return true
		}
		if !s.re.MatchString(line) {
			continue
		}
		if len(line) > maxMatchBytes {
			line = line[:maxMatchBytes] + " [line cut]"
		}
		if !s.out.add(fmt.Sprintf("%s:%d:%s\n", rel, lineNo, line)) {
			s.full = true
			return false
		}
		s.matches++
		if s.matches >= maxGrepMatches {
			s.full = true
			return false
		}
	}
}

type globInput struct {
	Pattern string `json:"pattern"`
	Path    string `json:"path"`
}

func runGlob(ctx context.Context, c *confiner, input json.RawMessage) (string, error) {
	var in globInput
	if err := decodeInput(input, &in); err != nil {
		return "", err
	}
	if in.Pattern == "" || len(in.Pattern) > maxPatternBytes {
		return "", fmt.Errorf("pattern must be 1 to %d bytes", maxPatternBytes)
	}
	glob, err := newFileGlob(in.Pattern)
	if err != nil {
		return "", err
	}
	if in.Path == "" {
		in.Path = "."
	}
	var paths []string
	full := false
	limited, err := c.walk(ctx, in.Path, func(rel, sub string) bool {
		if !glob.matches(sub) {
			return true
		}
		if len(paths) == maxGlobResults {
			full = true
			return false
		}
		paths = append(paths, rel)
		return true
	})
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, p := range paths {
		b.WriteString(p)
		b.WriteByte('\n')
	}
	switch {
	case full:
		fmt.Fprintf(&b, "[truncated at %d paths: narrow the pattern or path]", maxGlobResults)
	case limited:
		fmt.Fprintf(&b, "[search stopped after %d files: narrow the path]", maxWalkFiles)
	case len(paths) == 0:
		b.WriteString("no files match")
	}
	return b.String(), nil
}
