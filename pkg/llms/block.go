package llms

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/cneill/smoke/pkg/utils"
)

type BlockType string

const (
	BlockTypeUnknown    BlockType = ""
	BlockTypeText       BlockType = "text"
	BlockTypeImage      BlockType = "image"
	BlockTypeToolCall   BlockType = "tool_call"
	BlockTypeReasoning  BlockType = "reasoning"
	BlockTypeServerTool BlockType = "server_tool"
)

type Citation struct {
	URL   string `json:"url"`
	Title string `json:"title,omitempty"`
}

func NewCitation(url, title string) (Citation, bool) {
	trimmedURL := strings.TrimSpace(url)
	if trimmedURL == "" {
		return Citation{}, false
	}

	return Citation{
		URL:   trimmedURL,
		Title: strings.TrimSpace(title),
	}, true
}

func (c Citation) OK() error {
	if strings.TrimSpace(c.URL) == "" {
		return fmt.Errorf("citation missing URL")
	}

	return nil
}

type Citations []Citation

// Deduplicated returns a new slice with trimmed URLs/titles, empty URLs dropped, and duplicate URLs merged in
// first-seen order (filling in a missing title from later duplicates).
func (c Citations) Deduplicated() Citations {
	if len(c) == 0 {
		return nil
	}

	seen := make(map[string]int, len(c))
	result := make(Citations, 0, len(c))

	for _, raw := range c {
		citation, ok := NewCitation(raw.URL, raw.Title)
		if !ok {
			continue
		}

		if idx, exists := seen[citation.URL]; exists {
			if result[idx].Title == "" && citation.Title != "" {
				result[idx].Title = citation.Title
			}

			continue
		}

		seen[citation.URL] = len(result)
		result = append(result, citation)
	}

	if len(result) == 0 {
		return nil
	}

	return result
}

type TextBlock struct {
	ID        string    `json:"id,omitempty"`
	Text      string    `json:"text"`
	Phase     string    `json:"phase,omitempty"`
	Citations Citations `json:"citations,omitempty"`
}

func (t *TextBlock) OK() error {
	for idx, citation := range t.Citations {
		if err := citation.OK(); err != nil {
			return fmt.Errorf("invalid citation at index %d: %w", idx, err)
		}
	}

	return nil
}

type ImageBlock struct {
	Data      []byte `json:"data"`
	MediaType string `json:"media_type"`
}

func (i *ImageBlock) OK() error {
	if i.MediaType == "" {
		return fmt.Errorf("missing media type")
	}

	return nil
}

type ToolCallBlock struct {
	ToolCall ToolCall `json:"tool_call"`
}

type ReasoningBlock struct {
	Summary []string        `json:"summary,omitempty"`
	Detail  ReasoningDetail `json:"detail"`
}

func (r *ReasoningBlock) OK() error {
	return r.Detail.OK()
}

type ReasoningDetailType string

const (
	ReasoningDetailTypeUnknown   ReasoningDetailType = ""
	ReasoningDetailTypeOpenAI    ReasoningDetailType = "openai"
	ReasoningDetailTypeAnthropic ReasoningDetailType = "anthropic"
	ReasoningDetailTypeGemini    ReasoningDetailType = "gemini"
)

type OpenAIReasoningDetail struct {
	Source           LLMType  `json:"source"`
	ID               string   `json:"id"`
	EncryptedContent string   `json:"encrypted_content,omitempty"`
	Content          []string `json:"content,omitempty"`
	Status           string   `json:"status,omitempty"`
}

type AnthropicReasoningDetail struct {
	Source    LLMType `json:"source"`
	Thinking  string  `json:"thinking,omitempty"`
	Signature string  `json:"signature,omitempty"`
	Data      string  `json:"data,omitempty"`
	Redacted  bool    `json:"redacted,omitempty"`
}

// GeminiReasoningDetail holds replayable Gemini thought metadata. Summary text
// lives in ReasoningBlock.Summary, so it is not duplicated here.
type GeminiReasoningDetail struct {
	Source    LLMType `json:"source"`
	Signature string  `json:"signature,omitempty"`
}

