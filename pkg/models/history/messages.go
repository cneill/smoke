package history

import "github.com/cneill/smoke/pkg/llms"

// ContentUpdate adds a new message to the log.
type ContentUpdate struct {
	Message any
}

// ContentRefresh replaces the current log with its own log.
type ContentRefresh struct {
	Log []any
}

// ReasoningUpdate updates the ephemeral active reasoning summary shown below the history log.
type ReasoningUpdate struct {
	LLMInfo *llms.LLMInfo
	Text    string
}

// ReasoningClear clears any active reasoning summary from the viewport.
type ReasoningClear struct{}
