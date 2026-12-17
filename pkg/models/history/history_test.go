package history_test

import (
	"testing"

	"github.com/charmbracelet/bubbles/spinner"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/models/history"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBubbleForReasoning(t *testing.T) {
	t.Parallel()

	styles := history.InitStyles(80)
	llmInfo := &llms.LLMInfo{
		Type:      llms.LLMTypeClaude,
		ModelName: "claude-sonnet",
	}

	tests := []struct {
		name         string
		llmInfo      *llms.LLMInfo
		text         string
		spinnerFrame string
		wantEmpty    bool
		wantTitle    string
		wantSubtitle string
		wantText     string
	}{
		{
			name:      "empty text returns empty bubble",
			llmInfo:   llmInfo,
			text:      "   \n\t ",
			wantEmpty: true,
		},
		{
			name:         "with llm info and spinner frame",
			llmInfo:      llmInfo,
			text:         "  checking files  ",
			spinnerFrame: "⠋",
			wantTitle:    "⠋ claude (claude-sonnet) thinking",
			wantSubtitle: "Reasoning summary",
			wantText:     "checking files",
		},
		{
			name:         "without llm info uses fallback title",
			text:         "planning next step",
			spinnerFrame: "⠙",
			wantTitle:    "⠙ Thinking",
			wantSubtitle: "Reasoning summary",
			wantText:     "planning next step",
		},
		{
			name:         "without spinner frame omits leading space",
			text:         "planning next step",
			wantTitle:    "Thinking",
			wantSubtitle: "Reasoning summary",
			wantText:     "planning next step",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			bubble := history.BubbleForReasoning(tt.llmInfo, tt.text, tt.spinnerFrame, styles)

			assert.Equal(t, tt.wantEmpty, bubble.IsEmpty())
			assert.Equal(t, tt.wantTitle, bubble.TitleText)
			assert.Equal(t, tt.wantSubtitle, bubble.SubtitleText)
			assert.Equal(t, tt.wantText, bubble.ContentText())
		})
	}
}

func TestModelReasoningStreamingAndAnimation(t *testing.T) {
	t.Parallel()

	model, err := history.New(&history.Opts{
		Width:       80,
		Height:      24,
		InitContent: "Welcome banner",
	})
	require.NoError(t, err)

	llmInfo := &llms.LLMInfo{
		Type:      llms.LLMTypeChatGPT,
		ModelName: "gpt-5",
	}

	// Whitespace-only leading delta is ignored and does not start the spinner.
	model, cmd := model.Update(history.ReasoningUpdate{LLMInfo: llmInfo, Delta: "   "})
	assert.Nil(t, cmd)
	assert.Contains(t, model.View(), "Welcome banner")

	// First non-empty delta displays the reasoning bubble and starts spinner ticks.
	model, cmd = model.Update(history.ReasoningUpdate{LLMInfo: llmInfo, Delta: "Checking package layout"})
	require.NotNil(t, cmd)

	view := model.View()
	assert.Contains(t, view, "chatgpt (gpt-5) thinking")
	assert.Contains(t, view, "Reasoning summary")
	assert.Contains(t, view, "Checking package layout")
	assert.NotContains(t, view, "Welcome banner")
	assert.Empty(t, model.Content(), "ephemeral reasoning must be excluded from Content()")

	// Subsequent deltas are appended without starting a second spinner tick chain.
	model, nextCmd := model.Update(history.ReasoningUpdate{LLMInfo: llmInfo, Delta: "\n\nFound handler"})
	assert.Nil(t, nextCmd)

	view = model.View()
	assert.Contains(t, view, "Checking package layout")
	assert.Contains(t, view, "Found handler")

	// Delivering the spinner tick advances the animation and schedules another tick while active.
	tickMsg := cmd()
	_, isTick := tickMsg.(spinner.TickMsg)
	require.True(t, isTick)

	beforeTick := model.View()
	model, tickCmd := model.Update(tickMsg)
	require.NotNil(t, tickCmd)
	assert.NotEqual(t, beforeTick, model.View(), "spinner frame should advance on TickMsg")

	// Resizing keeps the active reasoning summary visible.
	model.Resize(60, 20)
	assert.Contains(t, model.View(), "Found handler")

	// After clearing reasoning, stale spinner ticks are ignored and return nil.
	model, clearCmd := model.Update(history.ReasoningClear{})
	assert.Nil(t, clearCmd)
	assert.Contains(t, model.View(), "Welcome banner")
	assert.NotContains(t, model.View(), "Found handler")

	model, staleCmd := model.Update(tickCmd())
	assert.Nil(t, staleCmd)
	assert.NotContains(t, model.View(), "Found handler")
}

