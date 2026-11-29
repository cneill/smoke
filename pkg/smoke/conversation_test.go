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
