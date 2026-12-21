package apireview

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testSystemBody = "You review pull requests.\n\nBe precise.\n"
	testPrompt     = "Review pull request #7.\n"
)

type sseEvent struct {
	name string
	data map[string]any
}

type tokens struct{ in, cacheWrite, cacheRead, out int }

func textBlock(i int, text string) []sseEvent {
	return []sseEvent{
		{"content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "text", "text": ""}}},
		{"content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "text_delta", "text": text}}},
		{"content_block_stop", map[string]any{"type": "content_block_stop", "index": i}},
	}
}

func thinkingBlock(text, signature string) []sseEvent {
	return []sseEvent{
		{"content_block_start", map[string]any{"type": "content_block_start", "index": 0, "content_block": map[string]any{"type": "thinking", "thinking": "", "signature": ""}}},
		{"content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "thinking_delta", "thinking": text}}},
		{"content_block_delta", map[string]any{"type": "content_block_delta", "index": 0, "delta": map[string]any{"type": "signature_delta", "signature": signature}}},
		{"content_block_stop", map[string]any{"type": "content_block_stop", "index": 0}},
	}
}

func toolBlock(i int, id, name, input string) []sseEvent {
	return []sseEvent{
		{"content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "tool_use", "id": id, "name": name, "input": map[string]any{}}}},
		{"content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "input_json_delta", "partial_json": input}}},
		{"content_block_stop", map[string]any{"type": "content_block_stop", "index": i}},
	}
}

func fallbackBlock(i int, from, to string) []sseEvent {
	return []sseEvent{
		{"content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{
			"type": "fallback", "from": map[string]any{"model": from}, "to": map[string]any{"model": to},
			"trigger": map[string]any{"type": "refusal", "category": "cyber"},
		}}},
		{"content_block_stop", map[string]any{"type": "content_block_stop", "index": i}},
	}
}

// turn is a streamed reply of the model. details goes into stop_details when it is not nil.
func turn(model string, u tokens, stop string, details map[string]any, blocks ...[]sseEvent) http.HandlerFunc {
	events := []sseEvent{{"message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": "msg_test", "type": "message", "role": "assistant", "model": model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil,
		"usage": map[string]any{"input_tokens": u.in, "output_tokens": 1, "cache_creation_input_tokens": u.cacheWrite, "cache_read_input_tokens": u.cacheRead},
	}}}}
	for _, b := range blocks {
		events = append(events, b...)
	}
	delta := map[string]any{"stop_reason": stop, "stop_sequence": nil}
	if details != nil {
		delta["stop_details"] = details
	}
	events = append(events,
		sseEvent{"message_delta", map[string]any{"type": "message_delta", "delta": delta, "usage": map[string]any{"output_tokens": u.out}}},
		sseEvent{"message_stop", map[string]any{"type": "message_stop"}},
	)
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			data, err := json.Marshal(e.data)
			if err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
			_, _ = fmt.Fprintf(w, "event: %s\ndata: %s\n\n", e.name, data)
		}
	}
}

func apiError(status int, kind, message string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(map[string]any{"type": "error", "error": map[string]any{"type": kind, "message": message}})
	}
}

// fakeAPI is a Messages API that answers its n-th request with its n-th handler, the last one
// again for every request after that, and keeps what it was sent.
type fakeAPI struct {
	srv      *httptest.Server
	mu       sync.Mutex
	bodies   []map[string]any
	headers  []http.Header
	handlers []http.HandlerFunc
}

func newFakeAPI(t *testing.T, handlers ...http.HandlerFunc) *fakeAPI {
	t.Helper()
	f := &fakeAPI{handlers: handlers}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		var body map[string]any
		if jsonErr := json.Unmarshal(raw, &body); jsonErr != nil {
			http.Error(w, jsonErr.Error(), http.StatusBadRequest)
			return
		}
		f.mu.Lock()
		f.bodies = append(f.bodies, body)
		f.headers = append(f.headers, r.Header.Clone())
		h := f.handlers[min(len(f.bodies), len(f.handlers))-1]
		f.mu.Unlock()
		h(w, r)
	}))
	t.Cleanup(f.srv.Close)
	setEnv(t, f.srv.URL)
	return f
}