func TestModelReasoningDeltaAccumulation(t *testing.T) {
	t.Parallel()

	llmInfo := &llms.LLMInfo{Type: llms.LLMTypeClaude, ModelName: "claude-sonnet"}

	tests := []struct {
		name     string
		deltas   []string
		wantText string
	}{
		{
			name:     "word fragments are concatenated",
			deltas:   []string{"Check", "ing", " the", " files"},
			wantText: "Checking the files",
		},
		{
			name:     "whitespace-only deltas mid-stream are preserved",
			deltas:   []string{"Reading", " ", "config"},
			wantText: "Reading config",
		},
		{
			name:     "leading whitespace-only delta is dropped",
			deltas:   []string{"\n\n", "Planning", " changes"},
			wantText: "Planning changes",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			model, err := history.New(&history.Opts{Width: 80, Height: 24, InitContent: "Init banner"})
			require.NoError(t, err)

			tickCmds := 0

			for _, delta := range tt.deltas {
				var cmd tea.Cmd

				model, cmd = model.Update(history.ReasoningUpdate{LLMInfo: llmInfo, Delta: delta})
				if cmd != nil {
					tickCmds++
				}
			}

			assert.Equal(t, 1, tickCmds, "spinner should be started exactly once per reasoning bubble")
			assert.Contains(t, model.View(), tt.wantText)
			assert.Empty(t, model.Content(), "ephemeral reasoning must be excluded from Content()")
		})
	}
}

func TestModelReasoningRestartsFreshAfterClear(t *testing.T) {
	t.Parallel()

	llmInfo := &llms.LLMInfo{Type: llms.LLMTypeChatGPT, ModelName: "gpt-5"}

	tests := []struct {
		name     string
		clearMsg tea.Msg
	}{
		{
			name: "streamed assistant text",
			clearMsg: history.ContentUpdate{Message: llms.NewMessage(
				llms.WithID("assistant-1"),
				llms.WithRole(llms.RoleAssistant),
				llms.WithLLMInfo(llmInfo),
				llms.WithTextContent("Partial answer"),
			)},
		},
		{
			name: "tool call result",
			clearMsg: history.ContentUpdate{Message: llms.NewMessage(
				llms.WithID("tool-1"),
				llms.WithRole(llms.RoleTool),
				llms.WithTextContent("file contents"),
				llms.WithToolCalls(llms.ToolCall{ID: "call-1", Name: "read_file"}),
			)},
		},
		{
			name:     "reasoning clear",
			clearMsg: history.ReasoningClear{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			model, err := history.New(&history.Opts{Width: 80, Height: 30, InitContent: "Init banner"})
			require.NoError(t, err)

			model, _ = model.Update(history.ReasoningUpdate{LLMInfo: llmInfo, Delta: "First thought"})
			require.Contains(t, model.View(), "First thought")

			model, _ = model.Update(tt.clearMsg)

			model, cmd := model.Update(history.ReasoningUpdate{LLMInfo: llmInfo, Delta: "Second thought"})
			assert.NotNil(t, cmd, "a new reasoning bubble should restart the spinner")

			view := model.View()
			assert.Contains(t, view, "Second thought")
			assert.NotContains(t, view, "First thought", "stale reasoning must not leak into the next bubble")
		})
	}
}

type reasoningClearTestCase struct {
	name              string
	seedUserMessage   bool
	clearMsg          tea.Msg
	wantViewContains  string
	wantViewExcludes  string
	wantContentNonNil bool
}

