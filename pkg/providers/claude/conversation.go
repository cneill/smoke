package claude

import (
	"context"
	"encoding/base64"
	"fmt"
	"log/slog"
	"strconv"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
	"github.com/cneill/smoke/pkg/llmctx/modes"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/providers/base"
)

type conversation struct {
	*base.Conversation

	client anthropic.Client
}

func (c *conversation) sendNoStream(ctx context.Context) error {
	messageParams := c.getMessageNewParams()

	result, err := c.client.Messages.New(ctx, messageParams)
	if err != nil {
		return fmt.Errorf("%w: %w", llms.ErrCompletion, err)
	}

	c.Emit(ctx, llms.EventUsageUpdate{
		// Anthropic reports input tokens split across three buckets depending on prompt caching: total input
		// tokens is the sum of InputTokens, CacheCreationInputTokens, and CacheReadInputTokens. Since we always
		// set CacheControl on requests, most turns report the bulk of input under the cache fields, so we must
		// sum all three or usage totals will fluctuate wildly instead of growing monotonically.
		InputTokens:  result.Usage.InputTokens + result.Usage.CacheCreationInputTokens + result.Usage.CacheReadInputTokens,
		OutputTokens: result.Usage.OutputTokens,
	})

	if len(result.Content) == 0 {
		return fmt.Errorf("%w: no messages returned", llms.ErrEmptyResponse)
	}

	if err := c.handleStopReason(result); err != nil {
		return err
	}

	if err := c.handleResponse(ctx, result.ID, result.Content); err != nil {
		return err
	}

	return nil
}

type streamState struct {
	serverTools       map[string]llms.ServerToolBlock
	serverToolByIndex map[int64]string
	activeTextBlockID string
}

func newStreamState() *streamState {
	return &streamState{
		serverTools:       map[string]llms.ServerToolBlock{},
		serverToolByIndex: map[int64]string{},
	}
}

func (s *streamState) textBlockID(index int64) string {
	if s.activeTextBlockID == "" {
		s.activeTextBlockID = contentBlockID(index)
	}

	return s.activeTextBlockID
}

func contentBlockID(index int64) string {
	return "block_" + strconv.FormatInt(index, 10)
}

func (c *conversation) sendStream(ctx context.Context) error {
	messageParams := c.getMessageNewParams()

	stream := c.client.Messages.NewStreaming(ctx, messageParams, option.WithMaxRetries(5))
	defer stream.Close()

	accumulator := anthropic.Message{}
	state := newStreamState()

	for stream.Next() {
		chunk := stream.Current()
		if err := accumulator.Accumulate(chunk); err != nil {
			return fmt.Errorf("failed to handle message chunk: %w", err)
		}

		c.handleStreamChunk(ctx, state, &accumulator, chunk)
	}

	if err := stream.Err(); err != nil {
		return fmt.Errorf("%w: streaming: %w", llms.ErrCompletion, err)
	}

	if len(accumulator.Content) == 0 {
		return fmt.Errorf("%w: no messages returned", llms.ErrEmptyResponse)
	}

	if err := c.handleStopReason(&accumulator); err != nil {
		return err
	}

	c.Emit(ctx, llms.EventUsageUpdate{
		// See sendNoStream for why we sum all three input token buckets.
		InputTokens: accumulator.Usage.InputTokens + accumulator.Usage.CacheCreationInputTokens +
			accumulator.Usage.CacheReadInputTokens,
		OutputTokens: accumulator.Usage.OutputTokens,
	})

	if err := c.handleResponse(ctx, accumulator.ID, accumulator.Content); err != nil {
		return err
	}

	return nil
}

func (c *conversation) handleStreamChunk(
	ctx context.Context,
	state *streamState,
	accumulator *anthropic.Message,
	chunk anthropic.MessageStreamEventUnion,
) {
	switch evt := chunk.AsAny().(type) {
	case anthropic.ContentBlockStartEvent:
		c.handleContentBlockStart(ctx, state, accumulator.ID, evt)
	case anthropic.ContentBlockDeltaEvent:
		c.handleContentBlockDelta(ctx, state, accumulator.ID, evt)
	case anthropic.ContentBlockStopEvent:
		c.handleContentBlockStop(ctx, state, accumulator, evt)
	}
}

