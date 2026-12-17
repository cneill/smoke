package claude

import (
	"encoding/json"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/cneill/smoke/pkg/llms"
)

// TODO: this seems slop-adjacent

func serverToolStatusForStart(name anthropic.ServerToolUseBlockName) llms.ServerToolStatus {
	if name == anthropic.ServerToolUseBlockNameWebSearch {
		return llms.ServerToolStatusSearching
	}

	return llms.ServerToolStatusInProgress
}

func serverToolFromUse(use anthropic.ServerToolUseBlock, status llms.ServerToolStatus) llms.ServerToolBlock {
	block := llms.ServerToolBlock{
		ID:     use.ID,
		Name:   string(use.Name),
		Status: status,
	}

	populateServerToolInput(&block, use.Name, use.Input)

	if raw := use.RawJSON(); raw != "" {
		block.Detail = llms.ServerToolDetail{
			Anthropic: &llms.AnthropicServerToolDetail{
				Source: llms.LLMTypeClaude,
				Use:    json.RawMessage(raw),
			},
		}
	}

	return block
}

func populateServerToolInput(block *llms.ServerToolBlock, name anthropic.ServerToolUseBlockName, input any) {
	switch name { //nolint:exhaustive // Other server tool types use generic JSON input.
	case anthropic.ServerToolUseBlockNameWebSearch:
		block.Action = llms.ServerToolActionSearch
	case anthropic.ServerToolUseBlockNameWebFetch:
		block.Action = llms.ServerToolActionOpenPage
	}

	if input == nil {
		return
	}

	if populateKnownServerToolInput(block, name, input) {
		return
	}

	data, err := json.Marshal(input)
	if err != nil {
		return
	}

	if trimmed := strings.TrimSpace(string(data)); trimmed != "" && trimmed != "{}" && trimmed != "null" {
		block.Input = trimmed
	}
}

func populateKnownServerToolInput(block *llms.ServerToolBlock, name anthropic.ServerToolUseBlockName, input any) bool {
	fields, ok := input.(map[string]any)
	if !ok || len(fields) == 0 {
		return false
	}

	switch name { //nolint:exhaustive // Only web_search and web_fetch have dedicated structured fields.
	case anthropic.ServerToolUseBlockNameWebSearch:
		if queries := extractInputQueries(fields); len(queries) > 0 {
			block.Queries = queries
			return true
		}
	case anthropic.ServerToolUseBlockNameWebFetch:
		if url, ok := fields["url"].(string); ok {
			if trimmed := strings.TrimSpace(url); trimmed != "" {
				block.URL = trimmed
				return true
			}
		}
	}

	return false
}

func extractInputQueries(fields map[string]any) []string {
	var queries []string

	if rawList, ok := fields["queries"].([]any); ok {
		for _, item := range rawList {
			if str, ok := item.(string); ok {
				if trimmed := strings.TrimSpace(str); trimmed != "" {
					queries = append(queries, trimmed)
				}
			}
		}
	}

	if len(queries) == 0 {
		if rawQuery, ok := fields["query"].(string); ok {
			if trimmed := strings.TrimSpace(rawQuery); trimmed != "" {
				queries = append(queries, trimmed)
			}
		}
	}

	return queries
}

func mergeWebSearchResult(block *llms.ServerToolBlock, result anthropic.WebSearchToolResultBlock) {
	block.Status = llms.ServerToolStatusCompleted
	if block.Action == llms.ServerToolActionUnknown {
		block.Action = llms.ServerToolActionSearch
	}

	for _, item := range result.Content.OfWebSearchResultBlockArray {
		if citation, ok := llms.NewCitation(item.URL, item.Title); ok {
			block.Sources = append(block.Sources, citation)
		}
	}

	attachAnthropicResultJSON(block, result.RawJSON())
}

func mergeWebFetchResult(block *llms.ServerToolBlock, result anthropic.WebFetchToolResultBlock) {
	block.Status = llms.ServerToolStatusCompleted
	if block.Action == llms.ServerToolActionUnknown {
		block.Action = llms.ServerToolActionOpenPage
	}

	attachAnthropicResultJSON(block, result.RawJSON())

	if result.Content.URL == "" {
		return
	}

	fetchResult := result.Content.AsResponseWebFetchResultBlock()

	url := strings.TrimSpace(fetchResult.URL)
	if url == "" {
		return
	}

	if block.URL == "" {
		block.URL = url
	}

	if citation, ok := llms.NewCitation(url, fetchResult.Content.Title); ok {
		block.Sources = append(block.Sources, citation)
	}
}

func attachAnthropicResultJSON(block *llms.ServerToolBlock, rawJSON string) {
	if rawJSON == "" || block.Detail.Anthropic == nil {
		return
	}

	block.Detail.Anthropic.Result = json.RawMessage(rawJSON)
}

func textBlockCitations(citations []anthropic.TextCitationUnion) llms.Citations {
	if len(citations) == 0 {
		return nil
	}

	result := make(llms.Citations, 0, len(citations))
	for _, citation := range citations {
		if loc, ok := citation.AsAny().(anthropic.CitationsWebSearchResultLocation); ok {
			if parsed, ok := llms.NewCitation(loc.URL, loc.Title); ok {
				result = append(result, parsed)
			}
		}
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

func citationDeltaToCitation(delta anthropic.CitationsDelta) (llms.Citation, bool) {
	if loc, ok := delta.Citation.AsAny().(anthropic.CitationsWebSearchResultLocation); ok {
		return llms.NewCitation(loc.URL, loc.Title)
	}

	return llms.Citation{}, false
}

func serverToolReplayParams(detail *llms.AnthropicServerToolDetail) []anthropic.ContentBlockParamUnion {
	if detail == nil || detail.Source != llms.LLMTypeClaude || len(detail.Use) == 0 || len(detail.Result) == 0 {
		return nil
	}

	var useBlock anthropic.ServerToolUseBlock
	if err := json.Unmarshal(detail.Use, &useBlock); err != nil || useBlock.ID == "" || useBlock.Name == "" {
		return nil
	}

	resultBlock, ok := unmarshalServerToolResult(detail.Result)
	if !ok {
		return nil
	}

	useParam := useBlock.ToParam()

	return []anthropic.ContentBlockParamUnion{
		{OfServerToolUse: &useParam},
		resultBlock.ToParam(),
	}
}

func unmarshalServerToolResult(raw json.RawMessage) (anthropic.ContentBlockUnion, bool) {
	var resultBlock anthropic.ContentBlockUnion
	if err := json.Unmarshal(raw, &resultBlock); err != nil {
		return anthropic.ContentBlockUnion{}, false
	}

	switch resultBlock.AsAny().(type) {
	case anthropic.WebSearchToolResultBlock, anthropic.WebFetchToolResultBlock:
		return resultBlock, true
	default:
		return anthropic.ContentBlockUnion{}, false
	}
}
