package claude //nolint:testpackage // Tests exercise provider conversion internals.

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/cneill/smoke/pkg/llmctx/modes"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/providers/base"
	"github.com/cneill/smoke/pkg/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type testTool struct{}

func (testTool) Name() string             { return "test_tool" }
func (testTool) Description() string      { return "test tool" }
func (testTool) Examples() tools.Examples { return nil }
func (testTool) Run(context.Context, tools.Args) (*tools.Output, error) {
	return &tools.Output{Text: "ok"}, nil
}

func (testTool) Params() tools.Params {
	return tools.Params{{Key: "path", Description: "file path", Type: tools.ParamTypeString, Required: true}}
}

func TestHandleResponsePreservesOrderedBlocksAndReasoning(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	providerBlocks := contentBlocks(t, `[
		{"type":"thinking","thinking":"visible thinking","signature":"signature"},
		{"type":"text","text":"first"},
		{"type":"tool_use","id":"call","name":"test_tool","input":{"path":"README.md"}},
		{"type":"redacted_thinking","data":"redacted-data"},
		{"type":"text","text":"second"}
	]`)

	event := handleResponseEvent(t, conv, "message", providerBlocks)
	requested, ok := event.(llms.EventToolCallsRequested)
	require.True(t, ok)

	msg := requested.Message
	require.Len(t, msg.Blocks, 5)
	assert.Equal(t, []llms.BlockType{
		llms.BlockTypeReasoning,
		llms.BlockTypeText,
		llms.BlockTypeToolCall,
		llms.BlockTypeReasoning,
		llms.BlockTypeText,
	}, blockTypes(msg.Blocks))
	assert.Equal(t, "signature", msg.Blocks[0].Reasoning.Detail.Anthropic.Signature)
	assert.Equal(t, "redacted-data", msg.Blocks[3].Reasoning.Detail.Anthropic.Data)
	assert.True(t, msg.Blocks[3].Reasoning.Detail.Anthropic.Redacted)
	assert.JSONEq(t, `{"path":"README.md"}`, msg.Blocks[2].ToolCall.ToolCall.RawArgs)
}

func TestGetSessionMessagesReplaysCompatibleReasoningInOrder(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	conv.Session().Messages = []*llms.Message{llms.NewMessage(
		llms.WithRole(llms.RoleAssistant),
		llms.WithBlocks(
			anthropicReasoningBlock("thinking", "signature"),
			llms.TextContentBlock("answer"),
			openAIReasoningBlock(),
			llms.ToolContentBlock(llms.ToolCall{ID: "call", Name: "test_tool", RawArgs: `{"path":"README.md"}`}),
			llms.ReasoningContentBlock(llms.ReasoningBlock{
				Detail: llms.ReasoningDetail{
					Anthropic: &llms.AnthropicReasoningDetail{
						Source:   llms.LLMTypeClaude,
						Redacted: true,
						Data:     "redacted",
					},
				},
			}),
		),
	)}

	messages := conv.getSessionMessages(conv.Session())
	require.Len(t, messages, 1)
	require.NotNil(t, messages[0].OfAssistant)
	require.Len(t, messages[0].OfAssistant.Content, 4)
	assert.NotNil(t, messages[0].OfAssistant.Content[0].OfThinking)
	assert.Equal(t, "signature", messages[0].OfAssistant.Content[0].OfThinking.Signature)
	assert.NotNil(t, messages[0].OfAssistant.Content[1].OfText)
	assert.NotNil(t, messages[0].OfAssistant.Content[2].OfToolUse)
	assert.NotNil(t, messages[0].OfAssistant.Content[3].OfRedactedThinking)
	assert.Equal(t, "redacted", messages[0].OfAssistant.Content[3].OfRedactedThinking.Data)
}