func (f *fakeAPI) requests() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]map[string]any(nil), f.bodies...)
}

// setEnv points the SDK's own zero-argument client at a fake API with an API key, and clears every
// other credential source.
func setEnv(t *testing.T, baseURL string) {
	t.Helper()
	for _, k := range []string{
		"ANTHROPIC_AUTH_TOKEN", "ANTHROPIC_PROFILE", "ANTHROPIC_FEDERATION_RULE_ID", "ANTHROPIC_ORGANIZATION_ID",
		"ANTHROPIC_IDENTITY_TOKEN_FILE", "ANTHROPIC_IDENTITY_TOKEN", "ANTHROPIC_WORKSPACE_ID", "ANTHROPIC_CUSTOM_HEADERS",
	} {
		t.Setenv(k, "")
	}
	t.Setenv("ANTHROPIC_BASE_URL", baseURL)
	t.Setenv("ANTHROPIC_API_KEY", "test-key")
}

// inputs writes the prompt files and returns the arguments that name them and the root.
func inputs(t *testing.T, tr tree) []string {
	t.Helper()
	dir := t.TempDir()
	system := filepath.Join(dir, "system.md")
	prompt := filepath.Join(dir, "prompt.txt")
	for name, content := range map[string]string{
		system: "---\nname: reviewer\nmodel: sonnet\n---\n\n" + testSystemBody,
		prompt: testPrompt,
	} {
		if err := os.WriteFile(name, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return []string{"--system-file", system, "--prompt-file", prompt, "--root", tr.root}
}

type outcome struct {
	code   int
	out    output
	raw    string
	stderr string
}

func runMain(t *testing.T, args ...string) outcome {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := Main(args, &stdout, &stderr)
	res := outcome{code: code, raw: stdout.String(), stderr: stderr.String()}
	dec := json.NewDecoder(strings.NewReader(res.raw))
	if err := dec.Decode(&res.out); err != nil {
		t.Fatalf("standard output is not a JSON object: %v\n%q", err, res.raw)
	}
	if dec.More() {
		t.Fatalf("standard output holds more than one JSON value: %q", res.raw)
	}
	if res.out.Type != "result" {
		t.Errorf("type = %q, want result", res.out.Type)
	}
	return res
}

func dig(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				t.Fatalf("%v: not an object at %q: %v", path, k, v)
			}
			v = m[k]
		case int:
			a, ok := v.([]any)
			if !ok || k >= len(a) {
				t.Fatalf("%v: no element %d in %v", path, k, v)
			}
			v = a[k]
		}
	}
	return v
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func mustPrice(t *testing.T, model string) price {
	t.Helper()
	p, err := priceFor(model)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunToolRoundTrip(t *testing.T) {
	tr := newTree(t)
	const sonnet = "claude-sonnet-5-6"
	t1 := tokens{in: 100, cacheWrite: 2000, out: 50}
	t2 := tokens{in: 30, cacheWrite: 10, cacheRead: 2000, out: 20}
	api := newFakeAPI(t,
		turn(sonnet, t1, "tool_use", nil, thinkingBlock("let me look", "sig-abc"), toolBlock(1, "toolu_01", "read", `{"path":"a.txt"}`)),
		turn(sonnet, t2, "end_turn", nil, textBlock(0, "Looks fine.\n\n"), textBlock(1, "REVIEW-VERDICT: CLEAN")),
	)
	res := runMain(t, inputs(t, tr)...)

	if res.code != 0 {
		t.Fatalf("exit %d, stderr:\n%s", res.code, res.stderr)
	}
	if res.out.IsError || res.out.Subtype != "success" || res.out.APIErrorStatus != nil {
		t.Errorf("unexpected failure: %+v", res.out)
	}
	if want := "Looks fine.\n\nREVIEW-VERDICT: CLEAN"; res.out.Result != want {
		t.Errorf("result = %q, want %q", res.out.Result, want)
	}
	if res.out.NumTurns != 2 {
		t.Errorf("num_turns = %d, want 2", res.out.NumTurns)
	}
	wantUsage := usage{InputTokens: 130, OutputTokens: 70, CacheCreationInputTokens: 2010, CacheReadInputTokens: 2000}
	if res.out.Usage != wantUsage {
		t.Errorf("usage = %+v, want %+v", res.out.Usage, wantUsage)
	}
	p := mustPrice(t, sonnet)
	if want := p.cost(usage{InputTokens: 130, OutputTokens: 70, CacheCreationInputTokens: 2010, CacheReadInputTokens: 2000}); !near(res.out.TotalCostUSD, want) {
		t.Errorf("total_cost_usd = %v, want %v", res.out.TotalCostUSD, want)
	}
	for _, key := range []string{`"type":"result"`, `"is_error":false`, `"result":`, `"num_turns":2`, `"total_cost_usd":`, `"usage":{`, `"api_error_status":null`} {
		if !strings.Contains(res.raw, key) {
			t.Errorf("standard output lacks %s: %s", key, res.raw)
		}
	}

	reqs := api.requests()
	if len(reqs) != 2 {
		t.Fatalf("%d requests, want 2", len(reqs))
	}
	first := reqs[0]
	if dig(t, first, "stream") != true || dig(t, first, "model") != sonnet || dig(t, first, "max_tokens") != float64(64000) {
		t.Errorf("stream, model or max_tokens wrong: %v", first)
	}
	if dig(t, first, "thinking", "type") != "adaptive" || dig(t, first, "output_config", "effort") != "high" {
		t.Errorf("thinking or effort wrong: %v %v", first["thinking"], first["output_config"])
	}
	if dig(t, first, "fallbacks") != "default" {
		t.Errorf("fallbacks = %v, want default", first["fallbacks"])
	}
	if dig(t, first, "cache_control", "type") != "ephemeral" || dig(t, first, "system", 0, "cache_control", "type") != "ephemeral" {
		t.Errorf("cache breakpoints missing: %v %v", first["cache_control"], first["system"])
	}
	if dig(t, first, "system", 0, "text") != testSystemBody {
		t.Errorf("system prompt = %q, want the file without its front matter", dig(t, first, "system", 0, "text"))
	}
	if _, forced := first["tool_choice"]; forced {
		t.Error("tool_choice is set")
	}
	for i, name := range []string{"glob", "grep", "read"} {
		if dig(t, first, "tools", i, "name") != name || dig(t, first, "tools", i, "strict") != true ||
			dig(t, first, "tools", i, "input_schema", "additionalProperties") != false {
			t.Errorf("tool %d is not a strict %s: %v", i, name, dig(t, first, "tools", i))
		}
	}
	if dig(t, first, "messages", 0, "role") != "user" || dig(t, first, "messages", 0, "content", 0, "text") != testPrompt {
		t.Errorf("first message = %v", first["messages"])
	}
	if got := api.headers[0].Get("Anthropic-Beta"); !strings.Contains(got, "server-side-fallback-2026-07-01") {
		t.Errorf("anthropic-beta = %q, want the server-side fallback beta", got)
	}
	if got := api.headers[0].Get("Authorization"); got != "Bearer test-key" {
		t.Errorf("authorization = %q", got)
	}

	second := reqs[1]
	for _, key := range []string{"system", "tools", "model", "thinking", "output_config", "fallbacks"} {
		if fmt.Sprint(first[key]) != fmt.Sprint(second[key]) {
			t.Errorf("%s changed between turns:\n%v\n%v", key, first[key], second[key])
		}
	}
	if n := len(second["messages"].([]any)); n != 3 {
		t.Fatalf("%d messages in the second request, want prompt, reply and tool result", n)
	}
	if dig(t, second, "messages", 1, "role") != "assistant" ||
		dig(t, second, "messages", 1, "content", 0, "type") != "thinking" ||
		dig(t, second, "messages", 1, "content", 0, "thinking") != "let me look" ||
		dig(t, second, "messages", 1, "content", 0, "signature") != "sig-abc" ||
		dig(t, second, "messages", 1, "content", 1, "type") != "tool_use" ||
		dig(t, second, "messages", 1, "content", 1, "id") != "toolu_01" ||
		dig(t, second, "messages", 1, "content", 1, "input", "path") != "a.txt" {
		t.Errorf("the reply was not echoed unchanged: %v", second["messages"].([]any)[1])
	}
	if dig(t, second, "messages", 2, "role") != "user" ||
		dig(t, second, "messages", 2, "content", 0, "type") != "tool_result" ||
		dig(t, second, "messages", 2, "content", 0, "tool_use_id") != "toolu_01" ||
		dig(t, second, "messages", 2, "content", 0, "content", 0, "text") != "     1\talpha\n" {
		t.Errorf("tool result = %v", second["messages"].([]any)[2])
	}
	if got := dig(t, second, "messages", 2, "content", 0, "is_error"); got != nil && got != false {
		t.Errorf("tool result is flagged as an error: %v", got)
	}
	if strings.Contains(res.stderr, "alpha") {
		t.Errorf("standard error holds file contents: %q", res.stderr)
	}
}

func TestRunFlagsReachTheRequest(t *testing.T) {
	tr := newTree(t)
	api := newFakeAPI(t, turn("claude-opus-5-5", tokens{in: 1000, out: 500}, "end_turn", nil, textBlock(0, "ok")))
	res := runMain(t, append(inputs(t, tr), "--model", "claude-opus-5-5", "--effort", "xhigh", "--max-turns", "3", "--timeout", "1m")...)
	if res.code != 0 {
		t.Fatalf("exit %d: %s", res.code, res.stderr)
	}
	req := api.requests()[0]
	if dig(t, req, "model") != "claude-opus-5-5" || dig(t, req, "output_config", "effort") != "xhigh" {
		t.Errorf("model or effort not sent: %v %v", req["model"], req["output_config"])
	}
	if want := mustPrice(t, "claude-opus-5-5").cost(usage{InputTokens: 1000, OutputTokens: 500}); !near(res.out.TotalCostUSD, want) {
		t.Errorf("cost = %v, want %v", res.out.TotalCostUSD, want)
	}
}

func TestRunCreditBalanceError(t *testing.T) {
	tr := newTree(t)
	msg := "Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."
	api := newFakeAPI(t, apiError(http.StatusBadRequest, "invalid_request_error", msg))
	res := runMain(t, inputs(t, tr)...)
	if res.code != 1 {
		t.Errorf("exit %d, want 1", res.code)
	}
	if !res.out.IsError || res.out.APIErrorStatus == nil || *res.out.APIErrorStatus != 400 {
		t.Errorf("is_error or api_error_status wrong: %+v", res.out)
	}
	if res.out.Result != msg {
		t.Errorf("result = %q, want the API's message", res.out.Result)
	}
	if res.out.NumTurns != 1 || res.out.TotalCostUSD != 0 {
		t.Errorf("num_turns %d, cost %v", res.out.NumTurns, res.out.TotalCostUSD)
	}
	if n := len(api.requests()); n != 1 {
		t.Errorf("%d requests, a 400 must not be retried", n)
	}
	if !strings.Contains(res.stderr, "credit balance") {
		t.Errorf("standard error does not say why: %q", res.stderr)
	}
}

func TestRunTimeout(t *testing.T) {
	tr := newTree(t)
	newFakeAPI(t, func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() })
	start := time.Now()
	res := runMain(t, append(inputs(t, tr), "--timeout", "300ms")...)
	if res.code != 124 {
		t.Errorf("exit %d, want 124", res.code)
	}
	if !res.out.IsError || res.out.Result != "timed out after 300ms" {
		t.Errorf("result = %+v", res.out)
	}
	if elapsed := time.Since(start); elapsed > 10*time.Second {
		t.Errorf("took %s for a 300ms timeout", elapsed)
	}
}

