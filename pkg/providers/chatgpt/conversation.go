package chatgpt

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cneill/smoke/pkg/llmctx/modes"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/providers/base"
	"github.com/cneill/smoke/pkg/tools"
	"github.com/cneill/smoke/pkg/utils"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/option"
	"github.com/openai/openai-go/v4/packages/param"
	"github.com/openai/openai-go/v4/responses"
	"github.com/openai/openai-go/v4/shared"
)

type ConversationOpts struct {
	*base.ConversationOpts

	EnableReasoning bool
	ServerTools     map[modes.Mode][]responses.ToolUnionParam
	ServerIncludes  map[modes.Mode][]responses.ResponseIncludable
}

func (o *ConversationOpts) OK() error {
	if o == nil {
		return fmt.Errorf("missing ChatGPT conversation options")
	}

	if o.ConversationOpts == nil {
		return fmt.Errorf("missing base conversation options")
	}

	return nil
}

type conversation struct {
	*base.Conversation

	opts   *ConversationOpts
	client openai.Client
}

func (c *conversation) sendNoStream(ctx context.Context) error {
	options := c.getNewResponsesParams()

	response, err := c.client.Responses.New(ctx, options, option.WithMaxRetries(5))
	if err != nil {
		return fmt.Errorf("%w: %w", llms.ErrCompletion, err)
	}

	return c.handleFinalResponse(ctx, response, response.ID)
}

type streamState struct {
	turnID           string
	finalResponse    *responses.Response
	reasoningSummary strings.Builder
	lastSummaryIndex int64
	serverTools      map[string]llms.ServerToolBlock
}

func (c *conversation) sendStream(ctx context.Context) error {
	options := c.getNewResponsesParams()

	stream := c.client.Responses.NewStreaming(ctx, options, option.WithMaxRetries(5))
	defer stream.Close()

	state := &streamState{
		turnID:           utils.RandID(16),
		lastSummaryIndex: -1,
		serverTools:      map[string]llms.ServerToolBlock{},
	}

	for stream.Next() {
		if err := c.handleStreamEvent(ctx, state, stream.Current().AsAny()); err != nil {
			return err
		}
	}

	if err := stream.Err(); err != nil {
		return fmt.Errorf("%w: streaming: %w", llms.ErrCompletion, err)
	}

	if state.finalResponse == nil {
		return fmt.Errorf("%w: missing final response from stream", llms.ErrEmptyResponse)
	}

	return c.handleFinalResponse(ctx, state.finalResponse, state.turnID)
}

