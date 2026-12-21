package apireview

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"unicode/utf8"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

const (
	maxOutputTokens = 64000
	logArgBytes     = 200
	// maxSchemaResends is how many times in a row a request is sent again after a discarded reply.
	maxSchemaResends = 2
	// Compared as a string, whether or not the SDK release defines a constant for it.
	stopSchemaEnforcementFailed anthropic.BetaStopReason = "schema_enforcement_failed"
)

var errMaxTurns = errors.New("the model had not ended its turn when the turn limit was reached")

// runner holds what one review needs: the request that stays the same from turn to turn and the
// tools' view of the checkout.
type runner struct {
	client   *anthropic.Client
	params   anthropic.BetaMessageNewParams
	model    string
	maxTurns int
	prompt   string
	box      *confiner
	log      io.Writer
}

// runReport is what a run produced. err is nil when the model ended its last turn normally.
type runReport struct {
	text  string
	turns int
	usage usage
	cost  float64
	err   error
}

func newRunner(client *anthropic.Client, cfg config, box *confiner, system, prompt string, log io.Writer) *runner {
	return &runner{
		client:   client,
		model:    cfg.model,
		maxTurns: cfg.maxTurns,
		prompt:   prompt,
		box:      box,
		log:      log,
		params: anthropic.BetaMessageNewParams{
			Model:     cfg.model,
			MaxTokens: maxOutputTokens,
			Betas:     []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01},
			Fallbacks: anthropic.BetaFallbacksParamOfDefault(),
			Thinking:  anthropic.BetaThinkingConfigParamUnion{OfAdaptive: &anthropic.BetaThinkingConfigAdaptiveParam{}},
			OutputConfig: anthropic.BetaOutputConfigParam{
				Effort: anthropic.BetaOutputConfigEffort(cfg.effort),
			},
			// The breakpoint on the system prompt caches the tools too, which render before it; the
			// top-level one follows the end of the conversation as it grows.
			System:       []anthropic.BetaTextBlockParam{{Text: system, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()}},
			CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
			Tools:        toolParams(),
		},
	}
}

func (r *runner) logf(format string, args ...any) {
	_, _ = fmt.Fprintf(r.log, "api-review: "+format+"\n", args...)
}

// run drives the conversation until the model ends a turn without asking for a tool, or until
// something goes wrong. The history only ever grows: each reply is appended as received, except one
// that failed schema enforcement, which is dropped and its request sent again.
func (r *runner) run(ctx context.Context) runReport {
	var rep runReport
	messages := []anthropic.BetaMessageParam{anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(r.prompt))}
	discarded := 0
	for rep.turns < r.maxTurns {
		rep.turns++
		params := r.params
		params.Messages = messages
		msg, err := r.call(ctx, params)
		if err != nil {
			rep.err = err
			return rep
		}
		unpriced, err := rep.add(msg, r.model)
		if err != nil {
			rep.err = err
			return rep
		}
		if unpriced != "" {
			r.logf("warning: no price known for the serving model %q, its tokens are costed at the rate of %s", unpriced, r.model)
		}
		r.logf("turn %d: stop_reason=%s input=%d output=%d cache_write=%d cache_read=%d", rep.turns, msg.StopReason,
			msg.Usage.InputTokens, msg.Usage.OutputTokens, msg.Usage.CacheCreationInputTokens, msg.Usage.CacheReadInputTokens)
		// Such a reply can hold a cut-off tool call: none of its calls run and it is not echoed.
		if msg.StopReason == stopSchemaEnforcementFailed {
			if discarded == maxSchemaResends {
				rep.err = fmt.Errorf("the model's output failed schema enforcement %d times in a row", discarded+1)
				return rep
			}
			discarded++
			r.logf("discarding the reply and sending the request again (%d of %d)", discarded, maxSchemaResends)
			continue
		}
		discarded = 0
		messages = append(messages, echo(msg))
		switch msg.StopReason {
		case anthropic.BetaStopReasonEndTurn:
			rep.text = finalText(msg)
			return rep
		case anthropic.BetaStopReasonToolUse:
			results := r.runTools(ctx, msg)
			if len(results) == 0 {
				rep.err = errors.New("the model stopped for tool use without calling a tool")
				return rep
			}
			messages = append(messages, anthropic.NewBetaUserMessage(results...))
		case anthropic.BetaStopReasonPauseTurn:
			// The reply goes back as it is and the model carries on.
		case anthropic.BetaStopReasonMaxTokens:
			rep.err = fmt.Errorf("the reply was cut off at %d output tokens", maxOutputTokens)
			return rep
		case anthropic.BetaStopReasonRefusal:
			rep.err = refusalError(msg)
			return rep
		default:
			rep.err = fmt.Errorf("the model stopped with %q", msg.StopReason)
			return rep
		}
	}
	rep.err = fmt.Errorf("%w (%d turns)", errMaxTurns, r.maxTurns)
	return rep
}