type ReasoningDetail struct {
	OpenAI    *OpenAIReasoningDetail    `json:"openai,omitempty"`
	Anthropic *AnthropicReasoningDetail `json:"anthropic,omitempty"`
	Gemini    *GeminiReasoningDetail    `json:"gemini,omitempty"`
}

func (r ReasoningDetail) OK() error {
	switch r.Type() {
	case ReasoningDetailTypeUnknown:
		return fmt.Errorf("unknown reasoning detail type, must supply exactly one of OpenAI, Anthropic, or Gemini")
	case ReasoningDetailTypeAnthropic:
		if r.Anthropic.Source != LLMTypeClaude {
			return fmt.Errorf("invalid Anthropic reasoning source %q", r.Anthropic.Source)
		}
	case ReasoningDetailTypeOpenAI:
		switch r.OpenAI.Source {
		case LLMTypeChatGPT, LLMTypeGrok, LLMTypeOllama:
			return nil
		default:
			return fmt.Errorf("invalid OpenAI reasoning source %q", r.OpenAI.Source)
		}
	case ReasoningDetailTypeGemini:
		if r.Gemini.Source != LLMTypeGemini {
			return fmt.Errorf("invalid Gemini reasoning source %q", r.Gemini.Source)
		}
	}

	return nil
}

func (r ReasoningDetail) Type() ReasoningDetailType {
	candidates := []struct {
		typ     ReasoningDetailType
		present bool
	}{
		{typ: ReasoningDetailTypeOpenAI, present: r.OpenAI != nil},
		{typ: ReasoningDetailTypeAnthropic, present: r.Anthropic != nil},
		{typ: ReasoningDetailTypeGemini, present: r.Gemini != nil},
	}

	typ := ReasoningDetailTypeUnknown

	for _, candidate := range candidates {
		if !candidate.present {
			continue
		}

		if typ != ReasoningDetailTypeUnknown {
			return ReasoningDetailTypeUnknown
		}

		typ = candidate.typ
	}

	return typ
}

type ServerToolStatus string

const (
	ServerToolStatusInProgress ServerToolStatus = "in_progress"
	ServerToolStatusSearching  ServerToolStatus = "searching"
	ServerToolStatusCompleted  ServerToolStatus = "completed"
)

type ServerToolAction string

const (
	ServerToolActionUnknown    ServerToolAction = ""
	ServerToolActionSearch     ServerToolAction = "search"
	ServerToolActionOpenPage   ServerToolAction = "open_page"
	ServerToolActionFindInPage ServerToolAction = "find_in_page"
)

type ServerToolDetailType string

const (
	ServerToolDetailTypeUnknown   ServerToolDetailType = ""
	ServerToolDetailTypeOpenAI    ServerToolDetailType = "openai"
	ServerToolDetailTypeAnthropic ServerToolDetailType = "anthropic"
	ServerToolDetailTypeGemini    ServerToolDetailType = "gemini"
)

type OpenAIServerToolDetail struct {
	Source LLMType         `json:"source"`
	Item   json.RawMessage `json:"item"`
}

func (d *OpenAIServerToolDetail) OK() error {
	switch d.Source {
	case LLMTypeChatGPT, LLMTypeGrok, LLMTypeOllama:
	default:
		return fmt.Errorf("invalid OpenAI server tool source %q", d.Source)
	}

	if len(d.Item) == 0 || !json.Valid(d.Item) {
		return fmt.Errorf("invalid OpenAI server tool item JSON")
	}

	return nil
}

type AnthropicServerToolDetail struct {
	Source LLMType         `json:"source"`
	Use    json.RawMessage `json:"use"`
	Result json.RawMessage `json:"result,omitempty"`
}

func (d *AnthropicServerToolDetail) OK() error {
	if d.Source != LLMTypeClaude {
		return fmt.Errorf("invalid Anthropic server tool source %q", d.Source)
	}

	if len(d.Use) == 0 || !json.Valid(d.Use) {
		return fmt.Errorf("invalid Anthropic server tool use JSON")
	}

	if len(d.Result) > 0 && !json.Valid(d.Result) {
		return fmt.Errorf("invalid Anthropic server tool result JSON")
	}

	return nil
}