func (c *conversation) handleStreamEvent(ctx context.Context, state *streamState, rawEvt any) error { //nolint:cyclop
	switch evt := rawEvt.(type) {
	case responses.ResponseCreatedEvent:
		if evt.Response.ID != "" {
			state.turnID = evt.Response.ID
		}
	case responses.ResponseTextDeltaEvent:
		c.Emit(ctx, llms.EventTextDelta{
			ID:      state.turnID,
			BlockID: evt.ItemID,
			Text:    evt.Delta,
		})
	case responses.ResponseOutputTextAnnotationAddedEvent:
		if citation, ok := annotationEventToCitation(evt.Annotation); ok {
			c.Emit(ctx, llms.EventTextCitation{
				ID:       state.turnID,
				BlockID:  evt.ItemID,
				Citation: citation,
			})
		}
	case responses.ResponseOutputItemAddedEvent:
		c.handleServerToolItemEvent(ctx, state, evt.Item, llms.ServerToolStatusInProgress)
	case responses.ResponseOutputItemDoneEvent:
		c.handleServerToolItemEvent(ctx, state, evt.Item, llms.ServerToolStatusCompleted)
	case responses.ResponseCustomToolCallInputDoneEvent:
		if block, ok := state.serverTools[evt.ItemID]; ok {
			if input := strings.TrimSpace(evt.Input); input != "" {
				block.Input = input
			}

			state.serverTools[evt.ItemID] = block
			c.Emit(ctx, llms.EventServerToolUpdate{ID: state.turnID, Tool: block})
		}
	case responses.ResponseWebSearchCallInProgressEvent:
		c.updateCachedServerToolStatus(ctx, state, evt.ItemID, llms.ServerToolStatusInProgress)
	case responses.ResponseWebSearchCallSearchingEvent:
		c.updateCachedServerToolStatus(ctx, state, evt.ItemID, llms.ServerToolStatusSearching)
	case responses.ResponseWebSearchCallCompletedEvent:
		c.updateCachedServerToolStatus(ctx, state, evt.ItemID, llms.ServerToolStatusCompleted)
	case responses.ResponseReasoningSummaryTextDeltaEvent:
		c.handleReasoningSummaryDelta(ctx, state, evt)
	case responses.ResponseCompletedEvent:
		state.finalResponse = &evt.Response

		slog.Debug("reasoning summary", "text", state.reasoningSummary.String())
	case responses.ResponseIncompleteEvent:
		slog.Warn("responses stream ended incomplete",
			"response_id", evt.Response.ID, "reason", evt.Response.IncompleteDetails.Reason)
		state.finalResponse = &evt.Response
	case responses.ResponseFailedEvent:
		if evt.Response.Error.Message != "" {
			return fmt.Errorf("%w: %s", llms.ErrCompletion, evt.Response.Error.Message)
		}

		return fmt.Errorf("%w: response failed", llms.ErrCompletion)
	default:
		slog.Debug("ignoring unhandled Responses stream event", "type", fmt.Sprintf("%T", evt))
	}

	return nil
}

func (c *conversation) handleReasoningSummaryDelta(
	ctx context.Context,
	state *streamState,
	evt responses.ResponseReasoningSummaryTextDeltaEvent,
) {
	delta := evt.Delta
	if delta == "" {
		return
	}

	if state.lastSummaryIndex >= 0 && evt.SummaryIndex != state.lastSummaryIndex {
		delta = "\n\n" + delta
	}

	state.lastSummaryIndex = evt.SummaryIndex

	state.reasoningSummary.WriteString(delta)
	c.Emit(ctx, llms.EventReasoningDelta{
		ID:   evt.ItemID,
		Text: delta,
	})
}

func (c *conversation) handleServerToolItemEvent(
	ctx context.Context,
	state *streamState,
	item responses.ResponseOutputItemUnion,
	fallbackStatus llms.ServerToolStatus,
) {
	block, ok := serverToolFromOutputItem(item, c.Config().ModelInfo.Provider, fallbackStatus)
	if !ok {
		return
	}

	state.serverTools[block.ID] = block
	c.Emit(ctx, llms.EventServerToolUpdate{ID: state.turnID, Tool: block})
}

func (c *conversation) updateCachedServerToolStatus(
	ctx context.Context,
	state *streamState,
	itemID string,
	status llms.ServerToolStatus,
) {
	block, ok := state.serverTools[itemID]
	if !ok {
		return
	}

	block.Status = status
	state.serverTools[itemID] = block
	c.Emit(ctx, llms.EventServerToolUpdate{ID: state.turnID, Tool: block})
}

func (c *conversation) getNewResponsesParams() responses.ResponseNewParams {
	session := c.Session()
	config := c.Config()

	params := responses.ResponseNewParams{
		MaxOutputTokens: openai.Int(config.MaxTokens),
		Input:           c.getInputFromSession(session),
		Model:           config.ModelInfo.Model,
		Store:           openai.Bool(false),
		Temperature:     openai.Float(config.Temperature),
		Tools:           c.responsesTools(session.Tools.GetTools()),
	}

	var includes []responses.ResponseIncludable

	if c.opts.EnableReasoning {
		params.Reasoning = shared.ReasoningParam{
			Effort:  shared.ReasoningEffort(config.Effort), // "none", "minimal", "low", "medium", "high", "xhigh"
			Summary: shared.ReasoningSummaryDetailed,
		}

		includes = append(includes, responses.ResponseIncludableReasoningEncryptedContent)
	}

	if modeIncludes, ok := c.opts.ServerIncludes[session.GetMode()]; ok {
		includes = append(includes, modeIncludes...)
	}

	if len(includes) > 0 {
		params.Include = includes
	}

	return params
}

