package apireview

import (
	"fmt"
	"slices"
	"strings"
)

// usage counts the tokens of a run, summed over its requests.
type usage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
}

func (u *usage) add(o usage) {
	u.InputTokens += o.InputTokens
	u.OutputTokens += o.OutputTokens
	u.CacheCreationInputTokens += o.CacheCreationInputTokens
	u.CacheReadInputTokens += o.CacheReadInputTokens
}

// price is a model's rate in US dollars per million tokens. cacheWrite is the five-minute cache
// write rate, the only one this tool uses.
type price struct {
	input      float64
	output     float64
	cacheRead  float64
	cacheWrite float64
}

// prices is the one place the rates live. A model that is not here is refused rather than costed
// at zero.
var prices = map[string]price{
	// Claude Sonnet 5: shared/models.md of the claude-api skill lists the model; the section
	// "Migrating to Claude Sonnet 5.5" of shared/model-migration.md gives its prices, $2 and $10, with the
	// 5-minute cache write at $2.50 and cache reads at twice the 5.5 rate, $0.20.
	"claude-sonnet-5":   {input: 2, output: 10, cacheRead: 0.20, cacheWrite: 2.50},
	"claude-sonnet-5-5": {input: 2, output: 10, cacheRead: 0.10, cacheWrite: 2.50},
	"claude-opus-5-5":   {input: 4, output: 20, cacheRead: 0.20, cacheWrite: 5},
	"claude-fable-5-2":  {input: 8, output: 40, cacheRead: 0.20, cacheWrite: 10},
}

func priceFor(model string) (price, error) {
	p, ok := prices[model]
	if !ok {
		known := make([]string, 0, len(prices))
		for name := range prices {
			known = append(known, name)
		}
		slices.Sort(known)
		return price{}, fmt.Errorf("no price known for model %q (known: %s)", model, strings.Join(known, ", "))
	}
	return p, nil
}

// cost is the price of u in US dollars.
func (p price) cost(u usage) float64 {
	const perMillion = 1e6
	return (float64(u.InputTokens)*p.input +
		float64(u.OutputTokens)*p.output +
		float64(u.CacheReadInputTokens)*p.cacheRead +
		float64(u.CacheCreationInputTokens)*p.cacheWrite) / perMillion
}
