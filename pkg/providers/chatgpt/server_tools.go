package chatgpt

import (
	"encoding/json"
	"strings"

	"github.com/cneill/smoke/pkg/llms"
	"github.com/openai/openai-go/v4/responses"
)

const webSearchToolName = "web_search"

func serverToolFromOutputItem(
	item responses.ResponseOutputItemUnion,
	provider llms.LLMType,
	fallbackStatus llms.ServerToolStatus,
) (llms.ServerToolBlock, bool) {
	switch output := item.AsAny().(type) {
	case responses.ResponseFunctionWebSearch:
		status := llms.ServerToolStatus(output.Status)
		if status == "" {
			status = fallbackStatus
		}

		block := llms.ServerToolBlock{
			ID:     output.ID,
			Name:   webSearchToolName,
			Status: status,
			Detail: rawServerToolDetail(provider, item.RawJSON()),
		}
		populateWebSearchAction(&block, output.Action)

		return block, true
	case responses.ResponseCustomToolCall:
		return customToolToServerTool(output, fallbackStatus, item.RawJSON(), provider), true
	case responses.ResponseCustomToolCallItem:
		status := llms.ServerToolStatus(output.Status)
		if status == "" {
			status = fallbackStatus
		}

		return customToolToServerTool(output.ResponseCustomToolCall, status, item.RawJSON(), provider), true
	default:
		return llms.ServerToolBlock{}, false
	}
}

func customToolToServerTool(
	call responses.ResponseCustomToolCall,
	status llms.ServerToolStatus,
	rawJSON string,
	provider llms.LLMType,
) llms.ServerToolBlock {
	id := call.ID
	if id == "" {
		id = call.CallID
	}

	return llms.ServerToolBlock{
		ID:     id,
		Name:   call.Name,
		Status: status,
		Input:  strings.TrimSpace(call.Input),
		Detail: rawServerToolDetail(provider, rawJSON),
	}
}

func rawServerToolDetail(provider llms.LLMType, rawJSON string) llms.ServerToolDetail {
	if rawJSON == "" {
		return llms.ServerToolDetail{}
	}

	return llms.ServerToolDetail{
		OpenAI: &llms.OpenAIServerToolDetail{
			Source: provider,
			Item:   json.RawMessage(rawJSON),
		},
	}
}

func serverToolInputItem(detail *llms.OpenAIServerToolDetail) (responses.ResponseInputItemUnionParam, bool) {
	if detail == nil || len(detail.Item) == 0 {
		return responses.ResponseInputItemUnionParam{}, false
	}

	var envelope struct {
		Type string `json:"type"`
	}
	if err := json.Unmarshal(detail.Item, &envelope); err != nil {
		return responses.ResponseInputItemUnionParam{}, false
	}

	switch envelope.Type {
	case "web_search_call":
		return webSearchCallInputItem(detail.Item)
	case "custom_tool_call":
		return customToolCallInputItem(detail.Item)
	default:
		return responses.ResponseInputItemUnionParam{}, false
	}
}

func webSearchCallInputItem(raw json.RawMessage) (responses.ResponseInputItemUnionParam, bool) {
	var ws responses.ResponseFunctionWebSearch
	if err := json.Unmarshal(raw, &ws); err != nil || ws.ID == "" || ws.Action.Type == "" {
		return responses.ResponseInputItemUnionParam{}, false
	}

	param := ws.ToParam()

	return responses.ResponseInputItemUnionParam{OfWebSearchCall: &param}, true
}

func customToolCallInputItem(raw json.RawMessage) (responses.ResponseInputItemUnionParam, bool) {
	var call responses.ResponseCustomToolCall
	if err := json.Unmarshal(raw, &call); err != nil || call.CallID == "" || call.Name == "" {
		return responses.ResponseInputItemUnionParam{}, false
	}

	param := call.ToParam()

	return responses.ResponseInputItemUnionParam{OfCustomToolCall: &param}, true
}

func populateWebSearchAction(block *llms.ServerToolBlock, union responses.ResponseFunctionWebSearchActionUnion) {
	switch action := union.AsAny().(type) {
	case responses.ResponseFunctionWebSearchActionSearch:
		block.Action = llms.ServerToolActionSearch
		block.Queries = extractSearchQueries(action)
		block.Sources = extractSearchSources(action.Sources)
	case responses.ResponseFunctionWebSearchActionOpenPage:
		block.Action = llms.ServerToolActionOpenPage
		block.URL = strings.TrimSpace(action.URL)
	case responses.ResponseFunctionWebSearchActionFind:
		block.Action = llms.ServerToolActionFindInPage
		block.URL = strings.TrimSpace(action.URL)
		block.Pattern = strings.TrimSpace(action.Pattern)
	}
}

func extractSearchQueries(action responses.ResponseFunctionWebSearchActionSearch) []string {
	queries := make([]string, 0, len(action.Queries))
	for _, query := range action.Queries {
		if trimmed := strings.TrimSpace(query); trimmed != "" {
			queries = append(queries, trimmed)
		}
	}

	if len(queries) == 0 {
		if trimmed := strings.TrimSpace(action.Query); trimmed != "" { //nolint:staticcheck // Fallback for legacy single-query responses.
			queries = append(queries, trimmed)
		}
	}

	if len(queries) == 0 {
		return nil
	}

	return queries
}

func extractSearchSources(sources []responses.ResponseFunctionWebSearchActionSearchSource) llms.Citations {
	if len(sources) == 0 {
		return nil
	}

	result := make(llms.Citations, 0, len(sources))
	for _, src := range sources {
		if citation, ok := llms.NewCitation(src.URL, ""); ok {
			result = append(result, citation)
		}
	}

	if len(result) == 0 {
		return nil
	}

	return result
}