func TestRunStopsAtMaxTurns(t *testing.T) {
	tr := newTree(t)
	api := newFakeAPI(t, turn("claude-sonnet-5-6", tokens{in: 10, out: 5}, "tool_use", nil, toolBlock(0, "toolu_x", "read", `{"path":"a.txt"}`)))
	res := runMain(t, append(inputs(t, tr), "--max-turns", "2")...)
	if res.code != 1 || !res.out.IsError || res.out.Subtype != "error_max_turns" || res.out.NumTurns != 2 {
		t.Errorf("exit %d, %+v", res.code, res.out)
	}
	if n := len(api.requests()); n != 2 {
		t.Errorf("%d requests, want 2", n)
	}
}

func TestRunToolErrorsAreResults(t *testing.T) {
	tr := newTree(t)
	api := newFakeAPI(t,
		turn("claude-sonnet-5-6", tokens{in: 10, out: 5}, "tool_use", nil,
			toolBlock(0, "toolu_1", "read", `{"path":"../outside/secret.txt"}`),
			toolBlock(1, "toolu_2", "read", `{"path":"a.txt"}`),
			toolBlock(2, "toolu_3", "bash", `{"command":"id"}`),
			toolBlock(3, "toolu_4", "grep", `{"pattern":"(","extra":1}`),
		),
		turn("claude-sonnet-5-6", tokens{in: 10, out: 5}, "end_turn", nil, textBlock(0, "done")),
	)
	res := runMain(t, inputs(t, tr)...)
	if res.code != 0 || res.out.IsError || res.out.Result != "done" {
		t.Fatalf("exit %d, %+v", res.code, res.out)
	}
	results := dig(t, api.requests()[1], "messages", 2, "content").([]any)
	if len(results) != 4 {
		t.Fatalf("%d results, want one per call", len(results))
	}
	for i, want := range []struct {
		id      string
		isError bool
		text    string
	}{
		{"toolu_1", true, "outside the root"},
		{"toolu_2", false, "alpha"},
		{"toolu_3", true, "unknown tool"},
		{"toolu_4", true, "invalid tool input"},
	} {
		isError, _ := dig(t, results, i, "is_error").(bool)
		text, _ := dig(t, results, i, "content", 0, "text").(string)
		if dig(t, results, i, "tool_use_id") != want.id || isError != want.isError || !strings.Contains(text, want.text) {
			t.Errorf("result %d = %v, want %+v", i, results[i], want)
		}
	}
}