func TestProviderToolCallInvalidArgsIsRecordedWithoutResponseError(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	blocks := contentBlocks(t, `[{"type":"tool_use","id":"call","name":"test_tool","input":{"other":true}}]`)
	event := handleResponseEvent(t, conv, "message", blocks)
	requested, ok := event.(llms.EventToolCallsRequested)
	require.True(t, ok)

	calls := requested.Message.ToolCalls()
	require.Len(t, calls, 1)
	assert.Equal(t, `{"other":true}`, calls[0].RawArgs)
	assert.NotEmpty(t, calls[0].ArgsError)
}

func TestResearchModeEnablesWebSearchAndWebFetchTools(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	workTools := conv.newMessageTools(conv.Session())
	require.Len(t, workTools, 1)
	assert.NotNil(t, workTools[0].OfTool)

	conv.Session().SetMode(modes.ModeResearch)
	researchTools := conv.newMessageTools(conv.Session())
	require.Len(t, researchTools, 3)
	assert.NotNil(t, researchTools[1].OfWebSearchTool20260318)
	assert.NotNil(t, researchTools[2].OfWebFetchTool20260318)
}

func TestHandleResponseServerToolsAndCitations(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	providerBlocks := contentBlocks(t, `[
		{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{"query":"golang releases"}},
		{
			"type":"web_search_tool_result","tool_use_id":"srv_1",
			"content":[{"type":"web_search_result","url":"https://go.dev/doc/devel/release","title":"Go Releases","encrypted_content":"enc"}]
		},
		{"type":"server_tool_use","id":"srv_2","name":"web_fetch","input":{"url":"https://example.com/guide"}},
		{
			"type":"web_fetch_tool_result","tool_use_id":"srv_2",
			"content":{
				"type":"web_fetch_result","url":"https://example.com/guide","retrieved_at":"2026-01-01T00:00:00Z",
				"content":{"type":"document","title":"Example Guide","source":{"type":"text","media_type":"text/plain","data":"body"}}
			}
		},
		{
			"type":"text","text":"Latest Go release is out.",
			"citations":[{
				"type":"web_search_result_location","url":"https://go.dev/doc/devel/release",
				"title":"Go Releases","cited_text":"Latest Go","encrypted_index":"idx"
			}]
		}
	]`)

	event := handleResponseEvent(t, conv, "msg_1", providerBlocks)
	final, ok := event.(llms.EventFinalMessage)
	require.True(t, ok)

	msg := final.Message
	require.NoError(t, msg.OK())
	require.Len(t, msg.Blocks, 3)

	search := msg.Blocks[0].ServerTool
	require.NotNil(t, search)
	assert.Equal(t, "srv_1", search.ID)
	assert.Equal(t, "web_search", search.Name)
	assert.Equal(t, llms.ServerToolStatusCompleted, search.Status)
	assert.Equal(t, llms.ServerToolActionSearch, search.Action)
	assert.Equal(t, []string{"golang releases"}, search.Queries)
	assert.Equal(t, llms.Citations{{URL: "https://go.dev/doc/devel/release", Title: "Go Releases"}}, search.Sources)
	require.NotNil(t, search.Detail.Anthropic)
	assert.NotEmpty(t, search.Detail.Anthropic.Use)
	assert.NotEmpty(t, search.Detail.Anthropic.Result)

	fetch := msg.Blocks[1].ServerTool
	require.NotNil(t, fetch)
	assert.Equal(t, "srv_2", fetch.ID)
	assert.Equal(t, "web_fetch", fetch.Name)
	assert.Equal(t, llms.ServerToolActionOpenPage, fetch.Action)
	assert.Equal(t, "https://example.com/guide", fetch.URL)
	assert.Equal(t, llms.Citations{{URL: "https://example.com/guide", Title: "Example Guide"}}, fetch.Sources)
	require.NotNil(t, fetch.Detail.Anthropic)
	assert.NotEmpty(t, fetch.Detail.Anthropic.Result)

	text := msg.Blocks[2].Text
	require.NotNil(t, text)
	assert.Equal(t, llms.Citations{{URL: "https://go.dev/doc/devel/release", Title: "Go Releases"}}, text.Citations)
}