type GeminiServerToolDetail struct {
	Source LLMType         `json:"source"`
	Call   json.RawMessage `json:"call"`
	Result json.RawMessage `json:"result,omitempty"`
}

func (d *GeminiServerToolDetail) OK() error {
	if d.Source != LLMTypeGemini {
		return fmt.Errorf("invalid Gemini server tool source %q", d.Source)
	}

	if len(d.Call) == 0 || !json.Valid(d.Call) {
		return fmt.Errorf("invalid Gemini server tool call JSON")
	}

	if len(d.Result) > 0 && !json.Valid(d.Result) {
		return fmt.Errorf("invalid Gemini server tool result JSON")
	}

	return nil
}

type ServerToolDetail struct {
	OpenAI    *OpenAIServerToolDetail    `json:"openai,omitempty"`
	Anthropic *AnthropicServerToolDetail `json:"anthropic,omitempty"`
	Gemini    *GeminiServerToolDetail    `json:"gemini,omitempty"`
}

func (d ServerToolDetail) Type() ServerToolDetailType {
	candidates := []struct {
		typ     ServerToolDetailType
		present bool
	}{
		{typ: ServerToolDetailTypeOpenAI, present: d.OpenAI != nil},
		{typ: ServerToolDetailTypeAnthropic, present: d.Anthropic != nil},
		{typ: ServerToolDetailTypeGemini, present: d.Gemini != nil},
	}

	typ := ServerToolDetailTypeUnknown

	for _, candidate := range candidates {
		if !candidate.present {
			continue
		}

		if typ != ServerToolDetailTypeUnknown {
			return ServerToolDetailTypeUnknown
		}

		typ = candidate.typ
	}

	return typ
}

func (d ServerToolDetail) OK() error {
	switch d.Type() {
	case ServerToolDetailTypeUnknown:
		if d.OpenAI != nil || d.Anthropic != nil || d.Gemini != nil {
			return fmt.Errorf("server tool detail must supply at most one of OpenAI, Anthropic, or Gemini")
		}

		return nil
	case ServerToolDetailTypeOpenAI:
		return d.OpenAI.OK()
	case ServerToolDetailTypeAnthropic:
		return d.Anthropic.OK()
	case ServerToolDetailTypeGemini:
		return d.Gemini.OK()
	}

	return nil
}

type ServerToolBlock struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Status  ServerToolStatus `json:"status,omitempty"`
	Action  ServerToolAction `json:"action,omitempty"`
	Queries []string         `json:"queries,omitempty"`
	URL     string           `json:"url,omitempty"`
	Pattern string           `json:"pattern,omitempty"`
	Input   string           `json:"input,omitempty"`
	Sources Citations        `json:"sources,omitempty"`
	Detail  ServerToolDetail `json:"detail,omitzero"`
}

func (s *ServerToolBlock) OK() error {
	if s.ID == "" {
		return fmt.Errorf("server tool block missing ID")
	}

	if s.Name == "" {
		return fmt.Errorf("server tool block missing name")
	}

	for idx, citation := range s.Sources {
		if err := citation.OK(); err != nil {
			return fmt.Errorf("invalid source citation at index %d: %w", idx, err)
		}
	}

	if err := s.Detail.OK(); err != nil {
		return fmt.Errorf("invalid server tool detail: %w", err)
	}

	return nil
}

type Block struct {
	Text       *TextBlock       `json:"text,omitempty"`
	Image      *ImageBlock      `json:"image,omitempty"`
	ToolCall   *ToolCallBlock   `json:"tool_call,omitempty"`
	Reasoning  *ReasoningBlock  `json:"reasoning,omitempty"`
	ServerTool *ServerToolBlock `json:"server_tool,omitempty"`
}

