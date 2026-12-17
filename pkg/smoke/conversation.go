package smoke

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cneill/smoke/internal/uimsg"
	"github.com/cneill/smoke/pkg/llms"
)

func (s *Smoke) conversationLoop(ctx context.Context, session *llms.Session, conversation llms.Conversation) { //nolint:cyclop
	// Ensure that we always terminate the turn neatly so that e.g. reasoning messages don't show up after a user
	// cancels the loop early via the UI.
	defer s.teaEmitter(AssistantTurnEndedMessage{})

	eventsChan := conversation.Events()

	// TODO: smoke message type for returning an error tea.Msg to the UI for things that aren't conversation related,
	// instead of slog.Error()? Channel?

	var pendingMessage *llms.Message

	for {
		select {
		case <-ctx.Done():
			return
		case event, ok := <-eventsChan:
			if !ok {
				return
			}

			switch event := event.(type) {
			case llms.EventDone:
				return
			case llms.EventError:
				slog.Error("conversation error", "error", event.Err)
				s.teaEmitter(AssistantResponseMessage{
					Err: uimsg.ToError(fmt.Errorf("conversation error: %w", event.Err)),
				})
				conversation.Cancel(event.Err)

				return
			case llms.EventFinalMessage:
				pendingMessage = nil

				if err := session.AddMessage(event.Message); err != nil {
					slog.Error("failed to add assistant message to session", "error", err)
					return
				}

				slog.Debug("Got final assistant message", "message", event.Message)

				s.teaEmitter(AssistantResponseMessage{
					Message: event.Message,
				})
			case llms.EventReasoningDelta:
				// The UI accumulates deltas itself; it resets whenever new content lands in the history.
				s.teaEmitter(AssistantReasoningDeltaMessage{
					LLMInfo: s.llm.LLMInfo(),
					Text:    event.Text,
				})
			case llms.EventTextDelta:
				pendingMessage = s.emitPendingUpdate(pendingMessage, event.ID, llms.WithTextDelta(event.BlockID, event.Text))
			case llms.EventTextCitation:
				pendingMessage = s.emitPendingUpdate(pendingMessage, event.ID, llms.WithTextCitation(event.BlockID, event.Citation))
			case llms.EventServerToolUpdate:
				pendingMessage = s.emitPendingUpdate(pendingMessage, event.ID, llms.WithServerToolUpdate(event.Tool))
			case llms.EventToolCallResults:
				s.teaEmitter(ToolCallResponseMessage{
					Messages: event.Messages,
				})
			case llms.EventToolCallsRequested:
				// Only flush to history when there are server tools or text; client-tool-only turns should not spawn
				// an extra "Tool calls:" assistant bubble during live streaming.
				if event.Message.HasServerTools() || strings.TrimSpace(event.Message.TextContent()) != "" {
					s.teaEmitter(AssistantUpdatedStreamMessage{
						Message: event.Message,
					})
				}

				pendingMessage = nil

				if err := runToolCalls(ctx, session, conversation, event.Message); err != nil {
					slog.Error("failed to run tool calls", "error", err)
					conversation.Cancel(err)

					return
				}
			case llms.EventUsageUpdate:
				session.UpdateUsage(event.InputTokens, event.OutputTokens)
				s.teaEmitter(UsageUpdateMessage{
					ContextWindowTokens: session.GetUsage().CurrentContextWindowTokens,
				})
			}
		}
	}
}

func (s *Smoke) emitPendingUpdate(pending *llms.Message, id string, opt llms.MessageOpt) *llms.Message {
	// TODO: debounce?
	// TODO: this seems slightly gross to do here...
	if pending == nil {
		pending = llms.NewMessage(
			llms.WithRole(llms.RoleAssistant),
			llms.WithID(id),
			llms.WithLLMInfo(s.llm.LLMInfo()),
			opt,
		)
	} else {
		pending = pending.Update(opt)
	}

	s.teaEmitter(AssistantUpdatedStreamMessage{
		Message: pending,
	})

	return pending
}

// runToolCalls records the assistant's tool call request in the session, executes each requested tool call, records
// the results, and then signals the conversation to continue.
func runToolCalls(ctx context.Context, session *llms.Session, conversation llms.Conversation, msg *llms.Message) error {
	if err := session.AddMessage(msg); err != nil {
		return fmt.Errorf("failed to add assistant tool call message to session: %w", err)
	}

	slog.Debug("Got assistant tool call message", "message", msg)

	for _, toolCall := range msg.ToolCalls() {
		resultsMsg := toolCallResultMessage(ctx, session, toolCall)

		if err := session.AddMessage(resultsMsg); err != nil {
			return fmt.Errorf("failed to add tool call result message to session: %w", err)
		}
	}

	if err := conversation.Continue(ctx); err != nil {
		return fmt.Errorf("failed to continue conversation after tool calls: %w", err)
	}

	return nil
}