func TestGetSessionMessagesReplaysOnlyMatchingServerToolPairs(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	useRaw := json.RawMessage(`{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{"query":"smoke"}}`)
	resultRaw := json.RawMessage(`{"type":"web_search_tool_result","tool_use_id":"srv_1",` +
		`"content":[{"type":"web_search_result","url":"https://go.dev","title":"Go","encrypted_content":"enc"}]}`)

	conv.Session().Messages = []*llms.Message{llms.NewMessage(
		llms.WithRole(llms.RoleAssistant),
		llms.WithBlocks(
			llms.ServerToolContentBlock(llms.ServerToolBlock{
				ID: "srv_1", Name: "web_search", Status: llms.ServerToolStatusCompleted,
				Detail: llms.ServerToolDetail{
					Anthropic: &llms.AnthropicServerToolDetail{Source: llms.LLMTypeClaude, Use: useRaw, Result: resultRaw},
				},
			}),
			llms.ServerToolContentBlock(llms.ServerToolBlock{
				ID: "srv_incomplete", Name: "web_search", Status: llms.ServerToolStatusInProgress,
				Detail: llms.ServerToolDetail{
					Anthropic: &llms.AnthropicServerToolDetail{Source: llms.LLMTypeClaude, Use: useRaw},
				},
			}),
			llms.ServerToolContentBlock(llms.ServerToolBlock{
				ID: "ws_openai", Name: "web_search", Status: llms.ServerToolStatusCompleted,
				Detail: llms.ServerToolDetail{
					OpenAI: &llms.OpenAIServerToolDetail{Source: llms.LLMTypeChatGPT, Item: json.RawMessage(`{"type":"web_search_call"}`)},
				},
			}),
			llms.TextContentBlock("Summary."),
		),
	)}

	messages := conv.getSessionMessages(conv.Session())
	require.Len(t, messages, 1)
	require.NotNil(t, messages[0].OfAssistant)
	require.Len(t, messages[0].OfAssistant.Content, 3)
	assert.NotNil(t, messages[0].OfAssistant.Content[0].OfServerToolUse)
	assert.NotNil(t, messages[0].OfAssistant.Content[1].OfWebSearchToolResult)
	assert.NotNil(t, messages[0].OfAssistant.Content[2].OfText)
}

