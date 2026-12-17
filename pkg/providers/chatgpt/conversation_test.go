package chatgpt //nolint:testpackage

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/cneill/smoke/pkg/llmctx/modes"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/providers/base"
	"github.com/cneill/smoke/pkg/tools"
	"github.com/openai/openai-go/v4"
	"github.com/openai/openai-go/v4/responses"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testTool struct{}

func (t testTool) Name() string             { return "test_tool" }
func (t testTool) Description() string      { return "test tool" }
func (t testTool) Examples() tools.Examples { return nil }
func (t testTool) Run(context.Context, tools.Args) (*tools.Output, error) {
	return &tools.Output{Text: "ok"}, nil
}

func (t testTool) Params() tools.Params {
	return tools.Params{
		{
			Key:      "path",
			Type:     tools.ParamTypeString,
			Required: true,
		},
	}
}

func testConversation(t *testing.T) *conversation {
	t.Helper()

	manager, err := tools.NewManager(&tools.ManagerOpts{
		ProjectPath: t.TempDir(),
		SessionName: "test-session",
	})
	require.NoError(t, err)
	manager.SetTools(testTool{})

	session, err := llms.NewSession(&llms.SessionOpts{
		Name:          "test-session",
		SystemMessage: "system",
		Tools:         manager,
		Mode:          modes.ModeWork,
		Config: &llms.Config{
			ModelInfo: llms.ModelInfo{Provider: llms.LLMTypeChatGPT, Model: "test-model"},
		},
	})
	require.NoError(t, err)
	conv, _, err := NewConversation(context.Background(), openai.Client{}, &ConversationOpts{
		ConversationOpts: &base.ConversationOpts{
			Session: session,
			LLMInfo: &llms.LLMInfo{
				Type:      llms.LLMTypeChatGPT,
				ModelName: "test-model",
			},
			Config: &llms.Config{
				ModelInfo: llms.ModelInfo{Provider: llms.LLMTypeChatGPT, Model: "test-model"},
			},
			Stream: false,
		},
		EnableReasoning: true,
		ServerTools: map[modes.Mode][]responses.ToolUnionParam{
			modes.ModeResearch: {
				responses.ToolParamOfWebSearch(responses.WebSearchToolTypeWebSearch),
			},
		},
		ServerIncludes: map[modes.Mode][]responses.ResponseIncludable{
			modes.ModeResearch: {
				responses.ResponseIncludableWebSearchCallActionSources,
			},
		},
	})
	require.NoError(t, err)

	chatGPTConv, ok := conv.(*conversation)
	require.True(t, ok)

	return chatGPTConv
}

func TestNewToolCallPreservesRawArgsAndRecordsParseErrors(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		toolName    string
		rawArgs     string
		errorIs     error
		expectsArgs bool
	}{
		{
			name:     "malformed_json",
			toolName: "test_tool",
			rawArgs:  `{"path":`,
			errorIs:  tools.ErrInvalidJSON,
		},
		{
			name:     "missing_required_key",
			toolName: "test_tool",
			rawArgs:  `{}`,
			errorIs:  tools.ErrMissingKeys,
		},
		{
			name:     "unknown_tool",
			toolName: "unknown_tool",
			rawArgs:  `{"path":"README.md"}`,
			errorIs:  tools.ErrUnknownTool,
		},
		{
			name:        "valid_args",
			toolName:    "test_tool",
			rawArgs:     `{"path":"README.md"}`,
			expectsArgs: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			conv := testConversation(t)
			toolCall := conv.newToolCall("call_123", test.toolName, test.rawArgs)

			assert.Equal(t, "call_123", toolCall.ID)
			assert.Equal(t, test.toolName, toolCall.Name)
			assert.Equal(t, test.rawArgs, toolCall.RawArgs)

			if test.errorIs != nil {
				require.True(t, toolCall.InvalidArgs())
				require.Error(t, toolCall.GetArgsErr())
				assert.Contains(t, toolCall.ArgsError, test.errorIs.Error())
			} else {
				assert.False(t, toolCall.InvalidArgs())
			}

			if test.expectsArgs {
				require.NotNil(t, toolCall.Args)
				assert.Equal(t, "README.md", *toolCall.Args.GetString("path"))
			}
		})
	}
}

