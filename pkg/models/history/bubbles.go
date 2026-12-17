package history

import (
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cneill/smoke/internal/uimsg"
	"github.com/cneill/smoke/pkg/ask"
	"github.com/cneill/smoke/pkg/commands"
	"github.com/cneill/smoke/pkg/commands/handlers/load"
	"github.com/cneill/smoke/pkg/commands/handlers/mode"
	"github.com/cneill/smoke/pkg/commands/handlers/session"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/utils"
)

type bubbleContentKind uint8

const (
	bubbleContentEmpty bubbleContentKind = iota
	bubbleContentPlainText
	bubbleContentStyledText
	bubbleContentMarkdown
	bubbleContentStructured
)

type BubbleContent struct {
	kind       bubbleContentKind
	text       string
	structured *uimsg.HistoryContent
}

func PlainTextContent(text string) BubbleContent {
	return BubbleContent{kind: bubbleContentPlainText, text: text}
}

func StyledTextContent(text string) BubbleContent {
	return BubbleContent{kind: bubbleContentStyledText, text: text}
}

func MarkdownContent(text string) BubbleContent {
	return BubbleContent{kind: bubbleContentMarkdown, text: text}
}

func StructuredContent(content *uimsg.HistoryContent) BubbleContent {
	return BubbleContent{kind: bubbleContentStructured, structured: content}
}

// Bubble pairs a BubbleStyle with the runtime content to be rendered.
type Bubble struct {
	Style        BubbleStyle
	TitleText    string
	SubtitleText string
	Content      BubbleContent
}

func (b Bubble) IsEmpty() bool {
	return b.TitleIsEmpty() && b.ContentIsEmpty()
}

func (b Bubble) TitleIsEmpty() bool {
	return b.TitleText == "" && b.SubtitleText == ""
}

func (b Bubble) ContentText() string {
	return b.Content.text
}

func (b Bubble) ContentIsEmpty() bool {
	return b.Content.kind == bubbleContentEmpty
}

func (b Bubble) ContentIsMarkdown() bool {
	return b.Content.kind == bubbleContentMarkdown
}

func (b Bubble) ContentIsStructured() bool {
	return b.Content.kind == bubbleContentStructured
}

func (b Bubble) StructuredContent() *uimsg.HistoryContent {
	return b.Content.structured
}

// BubbleForReasoning builds a muted ephemeral bubble for an active reasoning summary.
func BubbleForReasoning(llmInfo *llms.LLMInfo, text, spinnerFrame string, styles Styles) Bubble {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return Bubble{}
	}

	title := "Thinking"
	if llmInfo != nil && (llmInfo.Type != "" || llmInfo.ModelName != "") {
		title = fmt.Sprintf("%s (%s) thinking", llmInfo.Type, llmInfo.ModelName)
	}

	if spinnerFrame != "" {
		title = spinnerFrame + " " + title
	}

	return Bubble{
		Style:        styles.ReasoningBubble,
		TitleText:    title,
		SubtitleText: "Reasoning summary",
		Content:      StyledTextContent(trimmed),
	}
}

// BubblesForHistoryItem takes any item in the history log and translates it into one or more Bubbles for rendering.
func BubblesForHistoryItem(item any, styles Styles) []Bubble {
	switch item := item.(type) {
	case *llms.Message:
		return bubblesForLLMMessage(item, styles)
	case commands.Message:
		return []Bubble{bubbleForCommandMessage(item, styles)}
	case ask.Message:
		return []Bubble{bubbleForAskMessage(item, styles)}
	case *uimsg.Error:
		return []Bubble{{
			Style:     styles.ErrorBubble,
			TitleText: "⛔ Error",
			Content:   PlainTextContent(item.Error()),
		}}
	case string:
		return []Bubble{{
			Style:     styles.UnknownBubble,
			TitleText: "❓ Unknown message",
			Content:   PlainTextContent(item),
		}}
	default:
		return []Bubble{unsupportedHistoryItemBubble(styles, item)}
	}
}

func assistantRoleContentText(msg *llms.Message, contentText string) string {
	// TODO: currently, tool calls are never populated on the assistant message... not sure if they should be
	if !msg.HasToolCalls() {
		return contentText
	}

	var sb strings.Builder
	sb.WriteString(contentText)

	if strings.TrimSpace(contentText) != "" {
		sb.WriteString("\n\n")
	}

	sb.WriteString("Tool calls:\n")

	for _, toolCall := range msg.ToolCalls() {
		fmt.Fprintf(&sb, "- `%s`: `%s`\n", toolCall.Name, toolCall.ArgsString())
	}

	return sb.String()
}