func TestDynamicFilteringWebSearchRoundTripAndReplayOrder(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	providerBlocks := contentBlocks(t, `[
		{"type":"server_tool_use","id":"srv_code","name":"code_execution","input":{"code":"search()"}},
		{
			"type":"server_tool_use","id":"srv_web_1","name":"web_search","input":{"query":"golang"},
			"caller":{"type":"code_execution_20260120","tool_id":"srv_code"}
		},
		{
			"type":"web_search_tool_result","tool_use_id":"srv_web_1",
			"content":[{"type":"web_search_result","url":"https://go.dev","title":"Go","encrypted_content":"enc"}]
		},
		{
			"type":"server_tool_use","id":"srv_web_2","name":"web_fetch","input":{"url":"https://go.dev"},
			"caller":{"type":"code_execution_20260120","tool_id":"srv_code"}
		},
		{
			"type":"web_fetch_tool_result","tool_use_id":"srv_web_2",
			"content":{
				"type":"web_fetch_result","url":"https://go.dev","retrieved_at":"2026-01-01T00:00:00Z",
				"content":{"type":"document","title":"Go","source":{"type":"text","media_type":"text/plain","data":"body"}}
			}
		},
		{
			"type":"code_execution_tool_result","tool_use_id":"srv_code",
			"content":{"type":"code_execution_result","stdout":"done","stderr":"","return_code":0,"content":[]}
		},
		{"type":"text","text":"All done."}
	]`)

	event := handleResponseEvent(t, conv, "msg_1", providerBlocks)
	final, ok := event.(llms.EventFinalMessage)
	require.True(t, ok)

	msg := final.Message
	require.Len(t, msg.Blocks, 4)
	require.NotNil(t, msg.Blocks[0].ServerTool)
	assert.Equal(t, "srv_code", msg.Blocks[0].ServerTool.ID)
	require.NotNil(t, msg.Blocks[0].ServerTool.Detail.Anthropic)
	assert.NotEmpty(t, msg.Blocks[0].ServerTool.Detail.Anthropic.Use)
	assert.NotEmpty(t, msg.Blocks[0].ServerTool.Detail.Anthropic.Result)

	conv.Session().Messages = []*llms.Message{msg}
	messages := conv.getSessionMessages(conv.Session())
	require.Len(t, messages, 1)
	require.NotNil(t, messages[0].OfAssistant)

	content := messages[0].OfAssistant.Content
	require.Len(t, content, 7)
	require.NotNil(t, content[0].OfServerToolUse)
	assert.Equal(t, "srv_code", content[0].OfServerToolUse.ID)
	require.NotNil(t, content[1].OfServerToolUse)
	assert.Equal(t, "srv_web_1", content[1].OfServerToolUse.ID)
	require.NotNil(t, content[2].OfWebSearchToolResult)
	assert.Equal(t, "srv_web_1", content[2].OfWebSearchToolResult.ToolUseID)
	require.NotNil(t, content[3].OfServerToolUse)
	assert.Equal(t, "srv_web_2", content[3].OfServerToolUse.ID)
	require.NotNil(t, content[4].OfWebFetchToolResult)
	assert.Equal(t, "srv_web_2", content[4].OfWebFetchToolResult.ToolUseID)
	require.NotNil(t, content[5].OfCodeExecutionToolResult)
	assert.Equal(t, "srv_code", content[5].OfCodeExecutionToolResult.ToolUseID)
	require.NotNil(t, content[6].OfText)
	assert.Equal(t, "All done.", content[6].OfText.Text)
}

func TestGetSessionMessagesSkipsOrphanedNestedServerTool(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	parentUse := json.RawMessage(`{"type":"server_tool_use","id":"srv_code","name":"code_execution","input":{"code":"x"}}`)
	childUse := json.RawMessage(
		`{"type":"server_tool_use","id":"srv_web","name":"web_search","input":{"query":"smoke"},` +
			`"caller":{"type":"code_execution_20260120","tool_id":"srv_code"}}`,
	)
	childResult := json.RawMessage(
		`{"type":"web_search_tool_result","tool_use_id":"srv_web",` +
			`"content":[{"type":"web_search_result","url":"https://go.dev","title":"Go","encrypted_content":"enc"}]}`,
	)

	conv.Session().Messages = []*llms.Message{llms.NewMessage(
		llms.WithRole(llms.RoleAssistant),
		llms.WithBlocks(
			llms.ServerToolContentBlock(llms.ServerToolBlock{
				ID: "srv_code", Name: "code_execution", Status: llms.ServerToolStatusCompleted,
				Detail: llms.ServerToolDetail{
					Anthropic: &llms.AnthropicServerToolDetail{Source: llms.LLMTypeClaude, Use: parentUse},
				},
			}),
			llms.ServerToolContentBlock(llms.ServerToolBlock{
				ID: "srv_web", Name: "web_search", Status: llms.ServerToolStatusCompleted,
				Detail: llms.ServerToolDetail{
					Anthropic: &llms.AnthropicServerToolDetail{Source: llms.LLMTypeClaude, Use: childUse, Result: childResult},
				},
			}),
			llms.TextContentBlock("Summary."),
		),
	)}

	messages := conv.getSessionMessages(conv.Session())
	require.Len(t, messages, 1)
	require.NotNil(t, messages[0].OfAssistant)
	require.Len(t, messages[0].OfAssistant.Content, 1)
	assert.NotNil(t, messages[0].OfAssistant.Content[0].OfText)
}