func (c *conversation) handleContentBlockStart(
	ctx context.Context,
	state *streamState,
	turnID string,
	evt anthropic.ContentBlockStartEvent,
) {
	if _, ok := evt.ContentBlock.AsAny().(anthropic.TextBlock); ok {
		state.textBlockID(evt.Index)
		return
	}

	state.activeTextBlockID = ""

	switch block := evt.ContentBlock.AsAny().(type) {
	case anthropic.ServerToolUseBlock:
		tool := serverToolFromUse(block, serverToolStatusForStart(block.Name))
		state.serverTools[tool.ID] = tool
		state.serverToolByIndex[evt.Index] = tool.ID
		c.Emit(ctx, llms.EventServerToolUpdate{ID: turnID, Tool: tool})
	case anthropic.WebSearchToolResultBlock:
		tool, ok := state.serverTools[block.ToolUseID]
		if !ok {
			tool = llms.ServerToolBlock{
				ID:     block.ToolUseID,
				Name:   string(anthropic.ServerToolUseBlockNameWebSearch),
				Action: llms.ServerToolActionSearch,
			}
		}

		mergeWebSearchResult(&tool, block)
		state.serverTools[tool.ID] = tool
		c.Emit(ctx, llms.EventServerToolUpdate{ID: turnID, Tool: tool})
	case anthropic.WebFetchToolResultBlock:
		tool, ok := state.serverTools[block.ToolUseID]
		if !ok {
			tool = llms.ServerToolBlock{
				ID:     block.ToolUseID,
				Name:   string(anthropic.ServerToolUseBlockNameWebFetch),
				Action: llms.ServerToolActionOpenPage,
			}
		}

		mergeWebFetchResult(&tool, block)
		state.serverTools[tool.ID] = tool
		c.Emit(ctx, llms.EventServerToolUpdate{ID: turnID, Tool: tool})
	default:
		if toolUseID, fallbackName, rawJSON, ok := genericServerToolResultInfo(block); ok {
			c.handleGenericServerToolResultStart(ctx, state, turnID, toolUseID, fallbackName, rawJSON)
		}
	}
}

func (c *conversation) handleGenericServerToolResultStart(
	ctx context.Context,
	state *streamState,
	turnID string,
	toolUseID string,
	fallbackName anthropic.ServerToolUseBlockName,
	rawJSON string,
) {
	tool, ok := state.serverTools[toolUseID]
	if !ok {
		tool = llms.ServerToolBlock{
			ID:   toolUseID,
			Name: string(fallbackName),
		}
	}

	mergeGenericServerToolResult(&tool, rawJSON)
	state.serverTools[tool.ID] = tool
	c.Emit(ctx, llms.EventServerToolUpdate{ID: turnID, Tool: tool})
}

func (c *conversation) handleContentBlockDelta(
	ctx context.Context,
	state *streamState,
	turnID string,
	evt anthropic.ContentBlockDeltaEvent,
) {
	switch delta := evt.Delta.AsAny().(type) {
	case anthropic.TextDelta:
		c.Emit(ctx, llms.EventTextDelta{
			ID:      turnID,
			BlockID: state.textBlockID(evt.Index),
			Text:    delta.Text,
		})
	case anthropic.ThinkingDelta:
		if delta.Thinking != "" {
			c.Emit(ctx, llms.EventReasoningDelta{
				ID:   turnID,
				Text: delta.Thinking,
			})
		}
	case anthropic.CitationsDelta:
		if citation, ok := citationDeltaToCitation(delta); ok {
			c.Emit(ctx, llms.EventTextCitation{
				ID:       turnID,
				BlockID:  state.textBlockID(evt.Index),
				Citation: citation,
			})
		}
	case anthropic.InputJSONDelta, anthropic.SignatureDelta:
		// Accumulated on accumulator.Content; server tool inputs are emitted on ContentBlockStopEvent.
	default:
		slog.Warn("unknown delta type", "type", fmt.Sprintf("%T", evt.Delta.AsAny()))
	}
}

func (c *conversation) handleContentBlockStop(
	ctx context.Context,
	state *streamState,
	accumulator *anthropic.Message,
	evt anthropic.ContentBlockStopEvent,
) {
	toolID, ok := state.serverToolByIndex[evt.Index]
	if !ok {
		return
	}

	idx := int(evt.Index)
	if idx < 0 || idx >= len(accumulator.Content) {
		return
	}

	useBlock, ok := accumulator.Content[idx].AsAny().(anthropic.ServerToolUseBlock)
	if !ok {
		return
	}

	prev := state.serverTools[toolID]
	updated := serverToolFromUse(useBlock, prev.Status)
	updated.Sources = prev.Sources

	if prev.Detail.Anthropic != nil && updated.Detail.Anthropic != nil {
		updated.Detail.Anthropic.Result = prev.Detail.Anthropic.Result
	}

	state.serverTools[toolID] = updated
	c.Emit(ctx, llms.EventServerToolUpdate{ID: accumulator.ID, Tool: updated})
}