func TestNewToolCallDoesNotReturnConversationErrorForInvalidArgs(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	toolCall := conv.newToolCall("call_123", "test_tool", `{"path":`)

	require.True(t, toolCall.InvalidArgs())
	assert.Contains(t, toolCall.ArgsError, tools.ErrInvalidJSON.Error())
}

func TestOutputToMessagePreservesOrderedBlocksAndFirstMessageID(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	output := responseOutput(t, `[
		{
			"type":"reasoning","id":"reason_1",
			"summary":[{"type":"summary_text","text":"summary"}],
			"content":[{"type":"reasoning_text","text":"reasoning"}],
			"encrypted_content":"encrypted","status":"completed"
		},
		{
			"type":"message","id":"message_1","role":"assistant","status":"completed",
			"phase":"commentary","content":[{"type":"output_text","text":"first","annotations":[]}]
		},
		{"type":"function_call","id":"item_1","call_id":"call_1","name":"test_tool","arguments":"{\"path\":","status":"completed"},
		{
			"type":"message","id":"message_2","role":"assistant","status":"completed",
			"phase":"final_answer","content":[{"type":"output_text","text":"second","annotations":[]}]
		}
	]`)

	msg, err := conv.outputToMessage(output, "")
	require.NoError(t, err)
	require.Len(t, msg.Blocks, 4)
	assert.Equal(t, "message_1", msg.ID)
	assert.Equal(t, []llms.BlockType{
		llms.BlockTypeReasoning,
		llms.BlockTypeText,
		llms.BlockTypeToolCall,
		llms.BlockTypeText,
	}, blockTypes(msg.Blocks))
	assert.Equal(t, "commentary", msg.Blocks[1].Text.Phase)
	assert.Equal(t, "final_answer", msg.Blocks[3].Text.Phase)
	assert.Equal(t, "encrypted", msg.Blocks[0].Reasoning.Detail.OpenAI.EncryptedContent)
	assert.Equal(t, llms.LLMTypeChatGPT, string(msg.Blocks[0].Reasoning.Detail.OpenAI.Source))
	assert.Equal(t, `{"path":`, msg.Blocks[2].ToolCall.ToolCall.RawArgs)
	assert.NotEmpty(t, msg.Blocks[2].ToolCall.ToolCall.ArgsError)
}

func TestGetInputFromSessionReplaysOnlyMatchingReasoningOrigin(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	conv.Session().Messages = []*llms.Message{llms.NewMessage(
		llms.WithRole(llms.RoleAssistant),
		llms.WithBlocks(
			llms.PhasedTextContentBlock("commentary", "commentary"),
			openAIReasoningBlock(llms.LLMTypeChatGPT, "chatgpt-encrypted"),
			openAIReasoningBlock(llms.LLMTypeGrok, "grok-encrypted"),
			llms.ToolContentBlock(llms.ToolCall{ID: "call", Name: "test_tool", RawArgs: `{"path":"README.md"}`}),
		),
	)}

	input := conv.getInputFromSession(conv.Session()).OfInputItemList
	require.Len(t, input, 3)
	assert.NotNil(t, input[0].OfMessage)
	assert.Equal(t, responses.EasyInputMessagePhaseCommentary, input[0].OfMessage.Phase)
	assert.NotNil(t, input[1].OfReasoning)
	assert.Equal(t, "chatgpt-encrypted", input[1].OfReasoning.EncryptedContent.Value)
	assert.NotNil(t, input[2].OfFunctionCall)
	assert.JSONEq(t, `{"path":"README.md"}`, input[2].OfFunctionCall.Arguments)
}

func TestEncryptedReasoningIncludeCapabilityGate(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	params := conv.getNewResponsesParams()
	assert.Contains(t, params.Include, responses.ResponseIncludableReasoningEncryptedContent)
	assert.NotContains(t, params.Include, responses.ResponseIncludableWebSearchCallActionSources)

	conv.Session().SetMode(modes.ModeResearch)
	params = conv.getNewResponsesParams()
	assert.Contains(t, params.Include, responses.ResponseIncludableReasoningEncryptedContent)
	assert.Contains(t, params.Include, responses.ResponseIncludableWebSearchCallActionSources)

	conv.opts.EnableReasoning = false
	conv.opts.ServerIncludes = nil
	params = conv.getNewResponsesParams()
	assert.Empty(t, params.Include)
}

