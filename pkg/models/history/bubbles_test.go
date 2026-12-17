package history_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/cneill/smoke/internal/uimsg"
	"github.com/cneill/smoke/pkg/ask"
	"github.com/cneill/smoke/pkg/commands"
	"github.com/cneill/smoke/pkg/commands/handlers/mode"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/models/history"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	helloText          = "hello"
	internalErrorTitle = "⛔ Internal error"
)

type bubbleExpectation struct {
	name         string
	item         any
	wantTitle    string
	wantText     string
	markdown     bool
	structured   bool
	empty        bool
	contentEmpty bool
}

func TestBubbleForHistoryItem(t *testing.T) {
	t.Parallel()

	styles := history.InitStyles(80)
	now := time.Date(2026, 5, 25, 14, 0, 0, 0, time.UTC)
	tests := bubbleForHistoryItemTests(now)

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			bubbles := history.BubblesForHistoryItem(tt.item, styles)
			if tt.empty {
				assert.Empty(t, bubbles)

				return
			}

			require.Len(t, bubbles, 1)
			bubble := bubbles[0]

			assert.Equal(t, tt.wantTitle, bubble.TitleText)
			assert.Equal(t, tt.wantText, bubble.ContentText())
			assert.Equal(t, tt.markdown, bubble.ContentIsMarkdown())
			assert.Equal(t, tt.structured, bubble.ContentIsStructured())
			assert.Equal(t, tt.empty, bubble.IsEmpty())
			assert.Equal(t, tt.contentEmpty, bubble.ContentIsEmpty())
		})
	}
}

func bubbleForHistoryItemTests(now time.Time) []bubbleExpectation { //nolint:funlen
	return []bubbleExpectation{
		{
			name: "user llm message",
			item: func() *llms.Message {
				msg := llms.NewMessage(
					llms.WithID("msg-1"),
					llms.WithRole(llms.RoleUser),
					llms.WithTextContent(helloText),
				)
				msg.Added = now

				return msg
			}(),
			wantTitle: "👤 User",
			wantText:  helloText,
			markdown:  true,
		},
		{
			name: "history update with markdown text",
			item: commands.HistoryUpdateMessage{
				PromptMessage: commands.PromptMessage{Command: "help"},
				Message:       "**hello**",
			},
			wantTitle: "⚙️ Help command result",
			wantText:  "**hello**",
			markdown:  true,
		},
		{
			name: "history update with structured content",
			item: commands.HistoryUpdateMessage{
				PromptMessage: commands.PromptMessage{Command: "info"},
				Content: &uimsg.HistoryContent{
					Blocks: []uimsg.HistoryBlock{
						{Type: uimsg.HistoryBlockText, Text: helloText},
					},
				},
			},
			wantTitle:  "⚙️ Info command result",
			structured: true,
		},
		{
			name:         "mode message",
			item:         mode.Message{Mode: "chat", Message: "Switched"},
			wantTitle:    "Chat mode",
			empty:        false,
			contentEmpty: true,
		},
		{
			name:      "ask request",
			item:      ask.RequestMessage{Question: "Proceed?", Options: []string{"Yes"}},
			wantTitle: "Question",
			wantText:  "Proceed?\n\n1. Yes\nnone. None of the above",
		},
		{
			name:      "uimsg error",
			item:      uimsg.ToError(fmt.Errorf("boom")),
			wantTitle: "⛔ Error",
			wantText:  "boom",
		},
		{
			name:      "plain string",
			item:      "mystery",
			wantTitle: "❓ Unknown message",
			wantText:  "mystery",
		},
		{
			name:      "unsupported type becomes internal error bubble",
			item:      123,
			wantTitle: internalErrorTitle,
			wantText:  "history received unsupported message type int",
		},
		{
			name: "empty assistant message = empty bubble",
			item: func() *llms.Message {
				msg := llms.NewMessage(
					llms.WithID("msg-1"),
					llms.WithRole(llms.RoleAssistant),
					llms.WithTextContent(""),
					llms.WithLLMInfo(&llms.LLMInfo{
						Type:      llms.LLMTypeOllama,
						ModelName: "happy model",
					}),
				)
				msg.Added = now

				return msg
			}(),
			empty:        true,
			contentEmpty: true,
		},
	}
}

func TestRendererRenderBubble(t *testing.T) {
	t.Parallel()

	renderer, err := history.NewRenderer(80)
	require.NoError(t, err)

	structured := renderer.RenderBubble(history.Bubble{
		Style:     renderer.Styles().CommandBubble,
		TitleText: "Structured",
		Content: history.StructuredContent(&uimsg.HistoryContent{
			Blocks: []uimsg.HistoryBlock{{
				Type:  uimsg.HistoryBlockFields,
				Title: "Session info",
				Fields: []uimsg.HistoryField{
					uimsg.NewField("Provider", "ollama"),
				},
			}},
		}),
	})

	assert.Contains(t, structured, "Session info")
	assert.Contains(t, structured, "Provider")

	plain := renderer.RenderBubble(history.Bubble{
		Style:     renderer.Styles().SessionBubble,
		TitleText: "Plain",
		Content:   history.PlainTextContent(strings.Repeat("word ", 20)),
	})

	assert.Contains(t, plain, "Plain")
	assert.Contains(t, plain, "word")
}