func (c *conversation) getMessageNewParams() anthropic.MessageNewParams {
	session := c.Session()
	config := c.Config()

	return anthropic.MessageNewParams{
		Messages:  c.getSessionMessages(session),
		MaxTokens: config.MaxTokens,
		Model:     config.ModelInfo.Model,
		System: []anthropic.TextBlockParam{
			{Text: session.SystemMessage},
		},
		Tools:        c.newMessageTools(session),
		CacheControl: anthropic.NewCacheControlEphemeralParam(),
		OutputConfig: anthropic.OutputConfigParam{
			Effort: anthropic.OutputConfigEffort(c.Config().Effort), // "low", "medium", "high", "xhigh", "max"
		},
		Thinking: anthropic.ThinkingConfigParamUnion{
			OfAdaptive: &anthropic.ThinkingConfigAdaptiveParam{
				Display: anthropic.ThinkingConfigAdaptiveDisplaySummarized,
			},
		},
	}
}

func (c *conversation) getSessionMessages(session *llms.Session) []anthropic.MessageParam {
	results := make([]anthropic.MessageParam, len(session.Messages))

	for idx, msg := range session.Messages {
		switch msg.Role { //nolint:exhaustive
		case llms.RoleAssistant:
			results[idx] = anthropic.NewAssistantMessage(c.assistantBlocksToProvider(msg.Blocks)...)
		case llms.RoleSystem:
			// Anthropic defines the system prompt outside of messages
		case llms.RoleUser:
			results[idx] = anthropic.NewUserMessage(anthropic.NewTextBlock(msg.TextContent()))
		case llms.RoleTool:
			results[idx] = c.genericToolResponseMessageToProvider(msg)
		default:
			slog.Warn("got message with unknown role", "message", msg.TextContent(), "role", msg.Role)
		}
	}

	return results
}

func (c *conversation) assistantBlocksToProvider(blocks llms.Blocks) []anthropic.ContentBlockParamUnion {
	contentBlocks := []anthropic.ContentBlockParamUnion{}
	serverToolReplay := newServerToolReplayState()

	for _, block := range blocks {
		if block.Type() != llms.BlockTypeServerTool {
			contentBlocks = serverToolReplay.flush(contentBlocks)
		}

		switch block.Type() { //nolint:exhaustive
		case llms.BlockTypeText:
			if strings.TrimSpace(block.Text.Text) != "" {
				contentBlocks = append(contentBlocks, anthropic.NewTextBlock(block.Text.Text))
			}
		case llms.BlockTypeToolCall:
			contentBlocks = append(contentBlocks, c.genericToolCallsToProvider(block.ToolCall.ToolCall)...)
		case llms.BlockTypeReasoning:
			if blockParam, ok := reasoningBlockToProvider(block.Reasoning); ok {
				contentBlocks = append(contentBlocks, blockParam)
			}
		case llms.BlockTypeServerTool:
			if block.ServerTool.Detail.Type() != llms.ServerToolDetailTypeAnthropic {
				continue
			}

			contentBlocks = serverToolReplay.appendServerTool(contentBlocks, block.ServerTool.Detail.Anthropic)
		}
	}

	return serverToolReplay.flush(contentBlocks)
}

func reasoningBlockToProvider(reasoning *llms.ReasoningBlock) (anthropic.ContentBlockParamUnion, bool) {
	if reasoning.Detail.Type() != llms.ReasoningDetailTypeAnthropic ||
		reasoning.Detail.Anthropic.Source != llms.LLMTypeClaude {
		return anthropic.ContentBlockParamUnion{}, false
	}

	detail := reasoning.Detail.Anthropic
	if detail.Redacted {
		return anthropic.NewRedactedThinkingBlock(detail.Data), true
	}

	return anthropic.NewThinkingBlock(detail.Signature, detail.Thinking), true
}

func (c *conversation) newMessageTools(session *llms.Session) []anthropic.ToolUnionParam {
	results := []anthropic.ToolUnionParam{}

	for _, tool := range session.Tools.GetTools() {
		params := tool.Params()

		properties, err := params.JSONSchemaProperties()
		if err != nil {
			slog.Error("failed to get JSON Schema properties for tool, skipping", "tool_name", tool.Name(), "error", err)
			continue
		}

		toolDef := anthropic.ToolParam{
			Name:        tool.Name(),
			Description: anthropic.String(tool.Description()),
			InputSchema: anthropic.ToolInputSchemaParam{
				Type:       "object",
				Properties: properties,
				Required:   params.RequiredKeys(),
			},
		}

		results = append(results, anthropic.ToolUnionParam{OfTool: &toolDef})
	}

	if session.GetMode() == modes.ModeResearch {
		results = append(
			results,
			anthropic.ToolUnionParam{OfWebSearchTool20260318: &anthropic.WebSearchTool20260318Param{}},
			anthropic.ToolUnionParam{OfWebFetchTool20260318: &anthropic.WebFetchTool20260318Param{}},
		)
	}

	return results
}