func TestNewConversationValidatesOpts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		opts    *ConversationOpts
		wantErr string
	}{
		{
			name:    "nil_opts",
			opts:    nil,
			wantErr: "missing ChatGPT conversation options",
		},
		{
			name:    "nil_base_opts",
			opts:    &ConversationOpts{},
			wantErr: "missing base conversation options",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			conv, _, err := NewConversation(t.Context(), openai.Client{}, test.opts)
			assert.Nil(t, conv)
			require.ErrorContains(t, err, test.wantErr)
		})
	}
}

func TestOutputToMessageWebSearchAndCitations(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	output := responseOutput(t, `[
		{
			"type":"web_search_call","id":"ws_1","status":"completed",
			"action":{
				"type":"search",
				"query":"golang releases",
				"sources":[{"type":"url","url":"https://go.dev/doc/devel/release"}]
			}
		},
		{
			"type":"message","id":"msg_1","role":"assistant","status":"completed",
			"content":[{
				"type":"output_text",
				"text":"Latest Go release is available.",
				"annotations":[{
					"type":"url_citation",
					"url":"https://go.dev/doc/devel/release",
					"title":"Go Release History",
					"start_index":0,"end_index":10
				}]
			}]
		}
	]`)

	msg, err := conv.outputToMessage(output, "resp_123")
	require.NoError(t, err)
	assert.Equal(t, "resp_123", msg.ID)
	require.Len(t, msg.Blocks, 2)

	assert.Equal(t, llms.BlockTypeServerTool, msg.Blocks[0].Type())
	assert.Equal(t, "ws_1", msg.Blocks[0].ServerTool.ID)
	assert.Equal(t, "web_search", msg.Blocks[0].ServerTool.Name)
	assert.Equal(t, llms.ServerToolActionSearch, msg.Blocks[0].ServerTool.Action)
	assert.Equal(t, []string{"golang releases"}, msg.Blocks[0].ServerTool.Queries)
	assert.Equal(t, llms.Citations{{URL: "https://go.dev/doc/devel/release"}}, msg.Blocks[0].ServerTool.Sources)
	assert.Contains(t, msg.Blocks[0].ServerTool.RenderMarkdown(), "`golang releases`")
	assert.Contains(t, msg.Blocks[0].ServerTool.RenderMarkdown(), "https://go.dev/doc/devel/release")
	require.NotNil(t, msg.Blocks[0].ServerTool.Detail.OpenAI)
	assert.Equal(t, llms.LLMTypeChatGPT, string(msg.Blocks[0].ServerTool.Detail.OpenAI.Source))
	assert.Contains(t, string(msg.Blocks[0].ServerTool.Detail.OpenAI.Item), `"web_search_call"`)

	assert.Equal(t, llms.BlockTypeText, msg.Blocks[1].Type())
	assert.Equal(t, "msg_1", msg.Blocks[1].Text.ID)
	assert.Equal(t, llms.Citations{
		{URL: "https://go.dev/doc/devel/release", Title: "Go Release History"},
	}, msg.Blocks[1].Text.Citations)
}