func TestRunRefusal(t *testing.T) {
	tr := newTree(t)
	newFakeAPI(t, turn("claude-sonnet-5-6", tokens{in: 10, out: 5}, "refusal",
		map[string]any{"type": "refusal", "category": "bio", "explanation": "not today"},
		toolBlock(0, "toolu_1", "read", `{"path":"a.txt"}`)))
	res := runMain(t, inputs(t, tr)...)
	if res.code != 1 || !res.out.IsError || res.out.APIErrorStatus != nil {
		t.Fatalf("exit %d, %+v", res.code, res.out)
	}
	for _, want := range []string{"declined", "bio", "not today"} {
		if !strings.Contains(res.out.Result, want) {
			t.Errorf("result %q lacks %q", res.out.Result, want)
		}
	}
}

func TestRunMaxTokens(t *testing.T) {
	tr := newTree(t)
	api := newFakeAPI(t, turn("claude-sonnet-5-6", tokens{in: 10, out: 64000}, "max_tokens", nil, toolBlock(0, "toolu_1", "read", `{"path":"a.`)))
	res := runMain(t, inputs(t, tr)...)
	if res.code != 1 || !res.out.IsError || !strings.Contains(res.out.Result, "cut off") {
		t.Fatalf("exit %d, %+v", res.code, res.out)
	}
	if n := len(api.requests()); n != 1 {
		t.Errorf("%d requests: the truncated tool call must not be run and answered", n)
	}
}