func (c *conversation) getInputFromSession(session *llms.Session) responses.ResponseNewParamsInputUnion {
	inputItems := responses.ResponseInputParam{}

	for _, msg := range session.Messages {
		switch msg.Role {
		case llms.RoleAssistant:
			for _, block := range msg.Blocks {
				inputItems = append(inputItems, c.assistantBlockToInputItems(block)...)
			}
		case llms.RoleSystem:
			inputItems = append(inputItems, responses.ResponseInputItemUnionParam{
				OfMessage: &responses.EasyInputMessageParam{
					Content: responses.EasyInputMessageContentUnionParam{
						OfString: openai.String(msg.TextContent()),
					},
					Role: responses.EasyInputMessageRoleSystem,
				},
			})
		case llms.RoleTool:
			toolCalls := msg.ToolCalls()
			if n := len(toolCalls); n != 1 {
				slog.Warn(
					"got wrong number of tool calls referenced in message with tool role (expecting 1); skipping",
					"num", n, "names", toolCalls.Names(),
				)

				continue
			}

			inputItems = append(inputItems, c.toolMessageInput(msg))
		case llms.RoleUser:
			inputItems = append(inputItems, responses.ResponseInputItemUnionParam{
				OfMessage: &responses.EasyInputMessageParam{
					Content: responses.EasyInputMessageContentUnionParam{
						OfString: openai.String(msg.TextContent()),
					},
					Role: responses.EasyInputMessageRoleUser,
				},
			})
		case llms.RoleUnknown:
			slog.Warn("got message with unknown role", "message", msg.TextContent())
		}
	}

	return responses.ResponseNewParamsInputUnion{
		OfInputItemList: inputItems,
	}
}

func (c *conversation) assistantBlockToInputItems(block llms.Block) []responses.ResponseInputItemUnionParam {
	switch block.Type() { //nolint:exhaustive
	case llms.BlockTypeText:
		return []responses.ResponseInputItemUnionParam{
			{
				OfMessage: &responses.EasyInputMessageParam{
					Content: responses.EasyInputMessageContentUnionParam{
						OfString: openai.String(block.Text.Text),
					},
					Role:  responses.EasyInputMessageRoleAssistant,
					Phase: responses.EasyInputMessagePhase(block.Text.Phase),
				},
			},
		}
	case llms.BlockTypeToolCall:
		toolCall := block.ToolCall.ToolCall

		return []responses.ResponseInputItemUnionParam{
			{
				OfFunctionCall: &responses.ResponseFunctionToolCallParam{
					CallID:    toolCall.ID,
					Name:      toolCall.Name,
					Arguments: toolCall.ArgsString(),
				},
			},
		}
	case llms.BlockTypeReasoning:
		return c.reasoningBlockToInputItems(block.Reasoning)
	case llms.BlockTypeServerTool:
		if block.ServerTool.Detail.Type() != llms.ServerToolDetailTypeOpenAI ||
			block.ServerTool.Detail.OpenAI.Source != c.Config().ModelInfo.Provider {
			return nil
		}

		if itemParam, ok := serverToolInputItem(block.ServerTool.Detail.OpenAI); ok {
			return []responses.ResponseInputItemUnionParam{itemParam}
		}
	}

	return nil
}