func TestHandleStreamChunkServerToolsAndCitations(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	state := newStreamState()
	accumulator := &anthropic.Message{}

	rawChunks := []string{
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude",` +
			`"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{}}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"input_json_delta","partial_json":"{\"query\":\"smoke tui\"}"}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"web_search_tool_result","tool_use_id":"srv_1",` +
			`"content":[{"type":"web_search_result","url":"https://go.dev","title":"Go","encrypted_content":"enc"}]}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"Found it."}}`,
		`{"type":"content_block_delta","index":2,"delta":{"type":"citations_delta",` +
			`"citation":{"type":"web_search_result_location","url":"https://go.dev","title":"Go","cited_text":"Found","encrypted_index":"idx"}}}`,
		`{"type":"content_block_stop","index":2}`,
	}

	var (
		toolUpdates []llms.ServerToolBlock
		textDeltas  []llms.EventTextDelta
		citations   []llms.EventTextCitation
		done        = make(chan struct{})
	)

	go func() {
		defer close(done)

		for evt := range conv.Events() {
			switch typed := evt.(type) {
			case llms.EventServerToolUpdate:
				toolUpdates = append(toolUpdates, typed.Tool)
			case llms.EventTextDelta:
				textDeltas = append(textDeltas, typed)
			case llms.EventTextCitation:
				citations = append(citations, typed)
			case llms.EventDone:
				return
			}
		}
	}()

	for _, raw := range rawChunks {
		var chunk anthropic.MessageStreamEventUnion
		require.NoError(t, json.Unmarshal([]byte(raw), &chunk))
		require.NoError(t, accumulator.Accumulate(chunk))
		conv.handleStreamChunk(t.Context(), state, accumulator, chunk)
	}

	conv.Emit(t.Context(), llms.EventDone{})
	<-done

	require.Len(t, toolUpdates, 3)
	assert.Equal(t, llms.ServerToolStatusSearching, toolUpdates[0].Status)
	assert.Empty(t, toolUpdates[0].Queries)
	assert.Equal(t, llms.ServerToolStatusSearching, toolUpdates[1].Status)
	assert.Equal(t, []string{"smoke tui"}, toolUpdates[1].Queries)
	assert.Equal(t, llms.ServerToolStatusCompleted, toolUpdates[2].Status)
	assert.Equal(t, []string{"smoke tui"}, toolUpdates[2].Queries)
	assert.Equal(t, llms.Citations{{URL: "https://go.dev", Title: "Go"}}, toolUpdates[2].Sources)

	require.Len(t, textDeltas, 1)
	assert.Equal(t, "block_2", textDeltas[0].BlockID)
	assert.Equal(t, "Found it.", textDeltas[0].Text)

	require.Len(t, citations, 1)
	assert.Equal(t, "block_2", citations[0].BlockID)
	assert.Equal(t, llms.Citation{URL: "https://go.dev", Title: "Go"}, citations[0].Citation)
}