func toolRoleContentText(msg *llms.Message, contentText string) (string, error) {
	toolCalls := msg.ToolCalls()
	if n := len(toolCalls); n != 1 {
		return "", fmt.Errorf("invalid number of calls (%d) in tool role message; expecting 1", n)
	}

	var sb strings.Builder
	sb.WriteString(contentText)

	if strings.TrimSpace(contentText) != "" {
		sb.WriteString("\n\n")
	}

	fmt.Fprintf(&sb, "Tool call to %q with args: %s", toolCalls[0].Name, toolCalls[0].ArgsString())

	return sb.String(), nil
}

func bubblesForLLMMessage(msg *llms.Message, styles Styles) []Bubble {
	if err := msg.OK(); err != nil {
		return []Bubble{invalidLLMMessageBubble(msg, styles, err)}
	}

	if msg.Role == llms.RoleAssistant {
		return assistantBubbles(msg, styles)
	}

	var (
		style       BubbleStyle
		titleText   string
		contentText = msg.TextContent()
	)

	switch msg.Role { //nolint:exhaustive
	case llms.RoleUser:
		style = styles.UserBubble
		titleText = "👤 User"
	case llms.RoleTool:
		style = styles.ToolBubble
		titleText = "🔧 Tool"

		text, err := toolRoleContentText(msg, contentText)
		if err != nil {
			return []Bubble{invalidLLMMessageBubble(msg, styles, err)}
		}

		contentText = text
	case llms.RoleSystem:
		style = styles.SystemBubble
		titleText = "🖥️ System"
	case llms.RoleUnknown:
		style = styles.UnknownBubble
		titleText = "❓ Unknown Role"
	}

	return []Bubble{{
		Style:        style,
		TitleText:    titleText,
		SubtitleText: msg.Added.Format(time.DateTime),
		Content:      llmBubbleContent(msg, contentText),
	}}
}

func assistantBubbles(msg *llms.Message, styles Styles) []Bubble {
	titleText := "🤖 Assistant"
	if msg.LLMInfo != nil {
		titleText = fmt.Sprintf("🤖 %s (%s)", msg.LLMInfo.Type, msg.LLMInfo.ModelName)
	}

	timestamp := msg.Added.Format(time.DateTime)
	blocks := orderedAssistantDisplayBlocks(msg.Blocks)
	lastTextBlockIdx := lastNonEmptyTextBlockIndex(blocks)
	bubbles := make([]Bubble, 0, len(blocks))

	for idx, block := range blocks {
		switch block.Type() {
		case llms.BlockTypeText:
			rendered := block.Text.RenderMarkdown()
			if strings.TrimSpace(rendered) == "" {
				continue
			}

			if idx == lastTextBlockIdx {
				rendered = assistantRoleContentText(msg, rendered)
			}

			bubbles = append(bubbles, Bubble{
				Style:        styles.AssistantBubble,
				TitleText:    titleText,
				SubtitleText: timestamp,
				Content:      MarkdownContent(rendered),
			})
		case llms.BlockTypeServerTool:
			bubbles = append(bubbles, serverToolBubble(block.ServerTool, timestamp, styles))
		case llms.BlockTypeImage, llms.BlockTypeToolCall, llms.BlockTypeReasoning, llms.BlockTypeUnknown:
		}
	}

	if msg.HasToolCalls() && lastTextBlockIdx == -1 {
		bubbles = append(bubbles, Bubble{
			Style:        styles.AssistantBubble,
			TitleText:    titleText,
			SubtitleText: timestamp,
			Content:      MarkdownContent(assistantRoleContentText(msg, "")),
		})
	}

	return bubbles
}

func lastNonEmptyTextBlockIndex(blocks llms.Blocks) int {
	lastIdx := -1

	for idx, block := range blocks {
		if block.Type() == llms.BlockTypeText && strings.TrimSpace(block.Text.RenderMarkdown()) != "" {
			lastIdx = idx
		}
	}

	return lastIdx
}

// orderedAssistantDisplayBlocks ensures completed server-tool bubbles appear before the final text bubble when a
// provider returns output items with the final message ahead of trailing server-tool calls, without disturbing
// earlier interleaved blocks.
func orderedAssistantDisplayBlocks(blocks llms.Blocks) llms.Blocks {
	lastTextIdx := lastNonEmptyTextBlockIndex(blocks)
	if lastTextIdx == -1 {
		return blocks
	}

	var (
		trailingTools  llms.Blocks
		trailingOthers llms.Blocks
	)

	for idx, block := range blocks {
		if block.Type() == llms.BlockTypeServerTool {
			if block.ServerTool.Status != "" && block.ServerTool.Status != llms.ServerToolStatusCompleted {
				return blocks
			}

			if idx > lastTextIdx {
				trailingTools = append(trailingTools, block)
			}

			continue
		}

		if idx > lastTextIdx {
			trailingOthers = append(trailingOthers, block)
		}
	}

	if len(trailingTools) == 0 {
		return blocks
	}

	ordered := make(llms.Blocks, 0, len(blocks))
	ordered = append(ordered, blocks[:lastTextIdx]...)
	ordered = append(ordered, trailingTools...)
	ordered = append(ordered, blocks[lastTextIdx])
	ordered = append(ordered, trailingOthers...)

	return ordered
}