func TestRunPauseTurnResendsTheReply(t *testing.T) {
	tr := newTree(t)
	api := newFakeAPI(t,
		turn("claude-sonnet-5-6", tokens{in: 10, out: 5}, "pause_turn", nil, textBlock(0, "partial")),
		turn("claude-sonnet-5-6", tokens{in: 10, out: 5}, "end_turn", nil, textBlock(0, "whole")),
	)
	res := runMain(t, inputs(t, tr)...)
	if res.code != 0 || res.out.Result != "whole" || res.out.NumTurns != 2 {
		t.Fatalf("exit %d, %+v", res.code, res.out)
	}
	msgs := dig(t, api.requests()[1], "messages").([]any)
	if len(msgs) != 2 || dig(t, msgs, 1, "role") != "assistant" || dig(t, msgs, 1, "content", 0, "text") != "partial" {
		t.Errorf("messages = %v, want the prompt and the paused reply only", msgs)
	}
}

// schemaFailure is a reply that failed schema enforcement: a complete tool call, then one cut off in
// a block that never closes.
func schemaFailure(u tokens) http.HandlerFunc {
	return turn("claude-sonnet-5-6", u, "schema_enforcement_failed", nil,
		thinkingBlock("discarded thought", "sig-discarded"),
		toolBlock(1, "toolu_kept", "read", `{"path":"sub/b.txt"}`),
		toolBlock(2, "toolu_cut", "read", `{"path":"sub/`)[:2],
	)
}