func TestHandleResponseCoalescesConsecutiveTextBlocks(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	providerBlocks := contentBlocks(t, `[
		{"type":"text","text":"Let me look that up."},
		{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{"query":"go releases"}},
		{
			"type":"web_search_tool_result","tool_use_id":"srv_1",
			"content":[{"type":"web_search_result","url":"https://go.dev/doc/devel/release","title":"Go Releases","encrypted_content":"enc"}]
		},
		{
			"type":"text","text":"Go 1.25 is out",
			"citations":[{
				"type":"web_search_result_location","url":"https://go.dev/doc/devel/release",
				"title":"Go Releases","cited_text":"Go 1.25","encrypted_index":"idx_1"
			}]
		},
		{"type":"text","text":" "},
		{
			"type":"text","text":"with improved tooling.",
			"citations":[{
				"type":"web_search_result_location","url":"https://go.dev/blog/go1.25",
				"title":"Go 1.25 Blog","cited_text":"tooling","encrypted_index":"idx_2"
			}]
		}
	]`)

	event := handleResponseEvent(t, conv, "msg_1", providerBlocks)
	final, ok := event.(llms.EventFinalMessage)
	require.True(t, ok)

	msg := final.Message
	require.NoError(t, msg.OK())
	require.Len(t, msg.Blocks, 3)

	require.Equal(t, llms.BlockTypeText, msg.Blocks[0].Type())
	assert.Equal(t, "block_0", msg.Blocks[0].Text.ID)
	assert.Equal(t, "Let me look that up.", msg.Blocks[0].Text.Text)

	require.Equal(t, llms.BlockTypeServerTool, msg.Blocks[1].Type())
	assert.Equal(t, "srv_1", msg.Blocks[1].ServerTool.ID)

	require.Equal(t, llms.BlockTypeText, msg.Blocks[2].Type())
	assert.Equal(t, "block_3", msg.Blocks[2].Text.ID)
	assert.Equal(t, "Go 1.25 is out with improved tooling.", msg.Blocks[2].Text.Text)
	assert.Equal(t, llms.Citations{
		{URL: "https://go.dev/doc/devel/release", Title: "Go Releases"},
		{URL: "https://go.dev/blog/go1.25", Title: "Go 1.25 Blog"},
	}, msg.Blocks[2].Text.Citations)
}

func TestHandleStreamChunkCoalescesConsecutiveTextBlocks(t *testing.T) {
	t.Parallel()

	conv := testConversation(t)
	state := newStreamState()
	accumulator := &anthropic.Message{}

	rawChunks := []string{
		`{"type":"message_start","message":{"id":"msg_1","type":"message","role":"assistant","content":[],"model":"claude",` +
			`"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":0}}}`,
		`{"type":"content_block_start","index":0,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"Searching..."}}`,
		`{"type":"content_block_stop","index":0}`,
		`{"type":"content_block_start","index":1,"content_block":{"type":"server_tool_use","id":"srv_1","name":"web_search","input":{}}}`,
		`{"type":"content_block_stop","index":1}`,
		`{"type":"content_block_start","index":2,"content_block":{"type":"web_search_tool_result","tool_use_id":"srv_1","content":[]}}`,
		`{"type":"content_block_stop","index":2}`,
		`{"type":"content_block_start","index":3,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"text_delta","text":"First span"}}`,
		`{"type":"content_block_delta","index":3,"delta":{"type":"citations_delta",` +
			`"citation":{"type":"web_search_result_location","url":"https://a.example","title":"A","cited_text":"First","encrypted_index":"i1"}}}`,
		`{"type":"content_block_stop","index":3}`,
		`{"type":"content_block_start","index":4,"content_block":{"type":"text","text":""}}`,
		`{"type":"content_block_delta","index":4,"delta":{"type":"text_delta","text":" second span."}}`,
		`{"type":"content_block_delta","index":4,"delta":{"type":"citations_delta",` +
			`"citation":{"type":"web_search_result_location","url":"https://b.example","title":"B","cited_text":"second","encrypted_index":"i2"}}}`,
		`{"type":"content_block_stop","index":4}`,
	}

	var (
		textDeltas []llms.EventTextDelta
		citations  []llms.EventTextCitation
		done       = make(chan struct{})
	)

	go func() {
		defer close(done)

		for evt := range conv.Events() {
			switch typed := evt.(type) {
			case llms.EventTextDelta:
				textDeltas = append(textDeltas, typed)
			case llms.EventTextCitation:
				citations = append(citations, typed)
			case llms.EventDone:
				return
			}
		}
	}()

	for _, raw := range rawChunks {
		var chunk anthropic.MessageStreamEventUnion
		require.NoError(t, json.Unmarshal([]byte(raw), &chunk))
		require.NoError(t, accumulator.Accumulate(chunk))
		conv.handleStreamChunk(t.Context(), state, accumulator, chunk)
	}

	conv.Emit(t.Context(), llms.EventDone{})
	<-done

	require.Len(t, textDeltas, 3)
	assert.Equal(t, "block_0", textDeltas[0].BlockID)
	assert.Equal(t, "Searching...", textDeltas[0].Text)
	assert.Equal(t, "block_3", textDeltas[1].BlockID)
	assert.Equal(t, "First span", textDeltas[1].Text)
	assert.Equal(t, "block_3", textDeltas[2].BlockID)
	assert.Equal(t, " second span.", textDeltas[2].Text)

	require.Len(t, citations, 2)
	assert.Equal(t, "block_3", citations[0].BlockID)
	assert.Equal(t, llms.Citation{URL: "https://a.example", Title: "A"}, citations[0].Citation)
	assert.Equal(t, "block_3", citations[1].BlockID)
	assert.Equal(t, llms.Citation{URL: "https://b.example", Title: "B"}, citations[1].Citation)
}