func TestServerToolFromOutputItemStructuredFields(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		rawItem     string
		wantAction  llms.ServerToolAction
		wantQueries []string
		wantURL     string
		wantPattern string
		wantInput   string
		wantSources llms.Citations
	}{
		{
			name: "search_with_queries_array",
			rawItem: `{"type":"web_search_call","id":"ws_1","status":"completed",` +
				`"action":{"type":"search","queries":[" go 1.25 ","","smoke tui"],` +
				`"sources":[{"type":"url","url":" https://go.dev "},{"type":"url","url":""}]}}`,
			wantAction:  llms.ServerToolActionSearch,
			wantQueries: []string{"go 1.25", "smoke tui"},
			wantSources: llms.Citations{{URL: "https://go.dev"}},
		},
		{
			name:        "search_falls_back_to_legacy_query",
			rawItem:     `{"type":"web_search_call","id":"ws_2","status":"completed","action":{"type":"search","query":" legacy query "}}`,
			wantAction:  llms.ServerToolActionSearch,
			wantQueries: []string{"legacy query"},
		},
		{
			name:       "search_with_empty_queries",
			rawItem:    `{"type":"web_search_call","id":"ws_3","status":"completed","action":{"type":"search","queries":["  "]}}`,
			wantAction: llms.ServerToolActionSearch,
		},
		{
			name:       "open_page",
			rawItem:    `{"type":"web_search_call","id":"ws_4","status":"completed","action":{"type":"open_page","url":" https://example.com "}}`,
			wantAction: llms.ServerToolActionOpenPage,
			wantURL:    "https://example.com",
		},
		{
			name: "find_in_page",
			rawItem: `{"type":"web_search_call","id":"ws_5","status":"completed",` +
				`"action":{"type":"find_in_page","pattern":" release ","url":" https://go.dev "}}`,
			wantAction:  llms.ServerToolActionFindInPage,
			wantURL:     "https://go.dev",
			wantPattern: "release",
		},
		{
			name:      "custom_tool_call_raw_trimmed_input",
			rawItem:   `{"type":"custom_tool_call","id":"ct_1","call_id":"call_1","name":"x_search","input":"  {\"query\":\"smoke\"}  "}`,
			wantInput: `{"query":"smoke"}`,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			items := responseOutput(t, "["+test.rawItem+"]")
			require.Len(t, items, 1)

			block, ok := serverToolFromOutputItem(items[0], llms.LLMTypeChatGPT, llms.ServerToolStatusCompleted)
			require.True(t, ok)
			assert.Equal(t, test.wantAction, block.Action)
			assert.Equal(t, test.wantQueries, block.Queries)
			assert.Equal(t, test.wantURL, block.URL)
			assert.Equal(t, test.wantPattern, block.Pattern)
			assert.Equal(t, test.wantInput, block.Input)
			assert.Equal(t, test.wantSources, block.Sources)
		})
	}
}

func TestGetInputFromSessionReplaysOnlyMatchingServerToolOrigin(t *testing.T) {
	t.Parallel()

	wsItem := json.RawMessage(`{"type":"web_search_call","id":"ws_1","status":"completed","action":{"type":"search","queries":["smoke tui"]}}`)
	ctItem := json.RawMessage(`{"type":"custom_tool_call","id":"ct_1","call_id":"call_1","name":"x_search","input":"{\"query\":\"smoke\"}"}`)

	blocks := []llms.Block{
		llms.ServerToolContentBlock(llms.ServerToolBlock{
			ID: "ws_1", Name: "web_search", Status: llms.ServerToolStatusCompleted,
			Detail: llms.ServerToolDetail{OpenAI: &llms.OpenAIServerToolDetail{Source: llms.LLMTypeChatGPT, Item: wsItem}},
		}),
		llms.ServerToolContentBlock(llms.ServerToolBlock{
			ID: "ct_1", Name: "x_search", Status: llms.ServerToolStatusCompleted,
			Detail: llms.ServerToolDetail{OpenAI: &llms.OpenAIServerToolDetail{Source: llms.LLMTypeGrok, Item: ctItem}},
		}),
		llms.ServerToolContentBlock(llms.ServerToolBlock{
			ID: "foreign_1", Name: "web_search", Status: llms.ServerToolStatusCompleted,
		}),
	}

	tests := []struct {
		name      string
		provider  llms.LLMType
		wantJSONs []string
	}{
		{
			name:      "chatgpt_replays_web_search_call",
			provider:  llms.LLMTypeChatGPT,
			wantJSONs: []string{`"type":"web_search_call"`, `"id":"ws_1"`, `"smoke tui"`},
		},
		{
			name:      "grok_replays_custom_tool_call",
			provider:  llms.LLMTypeGrok,
			wantJSONs: []string{`"type":"custom_tool_call"`, `"call_id":"call_1"`, `"name":"x_search"`},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			conv := testConversation(t)
			conv.Config().ModelInfo.Provider = test.provider
			conv.Session().Messages = []*llms.Message{llms.NewMessage(
				llms.WithRole(llms.RoleAssistant),
				llms.WithBlocks(blocks...),
			)}

			input := conv.getInputFromSession(conv.Session()).OfInputItemList
			require.Len(t, input, 1)

			data, err := json.Marshal(input[0])
			require.NoError(t, err)

			for _, want := range test.wantJSONs {
				assert.Contains(t, string(data), want)
			}
		})
	}
}