func TestRunSchemaEnforcementFailureResendsTheRequest(t *testing.T) {
	tr := newTree(t)
	const sonnet = "claude-sonnet-5-6"
	u := tokens{in: 100, out: 40}
	api := newFakeAPI(t,
		turn(sonnet, u, "tool_use", nil, toolBlock(0, "toolu_01", "read", `{"path":"a.txt"}`)),
		schemaFailure(u),
		turn(sonnet, u, "end_turn", nil, textBlock(0, "done")),
	)
	res := runMain(t, inputs(t, tr)...)
	if res.code != 0 || res.out.IsError || res.out.Result != "done" {
		t.Fatalf("exit %d, %+v (%s)", res.code, res.out, res.stderr)
	}
	reqs := api.requests()
	if len(reqs) != 3 || res.out.NumTurns != 3 {
		t.Fatalf("%d requests, num_turns %d, want 3", len(reqs), res.out.NumTurns)
	}
	if fmt.Sprint(reqs[1]) != fmt.Sprint(reqs[2]) {
		t.Errorf("the request was not sent again as it was:\n%v\n%v", reqs[1], reqs[2])
	}
	if strings.Contains(res.stderr, "sub/") {
		t.Errorf("a tool call of the discarded reply ran: %q", res.stderr)
	}
	want := usage{InputTokens: 300, OutputTokens: 120}
	if res.out.Usage != want || !near(res.out.TotalCostUSD, mustPrice(t, sonnet).cost(want)) {
		t.Errorf("usage %+v, cost %v: the discarded reply is billed", res.out.Usage, res.out.TotalCostUSD)
	}
}

func TestRunSchemaEnforcementFailureIsBounded(t *testing.T) {
	tr := newTree(t)
	api := newFakeAPI(t, schemaFailure(tokens{in: 10, out: 5}))
	res := runMain(t, inputs(t, tr)...)
	if res.code != 1 || !res.out.IsError || res.out.Subtype != "error_during_execution" || res.out.APIErrorStatus != nil {
		t.Fatalf("exit %d, %+v", res.code, res.out)
	}
	if want := "schema enforcement 3 times in a row"; !strings.Contains(res.out.Result, want) {
		t.Errorf("result %q lacks %q", res.out.Result, want)
	}
	reqs := api.requests()
	if len(reqs) != 3 {
		t.Fatalf("%d requests, want the first and two resends", len(reqs))
	}
	if n := len(dig(t, reqs[2], "messages").([]any)); n != 1 {
		t.Errorf("%d messages in the last request, want the prompt only", n)
	}
	if want := (usage{InputTokens: 30, OutputTokens: 15}); res.out.Usage != want {
		t.Errorf("usage = %+v, want %+v", res.out.Usage, want)
	}
}

func TestRunSchemaEnforcementBoundCountsFailuresInARow(t *testing.T) {
	tr := newTree(t)
	u := tokens{in: 10, out: 5}
	newFakeAPI(t,
		schemaFailure(u),
		schemaFailure(u),
		turn("claude-sonnet-5-6", u, "tool_use", nil, toolBlock(0, "toolu_01", "read", `{"path":"a.txt"}`)),
		schemaFailure(u),
		schemaFailure(u),
		turn("claude-sonnet-5-6", u, "end_turn", nil, textBlock(0, "done")),
	)
	res := runMain(t, inputs(t, tr)...)
	if res.code != 0 || res.out.Result != "done" || res.out.NumTurns != 6 {
		t.Errorf("exit %d, %+v", res.code, res.out)
	}
}

