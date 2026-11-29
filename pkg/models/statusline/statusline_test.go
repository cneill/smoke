package statusline_test

import (
	"testing"

	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/models/statusline"
	"github.com/cneill/smoke/pkg/smoke"
	"github.com/stretchr/testify/assert"
)

func TestViewContextUsage(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		contextSize  int64
		usageUpdates []int64
		wantContains []string
		wantAbsent   []string
	}{
		{
			name:         "known context size",
			contextSize:  1000,
			usageUpdates: []int64{500},
			wantContains: []string{"chatgpt/test-model", "ctx: 500", "/ 1,000", "(50.00%)"},
		},
		{
			name:         "unknown context size",
			contextSize:  0,
			usageUpdates: []int64{500},
			wantContains: []string{"chatgpt/test-model", "ctx: 500"},
			wantAbsent:   []string{" / ", "NaN", "Inf", "%"},
		},
		{
			name:         "reset context usage to zero",
			contextSize:  1000,
			usageUpdates: []int64{500, 0},
			wantContains: []string{"chatgpt/test-model", "ctx: 0", "/ 1,000", "(0.00%)"},
			wantAbsent:   []string{"ctx: 500", "(50.00%)"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			model := statusline.New(200, llms.ModelInfo{
				Provider:            llms.LLMTypeChatGPT,
				Model:               "test-model",
				ContextWindowTokens: test.contextSize,
			})
			for _, tokens := range test.usageUpdates {
				model, _ = model.Update(smoke.UsageUpdateMessage{ContextWindowTokens: tokens})
			}

			view := model.View()
			for _, want := range test.wantContains {
				assert.Contains(t, view, want)
			}

			for _, absent := range test.wantAbsent {
				assert.NotContains(t, view, absent)
			}
		})
	}
}