func TestBubblesForAssistantServerToolsAndCitations(t *testing.T) {
	t.Parallel()

	styles := history.InitStyles(80)
	llmInfo := &llms.LLMInfo{Type: llms.LLMTypeChatGPT, ModelName: "gpt-5"}

	msg := llms.NewMessage(
		llms.WithID("resp_1"),
		llms.WithRole(llms.RoleAssistant),
		llms.WithLLMInfo(llmInfo),
		llms.WithBlocks(
			llms.Block{Text: &llms.TextBlock{ID: "m1", Text: "Checking now."}},
			llms.ServerToolContentBlock(llms.ServerToolBlock{
				ID:     "ws_1",
				Name:   "web_search",
				Status: llms.ServerToolStatusInProgress,
			}),
			llms.ServerToolContentBlock(llms.ServerToolBlock{
				ID:     "ws_2",
				Name:   "x_search",
				Status: llms.ServerToolStatusCompleted,
				Input:  `{"query":"smoke"}`,
			}),
			llms.Block{Text: &llms.TextBlock{
				ID:   "m2",
				Text: "See https://example.com for details.",
				Citations: []llms.Citation{
					{URL: "https://example.com", Title: "Example"},
					{URL: "https://example.com", Title: "Example"},
				},
			}},
		),
	)

	bubbles := history.BubblesForHistoryItem(msg, styles)
	require.Len(t, bubbles, 4)

	assert.Equal(t, "🤖 chatgpt (gpt-5)", bubbles[0].TitleText)
	assert.Equal(t, "Checking now.", bubbles[0].ContentText())

	assert.Equal(t, "🌐 Server tool: web_search", bubbles[1].TitleText)
	assert.Contains(t, bubbles[1].SubtitleText, "in_progress")
	assert.Equal(t, "*Running...*", bubbles[1].ContentText())

	assert.Equal(t, "🌐 Server tool: x_search", bubbles[2].TitleText)
	assert.NotContains(t, bubbles[2].SubtitleText, "completed")
	assert.Equal(t, "**Query:** `smoke`", bubbles[2].ContentText())

	assert.Equal(t, "🤖 chatgpt (gpt-5)", bubbles[3].TitleText)
	assert.Contains(t, bubbles[3].ContentText(), "See https://example.com for details.")
	assert.Contains(t, bubbles[3].ContentText(), "**Sources:**\n- [Example](https://example.com)")
	assert.Equal(t, 1, strings.Count(bubbles[3].ContentText(), "- [Example](https://example.com)"))
}

func TestBubblesForAssistantReordersCompletedServerToolsBeforeFinalText(t *testing.T) {
	t.Parallel()

	styles := history.InitStyles(80)
	llmInfo := &llms.LLMInfo{Type: llms.LLMTypeGrok, ModelName: "grok-4"}
	toolBlock := func(id, name string, status llms.ServerToolStatus, query string) llms.Block {
		return llms.ServerToolContentBlock(llms.ServerToolBlock{
			ID: id, Name: name, Status: status, Input: `{"query":"` + query + `"}`,
		})
	}

	tests := []struct {
		name         string
		blocks       []llms.Block
		wantTitles   []string
		wantContents []string
	}{
		{
			name: "completed_server_tool_moves_before_final_text",
			blocks: []llms.Block{
				{Text: &llms.TextBlock{ID: "m1", Text: "Final answer."}},
				toolBlock("ct_1", "web_search", llms.ServerToolStatusCompleted, "smoke"),
			},
			wantTitles:   []string{"🌐 Server tool: web_search", "🤖 grok (grok-4)"},
			wantContents: []string{"**Query:** `smoke`", "Final answer."},
		},
		{
			name: "in_progress_server_tool_stays_at_bottom",
			blocks: []llms.Block{
				{Text: &llms.TextBlock{ID: "m1", Text: "Final answer."}},
				toolBlock("ct_1", "web_search", llms.ServerToolStatusInProgress, "smoke"),
			},
			wantTitles:   []string{"🤖 grok (grok-4)", "🌐 Server tool: web_search"},
			wantContents: []string{"Final answer.", "**Query:** `smoke`"},
		},
		{
			name: "interleaved_blocks_preserved_when_moving_trailing_server_tool",
			blocks: []llms.Block{
				{Text: &llms.TextBlock{ID: "m1", Text: "Intro."}},
				toolBlock("ct_1", "web_search", llms.ServerToolStatusCompleted, "first"),
				{Text: &llms.TextBlock{ID: "m2", Text: "Final answer."}},
				toolBlock("ct_2", "x_search", llms.ServerToolStatusCompleted, "second"),
			},
			wantTitles:   []string{"🤖 grok (grok-4)", "🌐 Server tool: web_search", "🌐 Server tool: x_search", "🤖 grok (grok-4)"},
			wantContents: []string{"Intro.", "**Query:** `first`", "**Query:** `second`", "Final answer."},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			msg := llms.NewMessage(
				llms.WithID("resp_1"),
				llms.WithRole(llms.RoleAssistant),
				llms.WithLLMInfo(llmInfo),
				llms.WithBlocks(test.blocks...),
			)

			bubbles := history.BubblesForHistoryItem(msg, styles)
			require.Len(t, bubbles, len(test.wantTitles))

			gotTitles := make([]string, len(bubbles))
			gotContents := make([]string, len(bubbles))

			for idx, bubble := range bubbles {
				gotTitles[idx] = bubble.TitleText
				gotContents[idx] = bubble.ContentText()
			}

			assert.Equal(t, test.wantTitles, gotTitles)
			assert.Equal(t, test.wantContents, gotContents)
		})
	}
}