func TestDefaultModel(t *testing.T) {
	cfg, err := parseFlags([]string{"--prompt-file", "p", "--system-file", "s"})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.model != "claude-sonnet-5-6" {
		t.Errorf("default model = %q", cfg.model)
	}
}

func TestRunFallbackBoundary(t *testing.T) {
	tr := newTree(t)
	const sonnet, opus = "claude-sonnet-5-6", "claude-opus-5-5"
	t1 := tokens{in: 100, out: 40}
	t2 := tokens{in: 20, out: 10}
	api := newFakeAPI(t,
		turn(sonnet, t1, "tool_use", nil,
			thinkingBlock("declined attempt", "sig-old"),
			toolBlock(1, "toolu_A", "read", `{"path":"a.txt"}`),
			fallbackBlock(2, sonnet, opus),
			toolBlock(3, "toolu_B", "read", `{"path":"sub/b.txt"}`),
		),
		turn(sonnet, t2, "end_turn", nil, textBlock(0, "done")),
	)
	res := runMain(t, inputs(t, tr)...)
	if res.code != 0 || res.out.Result != "done" {
		t.Fatalf("exit %d, %+v (%s)", res.code, res.out, res.stderr)
	}
	second := api.requests()[1]
	reply := dig(t, second, "messages", 1, "content").([]any)
	var types []string
	for _, b := range reply {
		types = append(types, b.(map[string]any)["type"].(string))
	}
	if strings.Join(types, ",") != "fallback,tool_use" || dig(t, reply, 1, "id") != "toolu_B" {
		t.Errorf("echoed reply = %v, want the fallback block and the call after it", reply)
	}
	results := dig(t, second, "messages", 2, "content").([]any)
	if len(results) != 1 || dig(t, results, 0, "tool_use_id") != "toolu_B" || dig(t, results, 0, "content", 0, "text") != "     1\tbeta\n" {
		t.Errorf("results = %v, want one for toolu_B", results)
	}
	want := mustPrice(t, opus).cost(usage{InputTokens: 100, OutputTokens: 40}) + mustPrice(t, sonnet).cost(usage{InputTokens: 20, OutputTokens: 10})
	if !near(res.out.TotalCostUSD, want) {
		t.Errorf("cost = %v, want the first turn at the rate of the model that served it: %v", res.out.TotalCostUSD, want)
	}
}

func TestRunUnpricedServedModelIsCostedAtTheRequestedRate(t *testing.T) {
	tr := newTree(t)
	newFakeAPI(t, turn("claude-mystery-1", tokens{in: 1000, out: 500}, "end_turn", nil, textBlock(0, "done")))
	res := runMain(t, inputs(t, tr)...)
	if res.code != 0 || res.out.IsError || res.out.Result != "done" {
		t.Fatalf("exit %d, %+v: the review must be kept", res.code, res.out)
	}
	if want := mustPrice(t, "claude-sonnet-5-6").cost(usage{InputTokens: 1000, OutputTokens: 500}); !near(res.out.TotalCostUSD, want) {
		t.Errorf("cost = %v, want the requested model's rate: %v", res.out.TotalCostUSD, want)
	}
	if !strings.Contains(res.stderr, "warning") || !strings.Contains(res.stderr, "claude-mystery-1") {
		t.Errorf("no warning on standard error: %q", res.stderr)
	}
}

func TestRunEmptyReplyIsNotAnError(t *testing.T) {
	tr := newTree(t)
	newFakeAPI(t, turn("claude-sonnet-5-6", tokens{in: 10, out: 1}, "end_turn", nil))
	res := runMain(t, inputs(t, tr)...)
	if res.code != 0 || res.out.IsError || res.out.Result != "" {
		t.Errorf("exit %d, %+v", res.code, res.out)
	}
}