func serverToolBubble(tool *llms.ServerToolBlock, timestamp string, styles Styles) Bubble {
	subtitleText := timestamp
	if tool.Status != "" && tool.Status != llms.ServerToolStatusCompleted {
		subtitleText = string(tool.Status) + " | " + timestamp
	}

	// Placeholders are presentation-only; they are never stored on the ServerToolBlock.
	content := strings.TrimSpace(tool.RenderMarkdown())

	switch {
	case content != "":
	case tool.Status == llms.ServerToolStatusSearching:
		content = "*Searching...*"
	default:
		content = "*Running...*"
	}

	return Bubble{
		Style:        styles.ServerToolBubble,
		TitleText:    "🌐 Server tool: " + tool.Name,
		SubtitleText: subtitleText,
		Content:      MarkdownContent(content),
	}
}

func invalidLLMMessageBubble(msg *llms.Message, styles Styles, err error) Bubble {
	slog.Error("got invalid LLM message in history", "message", msg, "error", err)

	return internalErrorBubble(styles, fmt.Sprintf("invalid LLM message in history: %v", err))
}

func bubbleForCommandMessage(msg commands.Message, styles Styles) Bubble {
	switch msg := msg.(type) {
	case commands.HistoryUpdateMessage:
		return Bubble{
			Style:     styles.CommandBubble,
			TitleText: fmt.Sprintf("⚙️ %s command result", utils.TitleCase(msg.PromptMessage.Command)),
			Content:   commandHistoryContent(msg),
		}

	case commands.SessionUpdateMessage:
		var titleText string

		switch msg.PromptMessage.Command {
		case session.Name:
			titleText = "Started new session"
		case load.Name:
			sessionFile := "<unknown>"
			if len(msg.PromptMessage.Args) > 0 {
				sessionFile = msg.PromptMessage.Args[0]
			}

			titleText = "Loaded session from file " + sessionFile
		default:
			titleText = "Updated session"
		}

		return Bubble{
			Style:     styles.SessionBubble,
			TitleText: titleText,
			Content:   PlainTextContent(msg.Message),
		}

	case mode.Message:
		modeTitle := utils.TitleCase(msg.Mode)

		return Bubble{
			Style:        styles.SessionBubble,
			TitleText:    modeTitle + " mode",
			SubtitleText: msg.Message,
		}
	default:
		return unsupportedMessageBubble(styles, "commands.Message", msg)
	}
}

func bubbleForAskMessage(msg ask.Message, styles Styles) Bubble {
	switch msg := msg.(type) {
	case ask.RequestMessage:
		return Bubble{
			Style:     styles.AskBubble,
			TitleText: "Question",
			Content:   PlainTextContent(msg.String()),
		}
	case ask.UserCanceledMessage:
		return Bubble{
			Style:     styles.AskCanceledBubble,
			TitleText: "Canceled",
			Content:   PlainTextContent(msg.String()),
		}
	case ask.UserResponseMessage:
		return Bubble{
			Style:     styles.AskBubble,
			TitleText: "Response",
			Content:   PlainTextContent(msg.String()),
		}
	default:
		return unsupportedMessageBubble(styles, "ask.Message", msg)
	}
}

func llmBubbleContent(msg *llms.Message, contentText string) BubbleContent {
	switch msg.Role {
	case llms.RoleUser, llms.RoleAssistant, llms.RoleSystem:
		return MarkdownContent(contentText)
	case llms.RoleTool, llms.RoleUnknown:
		return PlainTextContent(contentText)
	default:
		return PlainTextContent(contentText)
	}
}

func commandHistoryContent(msg commands.HistoryUpdateMessage) BubbleContent {
	if msg.Content != nil {
		return StructuredContent(msg.Content)
	}

	return MarkdownContent(msg.Message)
}

func unsupportedHistoryItemBubble(styles Styles, item any) Bubble {
	slog.Error("unsupported history item type", "item", item, "type", fmt.Sprintf("%T", item))

	return internalErrorBubble(styles, fmt.Sprintf("history received unsupported message type %T", item))
}

func unsupportedMessageBubble(styles Styles, interfaceName string, msg any) Bubble {
	slog.Error("unsupported interface implementation", "interface", interfaceName, "value", msg, "type", fmt.Sprintf("%T", msg))

	return internalErrorBubble(styles, fmt.Sprintf("unsupported %s type %T", interfaceName, msg))
}

func internalErrorBubble(styles Styles, text string) Bubble {
	return Bubble{
		Style:     styles.ErrorBubble,
		TitleText: "⛔ Internal error",
		Content:   PlainTextContent(text),
	}
}