func TestHandleStreamEventServerTools(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		events       []any
		wantStatuses []llms.ServerToolStatus
		wantRendered []string
	}{
		{
			name: "web_search_call_progression",
			events: []any{
				unmarshalEvent[responses.ResponseOutputItemAddedEvent](t,
					`{"type":"response.output_item.added","item":{"type":"web_search_call","id":"ws_1","status":"in_progress"}}`),
				responses.ResponseWebSearchCallSearchingEvent{ItemID: "ws_1"},
				responses.ResponseWebSearchCallSearchingEvent{ItemID: "unknown_id"},
				unmarshalEvent[responses.ResponseOutputItemDoneEvent](t,
					`{"type":"response.output_item.done","item":{"type":"web_search_call","id":"ws_1","status":"completed",`+
						`"action":{"type":"open_page","url":"https://example.com"}}}`),
			},
			wantStatuses: []llms.ServerToolStatus{llms.ServerToolStatusInProgress, llms.ServerToolStatusSearching, llms.ServerToolStatusCompleted},
			wantRendered: []string{"", "", "**Open page:** https://example.com"},
		},
		{
			name: "custom_tool_call_progression",
			events: []any{
				unmarshalEvent[responses.ResponseOutputItemAddedEvent](t,
					`{"type":"response.output_item.added","item":{"type":"custom_tool_call","id":"ct_1","call_id":"call_1","name":"x_search","input":""}}`),
				responses.ResponseCustomToolCallInputDoneEvent{ItemID: "ct_1", Input: `{"query":"smoke tui","from_date":"2026-01-01"}`},
				unmarshalEvent[responses.ResponseOutputItemDoneEvent](t,
					`{"type":"response.output_item.done","item":{"type":"custom_tool_call","id":"ct_1","call_id":"call_1",`+
						`"name":"x_search","input":"{\"query\":\"smoke tui\"}"}}`),
			},
			wantStatuses: []llms.ServerToolStatus{llms.ServerToolStatusInProgress, llms.ServerToolStatusInProgress, llms.ServerToolStatusCompleted},
			wantRendered: []string{"", "**Query:** `smoke tui`\n**from_date:** `2026-01-01`", "**Query:** `smoke tui`"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			gotStatuses, gotRendered := runStreamEvents(t, test.events)
			assert.Equal(t, test.wantStatuses, gotStatuses)
			assert.Equal(t, test.wantRendered, gotRendered)
		})
	}
}

func runStreamEvents(t *testing.T, events []any) ([]llms.ServerToolStatus, []string) {
	t.Helper()

	conv := testConversation(t)
	state := &streamState{turnID: "resp_1", lastSummaryIndex: -1, serverTools: make(map[string]llms.ServerToolBlock)}

	var (
		gotStatuses []llms.ServerToolStatus
		gotRendered []string
		done        = make(chan struct{})
	)

	go func() {
		defer close(done)

		for evt := range conv.Events() {
			switch typed := evt.(type) {
			case llms.EventServerToolUpdate:
				gotStatuses = append(gotStatuses, typed.Tool.Status)
				gotRendered = append(gotRendered, typed.Tool.RenderMarkdown())
			case llms.EventDone:
				return
			}
		}
	}()

	for _, evt := range events {
		require.NoError(t, conv.handleStreamEvent(t.Context(), state, evt))
	}

	conv.Emit(t.Context(), llms.EventDone{})
	<-done

	return gotStatuses, gotRendered
}

func unmarshalEvent[T any](t *testing.T, raw string) T {
	t.Helper()

	var evt T
	require.NoError(t, json.Unmarshal([]byte(raw), &evt))

	return evt
}

func responseOutput(t *testing.T, raw string) []responses.ResponseOutputItemUnion {
	t.Helper()

	var output []responses.ResponseOutputItemUnion

	require.NoError(t, json.Unmarshal([]byte(raw), &output))

	return output
}

func blockTypes(blocks []llms.Block) []llms.BlockType {
	result := make([]llms.BlockType, len(blocks))
	for i := range blocks {
		result[i] = blocks[i].Type()
	}

	return result
}

func openAIReasoningBlock(source llms.LLMType, encrypted string) llms.Block {
	return llms.ReasoningContentBlock(llms.ReasoningBlock{
		Summary: []string{"summary"},
		Detail: llms.ReasoningDetail{
			OpenAI: &llms.OpenAIReasoningDetail{Source: source, ID: "reason", EncryptedContent: encrypted, Status: "completed"},
		},
	})
}