func (c *conversation) reasoningBlockToInputItems(reasoning *llms.ReasoningBlock) []responses.ResponseInputItemUnionParam {
	if reasoning.Detail.Type() != llms.ReasoningDetailTypeOpenAI ||
		reasoning.Detail.OpenAI.Source != c.Config().ModelInfo.Provider {
		return nil
	}

	detail := reasoning.Detail.OpenAI

	summary := make([]responses.ResponseReasoningItemSummaryParam, len(reasoning.Summary))
	for i, text := range reasoning.Summary {
		summary[i] = responses.ResponseReasoningItemSummaryParam{Text: text}
	}

	content := make([]responses.ResponseReasoningItemContentParam, len(detail.Content))
	for i, text := range detail.Content {
		content[i] = responses.ResponseReasoningItemContentParam{Text: text}
	}

	return []responses.ResponseInputItemUnionParam{
		{
			OfReasoning: &responses.ResponseReasoningItemParam{
				ID:               detail.ID,
				Summary:          summary,
				Content:          content,
				EncryptedContent: openai.String(detail.EncryptedContent),
				Status:           responses.ResponseReasoningItemStatus(detail.Status),
			},
		},
	}
}

func (c *conversation) toolMessageInput(msg *llms.Message) responses.ResponseInputItemUnionParam {
	content := responses.ResponseInputItemFunctionCallOutputOutputUnionParam{}

	if len(msg.Images()) != 0 {
		content.OfResponseFunctionCallOutputItemArray = responses.ResponseFunctionCallOutputItemListParam{
			responses.ResponseFunctionCallOutputItemUnionParam{
				OfInputImage: &responses.ResponseInputImageContentParam{
					ImageURL: openai.String(msg.ImageB64URL()),
					Detail:   "auto",
				},
			},
		}
	} else {
		content.OfString = openai.String(msg.TextContent())
	}

	return responses.ResponseInputItemUnionParam{
		OfFunctionCallOutput: &responses.ResponseInputItemFunctionCallOutputParam{
			CallID: param.NewOpt[string](msg.ToolCalls()[0].ID),
			Output: content,
		},
	}
}

func (c *conversation) responsesTools(sessionTools tools.Tools) []responses.ToolUnionParam {
	responsesTools := make([]responses.ToolUnionParam, 0, len(sessionTools))

	for _, tool := range sessionTools {
		params := tool.Params()

		properties, err := params.JSONSchemaProperties()
		if err != nil {
			slog.Error("failed to get JSON Schema properties for tool, skipping", "tool_name", tool.Name(), "error", err)
			continue
		}

		toolUnion := responses.ToolUnionParam{
			OfFunction: &responses.FunctionToolParam{
				Name:        tool.Name(),
				Description: openai.String(tool.Description()),
				Strict:      openai.Bool(false),
				Parameters: openai.FunctionParameters{
					"type":       tools.ParamTypeObject,
					"properties": properties,
					"required":   params.RequiredKeys(),
				},
			},
		}
		responsesTools = append(responsesTools, toolUnion)
	}

	if modeTools, ok := c.opts.ServerTools[c.Session().GetMode()]; ok {
		responsesTools = append(responsesTools, modeTools...)
	}

	return responsesTools
}