func (b Block) Type() BlockType {
	candidates := []struct {
		typ     BlockType
		present bool
	}{
		{typ: BlockTypeText, present: b.Text != nil},
		{typ: BlockTypeImage, present: b.Image != nil},
		{typ: BlockTypeToolCall, present: b.ToolCall != nil},
		{typ: BlockTypeReasoning, present: b.Reasoning != nil},
		{typ: BlockTypeServerTool, present: b.ServerTool != nil},
	}

	typ := BlockTypeUnknown

	for _, candidate := range candidates {
		if !candidate.present {
			continue
		}

		if typ != BlockTypeUnknown {
			return BlockTypeUnknown
		}

		typ = candidate.typ
	}

	return typ
}

func (b Block) OK() error {
	switch b.Type() {
	case BlockTypeUnknown:
		return fmt.Errorf("block must contain exactly one payload")
	case BlockTypeText:
		return b.Text.OK()
	case BlockTypeImage:
		return b.Image.OK()
	case BlockTypeToolCall:
		return nil
	case BlockTypeReasoning:
		return b.Reasoning.OK()
	case BlockTypeServerTool:
		return b.ServerTool.OK()
	}

	return nil
}

func (b Block) MarshalJSON() ([]byte, error) {
	if b.Type() == BlockTypeUnknown {
		return nil, fmt.Errorf("block must contain exactly one payload")
	}

	type canonical Block

	data, err := json.Marshal(struct {
		canonical

		Type BlockType `json:"type"`
	}{
		canonical: canonical(b),
		Type:      b.Type(),
	})
	if err != nil {
		return nil, fmt.Errorf("marshal block: %w", err)
	}

	return data, nil
}

func (b *Block) UnmarshalJSON(data []byte) error {
	type canonical Block

	var raw struct {
		canonical

		Type BlockType `json:"type"`
	}

	if err := utils.UnmarshalUseNumber(data, &raw); err != nil {
		return fmt.Errorf("unmarshal block: %w", err)
	}

	*b = Block(raw.canonical)
	if b.Type() == BlockTypeUnknown {
		return fmt.Errorf("block must contain exactly one payload")
	}

	if raw.Type != BlockTypeUnknown && raw.Type != b.Type() {
		return fmt.Errorf("block type %q does not match payload type %q", raw.Type, b.Type())
	}

	return nil
}

type Blocks []Block //nolint:recvcheck

func (b Blocks) OK() error {
	for idx, block := range b {
		if err := block.OK(); err != nil {
			return fmt.Errorf("invalid block at index %d: %w", idx, err)
		}
	}

	return nil
}

func (b Blocks) Clone() Blocks {
	result := make(Blocks, len(b))
	for i := range b {
		result[i] = b[i].Clone()
	}

	return result
}

func (b *Blocks) ReplaceType(typ BlockType, replacements Blocks) {
	if b == nil {
		return
	}

	result := make(Blocks, 0, len(*b)+len(replacements))
	inserted := false

	for _, block := range *b {
		if block.Type() == typ {
			if !inserted {
				result = append(result, replacements.Clone()...)
				inserted = true
			}

			continue
		}

		result = append(result, block)
	}

	if !inserted {
		result = append(result, replacements.Clone()...)
	}

	*b = result
}

func TextContentBlock(text string) Block {
	return Block{Text: &TextBlock{Text: text}}
}

func PhasedTextContentBlock(text, phase string) Block {
	return Block{
		Text: &TextBlock{
			Text:  text,
			Phase: phase,
		},
	}
}

func ImageContentBlock(data []byte, mediaType string) Block {
	return Block{
		Image: &ImageBlock{
			Data:      append([]byte(nil), data...),
			MediaType: mediaType,
		},
	}
}

func ToolContentBlock(call ToolCall) Block {
	return Block{
		ToolCall: &ToolCallBlock{
			ToolCall: call.Clone(),
		},
	}
}

func ReasoningContentBlock(reasoning ReasoningBlock) Block {
	return Block{Reasoning: &reasoning}.Clone()
}

func ServerToolContentBlock(tool ServerToolBlock) Block {
	return Block{ServerTool: &tool}.Clone()
}

// Cloning uses JSON to preserve nested tool argument and reasoning data.

func (b Block) Clone() Block {
	data, err := json.Marshal(b)
	if err != nil {
		panic(err)
	}

	var result Block
	if err := utils.UnmarshalUseNumber(data, &result); err != nil {
		panic(err)
	}

	return result
}