// call sends one request and returns the reply as streamed.
func (r *runner) call(ctx context.Context, params anthropic.BetaMessageNewParams) (*anthropic.BetaMessage, error) {
	stream := r.client.Beta.Messages.NewStreaming(ctx, params)
	defer func() { _ = stream.Close() }()
	msg := &anthropic.BetaMessage{}
	for stream.Next() {
		if err := msg.Accumulate(stream.Current()); err != nil {
			return nil, fmt.Errorf("read the reply: %w", err)
		}
	}
	if err := stream.Err(); err != nil {
		return nil, err
	}
	if msg.StopReason == "" {
		return nil, errors.New("the reply ended without a stop reason")
	}
	return msg, nil
}

// add counts one reply: its tokens, and their price at the rate of the model that served it, which
// is not the requested one after a server-side fallback. A served model with no price is costed at
// the requested model's rate, and unpriced says which one, so the review is kept.
func (rep *runReport) add(msg *anthropic.BetaMessage, requested string) (unpriced string, err error) {
	model := msg.Model
	if model == "" {
		model = requested
	}
	p, priceErr := priceFor(model)
	if priceErr != nil {
		unpriced = model
		p, priceErr = priceFor(requested)
		if priceErr != nil {
			return "", priceErr
		}
	}
	u := usage{
		InputTokens:              msg.Usage.InputTokens,
		OutputTokens:             msg.Usage.OutputTokens,
		CacheCreationInputTokens: msg.Usage.CacheCreationInputTokens,
		CacheReadInputTokens:     msg.Usage.CacheReadInputTokens,
	}
	rep.usage.add(u)
	rep.cost += p.cost(u)
	return unpriced, nil
}

// runTools runs the tool calls of a reply and returns their results, in order, as the next user
// message carries them. A call before the last fallback boundary belongs to an attempt that was
// declined and is not echoed, so it gets no result.
func (r *runner) runTools(ctx context.Context, msg *anthropic.BetaMessage) []anthropic.BetaContentBlockParamUnion {
	boundary := lastFallback(msg.Content)
	var results []anthropic.BetaContentBlockParamUnion
	for i, block := range msg.Content {
		if i < boundary || block.Type != "tool_use" {
			continue
		}
		r.logf("tool %s %s", block.Name, abbreviate(string(block.Input), logArgBytes))
		out, isError := r.box.execute(ctx, block.Name, block.Input)
		results = append(results, anthropic.NewBetaToolResultBlock(block.ID, out, isError))
	}
	return results
}

// echo is the reply as it goes back into the history. It is the reply unchanged, thinking blocks
// included, except after a server-side fallback in the middle of the output: the API wants the
// thinking and tool calls of the declined attempt, those before the last fallback block, left out.
func echo(msg *anthropic.BetaMessage) anthropic.BetaMessageParam {
	boundary := lastFallback(msg.Content)
	blocks := make([]anthropic.BetaContentBlockParamUnion, 0, len(msg.Content))
	for i, block := range msg.Content {
		if i < boundary {
			switch block.Type {
			case "thinking", "redacted_thinking", "tool_use", "server_tool_use":
				continue
			}
		}
		blocks = append(blocks, block.ToParam())
	}
	return anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{Content: blocks}}
}

// lastFallback is the index of the last fallback block of a reply, or -1.
func lastFallback(content []anthropic.BetaContentBlockUnion) int {
	for i := len(content) - 1; i >= 0; i-- {
		if content[i].Type == "fallback" {
			return i
		}
	}
	return -1
}

func finalText(msg *anthropic.BetaMessage) string {
	var b strings.Builder
	for _, block := range msg.Content {
		if block.Type == "text" {
			b.WriteString(block.Text)
		}
	}
	return b.String()
}

func refusalError(msg *anthropic.BetaMessage) error {
	text := "the model declined the request"
	if category := string(msg.StopDetails.Category); category != "" {
		text += " (" + category + ")"
	}
	if msg.StopDetails.Explanation != "" {
		text += ": " + msg.StopDetails.Explanation
	}
	return errors.New(text)
}

// abbreviate cuts s to at most limit bytes without splitting a character.
func abbreviate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + "..."
}
