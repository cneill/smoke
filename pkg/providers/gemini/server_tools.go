package gemini

import (
	"encoding/json"

	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/utils"
	"google.golang.org/genai/interactions/models/interactions"
)

// TODO: seems pretty sloppy

const (
	googleSearchToolName = "google_search"
	urlContextToolName   = "url_context"
)

func serverToolFromGoogleSearchCall(step interactions.Step, status llms.ServerToolStatus) llms.ServerToolBlock {
	call := step.GoogleSearchCallStep

	return llms.ServerToolBlock{
		ID:      call.ID,
		Name:    googleSearchToolName,
		Status:  status,
		Action:  llms.ServerToolActionSearch,
		Queries: utils.TrimmedNonEmpty(call.Arguments.Queries),
		Detail:  geminiServerToolDetail(step),
	}
}

func mergeGoogleSearchResult(block *llms.ServerToolBlock, step interactions.Step) {
	block.Status = llms.ServerToolStatusCompleted
	if block.Action == llms.ServerToolActionUnknown {
		block.Action = llms.ServerToolActionSearch
	}

	attachGeminiResultJSON(block, step)
}

func serverToolFromURLContextCall(step interactions.Step, status llms.ServerToolStatus) llms.ServerToolBlock {
	call := step.URLContextCallStep

	block := llms.ServerToolBlock{
		ID:     call.ID,
		Name:   urlContextToolName,
		Status: status,
		Action: llms.ServerToolActionOpenPage,
		Detail: geminiServerToolDetail(step),
	}

	urls := utils.TrimmedNonEmpty(call.Arguments.Urls)
	if len(urls) > 0 {
		block.URL = urls[0]
	}

	if len(urls) > 1 {
		for _, u := range urls {
			if citation, ok := llms.NewCitation(u, ""); ok {
				block.Sources = append(block.Sources, citation)
			}
		}
	}

	return block
}

func mergeURLContextResult(block *llms.ServerToolBlock, step interactions.Step) {
	block.Status = llms.ServerToolStatusCompleted
	if block.Action == llms.ServerToolActionUnknown {
		block.Action = llms.ServerToolActionOpenPage
	}

	for _, res := range step.URLContextResultStep.Result {
		if citation, ok := llms.NewCitation(utils.Deref(res.URL), ""); ok {
			if block.URL == "" {
				block.URL = citation.URL
			}

			block.Sources = append(block.Sources, citation)
		}
	}

	attachGeminiResultJSON(block, step)
}

func geminiServerToolDetail(step interactions.Step) llms.ServerToolDetail {
	raw := marshalStepJSON(step)
	if len(raw) == 0 {
		return llms.ServerToolDetail{}
	}

	return llms.ServerToolDetail{
		Gemini: &llms.GeminiServerToolDetail{
			Source: llms.LLMTypeGemini,
			Call:   raw,
		},
	}
}

func attachGeminiResultJSON(block *llms.ServerToolBlock, step interactions.Step) {
	if block.Detail.Gemini == nil {
		return
	}

	if raw := marshalStepJSON(step); len(raw) > 0 {
		block.Detail.Gemini.Result = raw
	}
}

func marshalStepJSON(step interactions.Step) json.RawMessage {
	data, err := json.Marshal(step)
	if err != nil {
		return nil
	}

	return json.RawMessage(data)
}

func annotationsToCitations(annotations []interactions.Annotation) llms.Citations {
	if len(annotations) == 0 {
		return nil
	}

	result := make(llms.Citations, 0, len(annotations))
	for _, ann := range annotations {
		if ann.Type != interactions.AnnotationTypeURLCitation || ann.URLCitation == nil {
			continue
		}

		if citation, ok := llms.NewCitation(utils.Deref(ann.URLCitation.URL), utils.Deref(ann.URLCitation.Title)); ok {
			result = append(result, citation)
		}
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

func serverToolReplaySteps(detail *llms.GeminiServerToolDetail) []interactions.Step {
	if detail == nil || detail.Source != llms.LLMTypeGemini || len(detail.Call) == 0 {
		return nil
	}

	var callStep interactions.Step
	if err := json.Unmarshal(detail.Call, &callStep); err != nil {
		return nil
	}

	switch callStep.Type { //nolint:exhaustive
	case interactions.StepTypeGoogleSearchCall, interactions.StepTypeURLContextCall:
	default:
		return nil
	}

	steps := []interactions.Step{callStep}

	if len(detail.Result) > 0 {
		var resultStep interactions.Step
		if err := json.Unmarshal(detail.Result, &resultStep); err == nil {
			switch resultStep.Type { //nolint:exhaustive
			case interactions.StepTypeGoogleSearchResult, interactions.StepTypeURLContextResult:
				steps = append(steps, resultStep)
			}
		}
	}

	return steps
}