func TestMainUsageErrors(t *testing.T) {
	tr := newTree(t)
	in := inputs(t, tr)
	empty := filepath.Join(t.TempDir(), "empty.md")
	if err := os.WriteFile(empty, []byte("---\na: b\n---\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name string
		args []string
		want string
	}{
		{"no flags", nil, "--prompt-file and --system-file are required"},
		{"bad flag", append([]string{"--nope"}, in...), "nope"},
		{"stray argument", append([]string{"extra"}, in...), "unexpected argument"},
		{"unknown model", append(append([]string{}, in...), "--model", "claude-unknown-9"), "no price known for model"},
		{"bad effort", append(append([]string{}, in...), "--effort", "extreme"), "--effort is one of"},
		{"bad timeout", append(append([]string{}, in...), "--timeout", "0s"), "--timeout must be positive"},
		{"bad max turns", append(append([]string{}, in...), "--max-turns", "0"), "--max-turns must be at least 1"},
		{"missing prompt file", append(append([]string{}, in...), "--prompt-file", "/nonexistent/prompt"), "no such file"},
		{"empty system prompt", append(append([]string{}, in...), "--system-file", empty), "system prompt is empty"},
		{"missing root", append(append([]string{}, in...), "--root", "/nonexistent/root"), "root"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			api := newFakeAPI(t, turn("claude-sonnet-5-6", tokens{}, "end_turn", nil))
			res := runMain(t, tt.args...)
			if res.code != 1 || !res.out.IsError || !strings.Contains(res.out.Result, tt.want) {
				t.Errorf("exit %d, %+v, want an error containing %q", res.code, res.out, tt.want)
			}
			if n := len(api.requests()); n != 0 {
				t.Errorf("%d requests before the inputs were valid", n)
			}
		})
	}
}

func TestMainHelp(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := Main([]string{"--help"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "usage: api-review") {
		t.Errorf("exit %d, stdout %q", code, stdout.String())
	}
}

func TestFederationEnvironmentIsReadAgainOnReexchange(t *testing.T) {
	tr := newTree(t)
	tokenFile := filepath.Join(t.TempDir(), "identity-token")
	writeToken := func(token string) {
		if err := os.WriteFile(tokenFile, []byte(token+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	writeToken("jwt-1")

	var mu sync.Mutex
	var assertions, authorizations []string
	var workspaces []string
	mux := http.NewServeMux()
	mux.HandleFunc("/v1/oauth/token", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		mu.Lock()
		assertions = append(assertions, body["assertion"])
		workspaces = append(workspaces, body["workspace_id"]+"/"+body["federation_rule_id"]+"/"+body["organization_id"])
		n := len(assertions)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": fmt.Sprintf("access-%d", n), "token_type": "Bearer", "expires_in": 3600})
	})
	reply := turn("claude-sonnet-5-6", tokens{in: 10, out: 5}, "end_turn", nil, textBlock(0, "ok"))
	mux.HandleFunc("/v1/messages", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		authorizations = append(authorizations, r.Header.Get("Authorization"))
		n := len(authorizations)
		mu.Unlock()
		if n == 1 {
			// The caller refreshes the token file between two uses of the access token.
			writeToken("jwt-2")
			apiError(http.StatusUnauthorized, "authentication_error", "expired")(w, r)
			return
		}
		reply(w, r)
	})
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)

	setEnv(t, srv.URL)
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("ANTHROPIC_FEDERATION_RULE_ID", "rule-1")
	t.Setenv("ANTHROPIC_ORGANIZATION_ID", "org-1")
	t.Setenv("ANTHROPIC_WORKSPACE_ID", "wrkspc-1")
	t.Setenv("ANTHROPIC_IDENTITY_TOKEN_FILE", tokenFile)

	res := runMain(t, inputs(t, tr)...)
	if res.code != 0 || res.out.Result != "ok" {
		t.Fatalf("exit %d, %+v (%s)", res.code, res.out, res.stderr)
	}
	mu.Lock()
	defer mu.Unlock()
	if got := strings.Join(assertions, ","); got != "jwt-1,jwt-2" {
		t.Errorf("assertions = %q, want the file read again for the second exchange", got)
	}
	if got := strings.Join(authorizations, ","); got != "Bearer access-1,Bearer access-2" {
		t.Errorf("authorizations = %q", got)
	}
	if got := strings.Join(workspaces, ","); got != "wrkspc-1/rule-1/org-1,wrkspc-1/rule-1/org-1" {
		t.Errorf("exchange fields = %q", got)
	}
}