func (c *conversation) providerToolCallsToGeneric(toolCalls ...anthropic.ToolUseBlock) llms.ToolCalls {
	results := make(llms.ToolCalls, len(toolCalls))

	for callNum, toolCall := range toolCalls {
		args, err := c.Session().Tools.GetArgs(toolCall.Name, toolCall.Input)

		results[callNum] = llms.ToolCall{
			ID:      toolCall.ID,
			Name:    toolCall.Name,
			Args:    args,
			RawArgs: string(toolCall.Input),
		}
		if err != nil {
			results[callNum].ArgsError = fmt.Sprintf("failed to parse arguments for tool call to tool %q: %v",
				toolCall.Name, err)
		}
	}

	return results
}

func (c *conversation) genericToolCallsToProvider(toolCalls ...llms.ToolCall) []anthropic.ContentBlockParamUnion {
	results := make([]anthropic.ContentBlockParamUnion, len(toolCalls))

	for callNum, toolCall := range toolCalls {
		results[callNum] = anthropic.ContentBlockParamUnion{
			OfToolUse: &anthropic.ToolUseBlockParam{
				ID:    toolCall.ID,
				Name:  toolCall.Name,
				Input: toolCall.ProviderArgs(),
			},
		}
	}

	return results
}

func (c *conversation) genericToolResponseMessageToProvider(msg *llms.Message) anthropic.MessageParam {
	var toolContent anthropic.ToolResultBlockParamContentUnion

	images := msg.Images()
	toolCalls := msg.ToolCalls()

	if len(images) != 0 {
		toolContent = anthropic.ToolResultBlockParamContentUnion{
			OfImage: &anthropic.ImageBlockParam{
				Source: anthropic.ImageBlockParamSourceUnion{
					OfBase64: &anthropic.Base64ImageSourceParam{
						Data:      base64.StdEncoding.EncodeToString(images[0].Data),
						MediaType: anthropic.Base64ImageSourceMediaType(images[0].MediaType),
					},
				},
			},
		}
	} else {
		textContent := msg.TextContent()
		if textContent == "" {
			textContent = "[no output]"
		}

		toolContent = anthropic.ToolResultBlockParamContentUnion{
			OfText: &anthropic.TextBlockParam{
				Text: textContent,
			},
		}
	}

	return anthropic.NewUserMessage(
		anthropic.ContentBlockParamUnion{
			OfToolResult: &anthropic.ToolResultBlockParam{
				ToolUseID: toolCalls[0].ID,
				IsError:   anthropic.Bool(msg.Error != ""),
				Content: []anthropic.ToolResultBlockParamContentUnion{
					toolContent,
				},
			},
		},
	)
}

func (c *conversation) handleResponse(ctx context.Context, id string, providerBlocks []anthropic.ContentBlockUnion) error {
	msg := c.NewMessage(
		llms.WithID(id),
		llms.WithRole(llms.RoleAssistant),
		llms.WithBlocks(c.providerBlocksToGeneric(providerBlocks)...),
	)

	if msg.HasToolCalls() {
		c.HasPendingToolCalls = true

		c.Emit(ctx, llms.EventToolCallsRequested{
			Message: msg,
		})
	} else {
		c.HasPendingToolCalls = false
		c.Emit(ctx, llms.EventFinalMessage{
			Message: msg,
		})
	}

	return nil
}

func (c *conversation) providerBlocksToGeneric(providerBlocks []anthropic.ContentBlockUnion) []llms.Block {
	blocks := make([]llms.Block, 0, len(providerBlocks))
	serverToolIdx := map[string]int{}

	for idx, providerBlock := range providerBlocks {
		switch block := providerBlock.AsAny().(type) {
		case anthropic.TextBlock:
			blocks = appendTextBlock(blocks, idx, block)
		case anthropic.ToolUseBlock:
			calls := c.providerToolCallsToGeneric(block)
			blocks = append(blocks, llms.ToolContentBlock(calls[0]))
		case anthropic.ServerToolUseBlock,
			anthropic.WebSearchToolResultBlock,
			anthropic.WebFetchToolResultBlock,
			anthropic.CodeExecutionToolResultBlock,
			anthropic.BashCodeExecutionToolResultBlock,
			anthropic.TextEditorCodeExecutionToolResultBlock,
			anthropic.ToolSearchToolResultBlock:
			blocks = appendServerToolBlock(blocks, serverToolIdx, providerBlock)
		case anthropic.ThinkingBlock:
			blocks = append(blocks, thinkingBlockFromProvider(block))
		case anthropic.RedactedThinkingBlock:
			blocks = append(blocks, redactedThinkingBlockFromProvider(block))
		}
	}

	return blocks
}

