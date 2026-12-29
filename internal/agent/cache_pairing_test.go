package agent

import (
	"encoding/json"
	"maps"
	"testing"
)

// Exercise the same request snapshots as the native loop, including the
// wire form used by both persistence and the usage panel.
func TestRequestCachePairing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		frames []string
		input  int
		want   string
	}{
		{"disjoint", []string{`{"prompt_tokens":80}`, `{"prompt_cache_hit_tokens":80}`}, 80,
			`{"cacheRead":80,"unpairedRead":80,"inputKnown":true,"partial":true}`},
		{"largerReadFirst", []string{`{"prompt_cache_hit_tokens":80}`, `{"prompt_tokens":20}`}, 20,
			`{"cacheRead":80,"unpairedRead":80,"inputKnown":true,"partial":true}`},
		{"mixed", []string{
			`{"prompt_tokens":20}`,
			`{"prompt_tokens":100,"prompt_cache_hit_tokens":30,"prompt_tokens_details":{"cache_write_tokens":4}}`,
			`{"prompt_cache_hit_tokens":80,"prompt_cache_miss_tokens":9,"prompt_tokens_details":{"cache_write_tokens":7}}`,
			`{"prompt_tokens":50,"prompt_cache_hit_tokens":0}`,
		}, 170, `{"cacheRead":110,"cacheWrite":11,"uncached":75,"inputKnown":true,"partial":true,"pairedInput":150,"pairedRead":30,"unsplitWithRead":50,"unpairedRead":80,"unpairedWrite":7,"unpairedUncached":9}`},
		{"zeroReads", []string{`{"prompt_tokens":25,"prompt_cache_hit_tokens":0}`}, 25,
			`{"cacheRead":0,"inputKnown":true,"pairedInput":25,"unsplitWithRead":25}`},
		{"badSplit", []string{`{"prompt_tokens":20,"prompt_cache_hit_tokens":80,"cost_usd":0.01}`}, 20,
			`{"inputKnown":true,"partial":true,"costUSD":0.01}`},
		{"badWriteWithoutRead", []string{`{"prompt_tokens":20,"prompt_tokens_details":{"cache_write_tokens":21}}`}, 20,
			`{"inputKnown":true,"partial":true}`},
		{"partialSplit", []string{`{"prompt_tokens":20,"prompt_cache_miss_tokens":8,"prompt_tokens_details":{"cache_write_tokens":2}}`}, 20,
			`{"inputKnown":true,"uncached":8,"cacheWrite":2,"unsplitWithWrite":10}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var total Result
			for i, frame := range tc.frames {
				var usage tokenUsage
				if err := json.Unmarshal([]byte(frame), &usage); err != nil {
					t.Fatal(err)
				}
				var part Result
				usage.update(&part)
				AddUsage(&total, part, i != 0)
			}
			raw, err := json.Marshal(total.Metrics)
			if err != nil {
				t.Fatal(err)
			}
			var got, want map[string]any
			if json.Unmarshal(raw, &got) != nil || json.Unmarshal([]byte(tc.want), &want) != nil {
				t.Fatal("bad usage JSON")
			}
			if total.InputTokens != tc.input || !maps.Equal(got, want) {
				t.Fatalf("input=%d metrics=%s, want input=%d metrics=%s", total.InputTokens, raw, tc.input, tc.want)
			}
		})
	}
}