func (c *conversation) handleFinalResponse(ctx context.Context, response *responses.Response, turnID string) error {
	if response == nil || len(response.Output) == 0 {
		return fmt.Errorf("%w: no output returned", llms.ErrEmptyResponse)
	}

	c.Emit(ctx, llms.EventUsageUpdate{
		InputTokens:  response.Usage.InputTokens,
		OutputTokens: response.Usage.OutputTokens,
	})

	msg, err := c.outputToMessage(response.Output, turnID)
	if err != nil {
		return err
	}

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

func (c *conversation) newToolCall(id, name, rawArgs string) llms.ToolCall {
	args, err := c.Session().Tools.GetArgs(name, []byte(rawArgs))

	toolCall := llms.ToolCall{
		ID:      id,
		Name:    name,
		Args:    args,
		RawArgs: rawArgs,
	}
	if err != nil {
		toolCall.ArgsError = fmt.Sprintf("failed to parse arguments for tool call to tool %q: %v", name, err)
	}

	return toolCall
}

func (c *conversation) outputToMessage(output []responses.ResponseOutputItemUnion, turnID string) (*llms.Message, error) { //nolint:cyclop
	msgOpts := []llms.MessageOpt{llms.WithRole(llms.RoleAssistant)}
	blocks := make([]llms.Block, 0, len(output))
	messageIDSet := false

	if turnID != "" {
		msgOpts = append(msgOpts, llms.WithID(turnID))
		messageIDSet = true
	}

	for _, item := range output {
		switch outputItem := item.AsAny().(type) {
		case responses.ResponseOutputMessage:
			if !messageIDSet && outputItem.ID != "" {
				msgOpts = append(msgOpts, llms.WithID(outputItem.ID))
				messageIDSet = true
			}

			for _, contentItem := range outputItem.Content {
				switch content := contentItem.AsAny().(type) {
				case responses.ResponseOutputText:
					blocks = append(blocks, llms.Block{
						Text: &llms.TextBlock{
							ID:        outputItem.ID,
							Text:      content.Text,
							Phase:     string(outputItem.Phase),
							Citations: outputTextAnnotationsToCitations(content.Annotations),
						},
					})
				case responses.ResponseOutputRefusal:
					return nil, fmt.Errorf("%w: %s", llms.ErrPromptRefused, content.Refusal)
				}
			}
		case responses.ResponseFunctionToolCall:
			blocks = append(blocks, llms.ToolContentBlock(c.newToolCall(outputItem.CallID, outputItem.Name, outputItem.Arguments)))
		case responses.ResponseReasoningItem:
			summary := make([]string, len(outputItem.Summary))
			for i, part := range outputItem.Summary {
				summary[i] = part.Text
			}

			content := make([]string, len(outputItem.Content))
			for i, part := range outputItem.Content {
				content[i] = part.Text
			}

			blocks = append(blocks, llms.ReasoningContentBlock(llms.ReasoningBlock{
				Summary: summary,
				Detail: llms.ReasoningDetail{
					OpenAI: &llms.OpenAIReasoningDetail{
						Source:           c.Config().ModelInfo.Provider,
						ID:               outputItem.ID,
						EncryptedContent: outputItem.EncryptedContent,
						Content:          content,
						Status:           string(outputItem.Status),
					},
				},
			}))
		default:
			if tool, ok := serverToolFromOutputItem(item, c.Config().ModelInfo.Provider, llms.ServerToolStatusCompleted); ok {
				blocks = append(blocks, llms.ServerToolContentBlock(tool))
			}
		}
	}

	msgOpts = append(msgOpts, llms.WithBlocks(blocks...))

	return c.NewMessage(msgOpts...), nil
}

func annotationEventToCitation(annotation responses.ResponseOutputTextAnnotationAddedEventAnnotationUnion) (llms.Citation, bool) {
	urlCitation, ok := annotation.AsAny().(responses.ResponseOutputTextAnnotationAddedEventAnnotationURLCitation)
	if !ok {
		return llms.Citation{}, false
	}

	return llms.NewCitation(urlCitation.URL, urlCitation.Title)
}

func outputTextAnnotationsToCitations(annotations []responses.ResponseOutputTextAnnotationUnion) []llms.Citation {
	if len(annotations) == 0 {
		return nil
	}

	citations := make([]llms.Citation, 0, len(annotations))

	for _, annotation := range annotations {
		urlCitation, ok := annotation.AsAny().(responses.ResponseOutputTextAnnotationURLCitation)
		if !ok {
			continue
		}

		if citation, ok := llms.NewCitation(urlCitation.URL, urlCitation.Title); ok {
			citations = append(citations, citation)
		}
	}

	if len(citations) == 0 {
		return nil
	}

	return citations
}