func appendServerToolBlock(
	blocks []llms.Block,
	serverToolIdx map[string]int,
	providerBlock anthropic.ContentBlockUnion,
) []llms.Block {
	switch block := providerBlock.AsAny().(type) {
	case anthropic.ServerToolUseBlock:
		tool := serverToolFromUse(block, llms.ServerToolStatusCompleted)
		serverToolIdx[tool.ID] = len(blocks)

		return append(blocks, llms.ServerToolContentBlock(tool))
	case anthropic.WebSearchToolResultBlock:
		if targetIdx, ok := serverToolIdx[block.ToolUseID]; ok {
			mergeWebSearchResult(blocks[targetIdx].ServerTool, block)
		}
	case anthropic.WebFetchToolResultBlock:
		if targetIdx, ok := serverToolIdx[block.ToolUseID]; ok {
			mergeWebFetchResult(blocks[targetIdx].ServerTool, block)
		}
	default:
		if toolUseID, _, rawJSON, ok := genericServerToolResultInfo(block); ok {
			if targetIdx, found := serverToolIdx[toolUseID]; found {
				mergeGenericServerToolResult(blocks[targetIdx].ServerTool, rawJSON)
			}
		}
	}

	return blocks
}

func appendTextBlock(blocks []llms.Block, idx int, block anthropic.TextBlock) []llms.Block {
	citations := textBlockCitations(block.Citations)

	if lastIdx := len(blocks) - 1; lastIdx >= 0 && blocks[lastIdx].Type() == llms.BlockTypeText {
		if block.Text == "" && len(citations) == 0 {
			return blocks
		}

		blocks[lastIdx].Text.Text += block.Text
		blocks[lastIdx].Text.Citations = append(blocks[lastIdx].Text.Citations, citations...)

		return blocks
	}

	if strings.TrimSpace(block.Text) == "" && len(citations) == 0 {
		return blocks
	}

	return append(blocks, llms.Block{
		Text: &llms.TextBlock{
			ID:        contentBlockID(int64(idx)),
			Text:      block.Text,
			Citations: citations,
		},
	})
}

func thinkingBlockFromProvider(block anthropic.ThinkingBlock) llms.Block {
	return llms.ReasoningContentBlock(llms.ReasoningBlock{
		Summary: []string{block.Thinking},
		Detail: llms.ReasoningDetail{
			Anthropic: &llms.AnthropicReasoningDetail{
				Source:    llms.LLMTypeClaude,
				Thinking:  block.Thinking,
				Signature: block.Signature,
			},
		},
	})
}

func redactedThinkingBlockFromProvider(block anthropic.RedactedThinkingBlock) llms.Block {
	return llms.ReasoningContentBlock(llms.ReasoningBlock{
		Detail: llms.ReasoningDetail{
			Anthropic: &llms.AnthropicReasoningDetail{
				Source:   llms.LLMTypeClaude,
				Data:     block.Data,
				Redacted: true,
			},
		},
	})
}

func (c *conversation) handleStopReason(msg *anthropic.Message) error {
	switch msg.StopReason {
	case anthropic.StopReasonEndTurn, anthropic.StopReasonToolUse:
		return nil
	case anthropic.StopReasonModelContextWindowExceeded:
		return llms.ErrMaxContext
	case anthropic.StopReasonMaxTokens:
		// TODO: automatically adjust if the user hasn't forced a hard limit?
		return llms.ErrMaxTokens
	case anthropic.StopReasonRefusal:
		return fmt.Errorf("%w (%s): %s", llms.ErrPromptRefused, msg.StopDetails.Category, msg.StopDetails.Explanation)
	case anthropic.StopReasonSchemaEnforcementFailed:
		return fmt.Errorf("JSON schema enforcement failed: %s", msg.StopDetails.Explanation)
	case anthropic.StopReasonStopSequence, anthropic.StopReasonPauseTurn:
		// TODO: tweak this
		slog.Debug("stopped", "reason", msg.StopReason)
		return nil
	}

	return nil
}