func reasoningClearTestCases(llmInfo *llms.LLMInfo) []reasoningClearTestCase {
	return []reasoningClearTestCase{
		{
			name:            "replaced by assistant message",
			seedUserMessage: true,
			clearMsg: history.ContentUpdate{
				Message: llms.NewMessage(
					llms.WithID("assistant-1"),
					llms.WithRole(llms.RoleAssistant),
					llms.WithLLMInfo(llmInfo),
					llms.WithTextContent("Here is the answer."),
				),
			},
			wantViewContains:  "Here is the answer.",
			wantViewExcludes:  "Reasoning summary",
			wantContentNonNil: true,
		},
		{
			name:            "replaced by tool call result message",
			seedUserMessage: true,
			clearMsg: history.ContentUpdate{
				Message: llms.NewMessage(
					llms.WithID("tool-1"),
					llms.WithRole(llms.RoleTool),
					llms.WithTextContent("file contents"),
					llms.WithToolCalls(llms.ToolCall{ID: "call-1", Name: "read_file"}),
				),
			},
			wantViewContains:  "file contents",
			wantViewExcludes:  "Reasoning summary",
			wantContentNonNil: true,
		},
		{
			name:             "cleared by empty content refresh restores init content",
			seedUserMessage:  false,
			clearMsg:         history.ContentRefresh{Log: nil},
			wantViewContains: "Init banner",
			wantViewExcludes: "Reasoning summary",
		},
		{
			name:             "cleared by reasoning clear restores init content when log is empty",
			seedUserMessage:  false,
			clearMsg:         history.ReasoningClear{},
			wantViewContains: "Init banner",
			wantViewExcludes: "Reasoning summary",
		},
		{
			name:              "cleared by reasoning clear preserves prior log content",
			seedUserMessage:   true,
			clearMsg:          history.ReasoningClear{},
			wantViewContains:  "initial question",
			wantViewExcludes:  "Reasoning summary",
			wantContentNonNil: true,
		},
	}
}

func TestModelReasoningClearedByEvents(t *testing.T) {
	t.Parallel()

	llmInfo := &llms.LLMInfo{
		Type:      llms.LLMTypeGemini,
		ModelName: "gemini-2.5-pro",
	}

	for _, tt := range reasoningClearTestCases(llmInfo) {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			model, err := history.New(&history.Opts{
				Width:       80,
				Height:      30,
				InitContent: "Init banner",
			})
			require.NoError(t, err)

			if tt.seedUserMessage {
				model, _ = model.Update(history.ContentUpdate{
					Message: llms.NewMessage(
						llms.WithID("user-1"),
						llms.WithRole(llms.RoleUser),
						llms.WithTextContent("initial question"),
					),
				})
			}

			model, cmd := model.Update(history.ReasoningUpdate{
				LLMInfo: llmInfo,
				Delta:   "Evaluating options",
			})
			require.NotNil(t, cmd)
			require.Contains(t, model.View(), "Evaluating options")

			model, _ = model.Update(tt.clearMsg)

			assert.Contains(t, model.View(), tt.wantViewContains)
			assert.NotContains(t, model.View(), tt.wantViewExcludes)
			assert.NotContains(t, model.View(), "Evaluating options")

			if tt.wantContentNonNil {
				assert.NotEmpty(t, model.Content())
			} else {
				assert.Empty(t, model.Content())
			}
		})
	}
}

func TestModelRendersAndUpdatesServerToolBubblesInPlace(t *testing.T) {
	t.Parallel()

	model, err := history.New(&history.Opts{
		Width:  80,
		Height: 30,
	})
	require.NoError(t, err)

	llmInfo := &llms.LLMInfo{Type: llms.LLMTypeChatGPT, ModelName: "gpt-5"}

	inProgress := llms.NewMessage(
		llms.WithID("resp_1"),
		llms.WithRole(llms.RoleAssistant),
		llms.WithLLMInfo(llmInfo),
		llms.WithBlocks(
			llms.ServerToolContentBlock(llms.ServerToolBlock{
				ID:     "ws_1",
				Name:   "web_search",
				Status: llms.ServerToolStatusSearching,
			}),
		),
	)

	model, _ = model.Update(history.ContentUpdate{Message: inProgress})
	assert.Contains(t, model.Content(), "Server tool: web_search")
	assert.Contains(t, model.Content(), "Searching...")

	completed := inProgress.Update(
		llms.WithServerToolUpdate(llms.ServerToolBlock{
			ID:      "ws_1",
			Name:    "web_search",
			Status:  llms.ServerToolStatusCompleted,
			Action:  llms.ServerToolActionSearch,
			Queries: []string{"smoke tui"},
		}),
		llms.WithTextDelta("m1", "Here is the answer."),
		llms.WithTextCitation("m1", llms.Citation{URL: "https://example.com", Title: "Example"}),
	)

	model, _ = model.Update(history.ContentUpdate{Message: completed})
	assert.Contains(t, model.Content(), "Server tool: web_search")
	assert.Contains(t, model.Content(), "smoke tui")
	assert.NotContains(t, model.Content(), "Searching...")
	assert.Contains(t, model.Content(), "Here is the answer.")
	assert.Contains(t, model.Content(), "Sources:")
	assert.Contains(t, model.Content(), "Example")
}
