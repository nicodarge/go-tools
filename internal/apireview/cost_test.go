package apireview

import (
	"math"
	"strings"
	"testing"
)

func TestCostSonnet(t *testing.T) {
	p, err := priceFor("claude-sonnet-5-5")
	if err != nil {
		t.Fatal(err)
	}
	// 1M input at $2, 1M output at $10, 1M cache reads at $0.10, 1M cache writes at 1.25 x $2.
	got := p.cost(usage{InputTokens: 1_000_000, OutputTokens: 1_000_000, CacheReadInputTokens: 1_000_000, CacheCreationInputTokens: 1_000_000})
	if want := 2 + 10 + 0.10 + 2.50; math.Abs(got-want) > 1e-9 {
		t.Errorf("cost = %v, want %v", got, want)
	}
	got = p.cost(usage{InputTokens: 1234, OutputTokens: 5678, CacheReadInputTokens: 90000, CacheCreationInputTokens: 4321})
	if want := (1234*2 + 5678*10 + 90000*0.10 + 4321*2.50) / 1e6; math.Abs(got-want) > 1e-12 {
		t.Errorf("cost = %v, want %v", got, want)
	}
	if got := p.cost(usage{}); got != 0 {
		t.Errorf("cost of no tokens = %v, want 0", got)
	}
}

func TestCacheWriteIsFiveMinuteRate(t *testing.T) {
	for model, p := range prices {
		if want := p.input * 1.25; math.Abs(p.cacheWrite-want) > 1e-9 {
			t.Errorf("%s: cache write %v, want 1.25 x input = %v", model, p.cacheWrite, want)
		}
	}
}

func TestUnknownModelIsRefused(t *testing.T) {
	_, err := priceFor("claude-unknown-9")
	if err == nil {
		t.Fatal("priceFor accepted an unknown model")
	}
	for _, want := range []string{"claude-unknown-9", "claude-sonnet-5-5"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestUsageAdd(t *testing.T) {
	total := usage{InputTokens: 1, OutputTokens: 2, CacheCreationInputTokens: 3, CacheReadInputTokens: 4}
	total.add(usage{InputTokens: 10, OutputTokens: 20, CacheCreationInputTokens: 30, CacheReadInputTokens: 40})
	if want := (usage{InputTokens: 11, OutputTokens: 22, CacheCreationInputTokens: 33, CacheReadInputTokens: 44}); total != want {
		t.Errorf("usage = %+v, want %+v", total, want)
	}
}