func testConversation(t *testing.T) *conversation {
	t.Helper()
	manager, err := tools.NewManager(&tools.ManagerOpts{ProjectPath: t.TempDir(), SessionName: "test"})
	require.NoError(t, err)
	manager.SetTools(testTool{})

	session, err := llms.NewSession(&llms.SessionOpts{
		Name:          "test",
		SystemMessage: "system",
		Tools:         manager,
		Mode:          modes.ModeWork,
		Config:        &llms.Config{ModelInfo: llms.ModelInfo{Provider: llms.LLMTypeClaude, Model: "model"}},
	},
	)
	require.NoError(t, err)

	send := func(context.Context) error { return nil }
	baseConv, _, err := base.NewConversation(context.Background(), &base.ConversationOpts{
		Session: session,
		LLMInfo: &llms.LLMInfo{
			Type:      llms.LLMTypeClaude,
			ModelName: "model",
		},
		Config:       session.Config,
		SendStream:   send,
		SendNoStream: send,
	})
	require.NoError(t, err)

	return &conversation{Conversation: baseConv}
}

func handleResponseEvent(
	t *testing.T,
	conv *conversation,
	id string,
	blocks []anthropic.ContentBlockUnion,
) llms.Event {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
	defer cancel()

	errChan := make(chan error, 1)
	go func() {
		errChan <- conv.handleResponse(ctx, id, blocks)
	}()

	var event llms.Event
	select {
	case event = <-conv.Events():
	case <-ctx.Done():
		require.FailNow(t, "timed out waiting for conversation event")
	}

	require.NoError(t, <-errChan)

	return event
}

func contentBlocks(t *testing.T, raw string) []anthropic.ContentBlockUnion {
	t.Helper()

	var blocks []anthropic.ContentBlockUnion

	require.NoError(t, json.Unmarshal([]byte(raw), &blocks))

	return blocks
}

func blockTypes(blocks []llms.Block) []llms.BlockType {
	result := make([]llms.BlockType, len(blocks))
	for i := range blocks {
		result[i] = blocks[i].Type()
	}

	return result
}

func anthropicReasoningBlock(thinking, signature string) llms.Block {
	return llms.ReasoningContentBlock(llms.ReasoningBlock{
		Summary: []string{thinking},
		Detail: llms.ReasoningDetail{
			Anthropic: &llms.AnthropicReasoningDetail{
				Source:    llms.LLMTypeClaude,
				Thinking:  thinking,
				Signature: signature,
			},
		},
	})
}

func openAIReasoningBlock() llms.Block {
	return llms.ReasoningContentBlock(llms.ReasoningBlock{
		Detail: llms.ReasoningDetail{
			OpenAI: &llms.OpenAIReasoningDetail{
				Source: llms.LLMTypeChatGPT,
				ID:     "reason",
			},
		},
	})
}
