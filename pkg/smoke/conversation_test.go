package smoke //nolint:testpackage

import (
	"context"
	"errors"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type fakeLLM struct {
	info *llms.LLMInfo
}

func (f fakeLLM) LLMInfo() *llms.LLMInfo                                             { return f.info }
func (f fakeLLM) StartConversation(context.Context, *llms.Session) llms.Conversation { return nil }
func (f fakeLLM) RequiresSessionSystem() bool                                        { return false }

func TestConversationLoopEmitsReasoningDeltasAndEndsTurn(t *testing.T) { //nolint:funlen
	t.Parallel()

	llmInfo := &llms.LLMInfo{Type: llms.LLMTypeChatGPT, ModelName: "gpt-5"}
	final := llms.NewMessage(
		llms.WithID("assistant-1"),
		llms.WithRole(llms.RoleAssistant),
		llms.WithLLMInfo(llmInfo),
		llms.WithTextContent("Hello there"),
	)

	tests := []struct {
		name        string
		events      []llms.Event
		closeEvents bool
		cancelCtx   bool
		want        []string
	}{
		{
			name: "reasoning deltas are forwarded raw, not accumulated",
			events: []llms.Event{
				llms.EventReasoningDelta{ID: "r1", Text: "Think"},
				llms.EventReasoningDelta{ID: "r1", Text: "ing"},
				llms.EventReasoningDelta{ID: "r1", Text: " "},
				llms.EventTextDelta{ID: "assistant-1", Text: "Hello"},
				llms.EventTextDelta{ID: "assistant-1", Text: " there"},
				llms.EventFinalMessage{Message: final},
				llms.EventDone{},
			},
			want: []string{
				"reasoning:Think",
				"reasoning:ing",
				"reasoning: ",
				"stream:Hello",
				"stream:Hello there",
				"response:Hello there",
				"turn_ended",
			},
		},
		{
			name: "error mid-reasoning still ends the turn",
			events: []llms.Event{
				llms.EventReasoningDelta{ID: "r1", Text: "Thinking"},
				llms.EventError{Err: errors.New("boom")},
			},
			want: []string{"reasoning:Thinking", "error", "turn_ended"},
		},
		{
			name:        "closed event channel ends the turn",
			events:      []llms.Event{llms.EventReasoningDelta{ID: "r1", Text: "Thinking"}},
			closeEvents: true,
			want:        []string{"reasoning:Thinking", "turn_ended"},
		},
		{
			name:      "canceled context ends the turn",
			cancelCtx: true,
			want:      []string{"turn_ended"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			manager, err := tools.NewManager(&tools.ManagerOpts{ProjectPath: t.TempDir(), SessionName: "test-session"})
			require.NoError(t, err)

			events := make(chan llms.Event, len(tt.events))
			for _, event := range tt.events {
				events <- event
			}

			if tt.closeEvents {
				close(events)
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			if tt.cancelCtx {
				cancel()
			}

			var got []string

			smokeInstance := &Smoke{
				llm:        fakeLLM{info: llmInfo},
				teaEmitter: func(msg tea.Msg) { got = append(got, describeEmitted(t, msg)) },
			}

			smokeInstance.conversationLoop(ctx, testSession(t, manager), &fakeConversation{events: events})

			assert.Equal(t, tt.want, got)
		})
	}
}

// describeEmitted reduces emitted UI messages to comparable strings, keeping the raw reasoning delta text.
func describeEmitted(t *testing.T, msg tea.Msg) string {
	t.Helper()

	switch msg := msg.(type) {
	case AssistantReasoningDeltaMessage:
		return "reasoning:" + msg.Text
	case AssistantUpdatedStreamMessage:
		return "stream:" + msg.Message.TextContent()
	case AssistantResponseMessage:
		if msg.Err != nil {
			return "error"
		}

		return "response:" + msg.Message.TextContent()
	case AssistantTurnEndedMessage:
		return "turn_ended"
	default:
		t.Fatalf("unexpected emitted message type %T", msg)
		return ""
	}
}

func TestConversationLoopStreamsServerToolsAndCitations(t *testing.T) {
	t.Parallel()

	llmInfo := &llms.LLMInfo{Type: llms.LLMTypeChatGPT, ModelName: "gpt-5"}
	final := llms.NewMessage(
		llms.WithID("resp_1"),
		llms.WithRole(llms.RoleAssistant),
		llms.WithLLMInfo(llmInfo),
		llms.WithBlocks(
			llms.ServerToolContentBlock(llms.ServerToolBlock{
				ID:      "ws_1",
				Name:    "web_search",
				Status:  llms.ServerToolStatusCompleted,
				Action:  llms.ServerToolActionSearch,
				Queries: []string{"smoke"},
			}),
			llms.Block{
				Text: &llms.TextBlock{
					ID:        "msg_1",
					Text:      "Found it.",
					Citations: []llms.Citation{{URL: "https://example.com", Title: "Example"}},
				},
			},
		),
	)

	inputEvents := []llms.Event{
		llms.EventServerToolUpdate{ID: "resp_1", Tool: llms.ServerToolBlock{ID: "ws_1", Name: "web_search", Status: llms.ServerToolStatusInProgress}},
		llms.EventServerToolUpdate{
			ID: "resp_1",
			Tool: llms.ServerToolBlock{
				ID:      "ws_1",
				Name:    "web_search",
				Status:  llms.ServerToolStatusCompleted,
				Action:  llms.ServerToolActionSearch,
				Queries: []string{"smoke"},
			},
		},
		llms.EventTextDelta{ID: "resp_1", BlockID: "msg_1", Text: "Found "},
		llms.EventTextDelta{ID: "resp_1", BlockID: "msg_1", Text: "it."},
		llms.EventTextCitation{ID: "resp_1", BlockID: "msg_1", Citation: llms.Citation{URL: "https://example.com", Title: "Example"}},
		llms.EventFinalMessage{Message: final},
		llms.EventDone{},
	}

	events := make(chan llms.Event, len(inputEvents))
	for _, evt := range inputEvents {
		events <- evt
	}

	manager, err := tools.NewManager(&tools.ManagerOpts{ProjectPath: t.TempDir(), SessionName: "test-session"})
	require.NoError(t, err)

	var streamed []*llms.Message

	smokeInstance := &Smoke{
		llm: fakeLLM{info: llmInfo},
		teaEmitter: func(msg tea.Msg) {
			if streamMsg, ok := msg.(AssistantUpdatedStreamMessage); ok {
				streamed = append(streamed, streamMsg.Message)
			}
		},
	}

	smokeInstance.conversationLoop(t.Context(), testSession(t, manager), &fakeConversation{events: events})

	require.Len(t, streamed, 5)
	assert.Equal(t, "resp_1", streamed[0].ID)
	require.Len(t, streamed[0].Blocks, 1)
	assert.Equal(t, llms.ServerToolStatusInProgress, streamed[0].Blocks[0].ServerTool.Status)
	assert.Equal(t, llms.ServerToolStatusCompleted, streamed[1].Blocks[0].ServerTool.Status)

	last := streamed[4]
	require.Len(t, last.Blocks, 2)
	assert.Equal(t, llms.BlockTypeServerTool, last.Blocks[0].Type())
	assert.Equal(t, llms.BlockTypeText, last.Blocks[1].Type())
	assert.Equal(t, "Found it.", last.Blocks[1].Text.Text)
	assert.Equal(t, llms.Citations{{URL: "https://example.com", Title: "Example"}}, last.Blocks[1].Text.Citations)
}
