package llms

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// TODO: much of this looks like slop to me

const (
	maxDisplaySources = 20
	maxInputSummary   = 200
)

// FormatMarkdown renders deduplicated citations under the given Markdown heading. When maxItems > 0 and there are
// more citations than maxItems, the list is truncated with a count of remaining entries.
func (c Citations) FormatMarkdown(heading string, maxItems int) string {
	deduped := c.Deduplicated()
	if len(deduped) == 0 {
		return ""
	}

	escaper := strings.NewReplacer("\n", " ", "\r", " ", "[", "\\[", "]", "\\]")

	var builder strings.Builder
	fmt.Fprintf(&builder, "**%s:**\n", heading)

	limit := len(deduped)
	if maxItems > 0 && limit > maxItems {
		limit = maxItems
	}

	for _, citation := range deduped[:limit] {
		if citation.Title != "" && citation.Title != citation.URL {
			title := escaper.Replace(citation.Title)
			fmt.Fprintf(&builder, "- [%s](%s)\n", title, citation.URL)
		} else {
			fmt.Fprintf(&builder, "- %s\n", citation.URL)
		}
	}

	if extra := len(deduped) - limit; extra > 0 {
		fmt.Fprintf(&builder, "- *...and %d more*\n", extra)
	}

	return strings.TrimRight(builder.String(), "\n")
}

// Markdown renders deduplicated citations under the default "Sources" heading without truncation.
func (c Citations) Markdown() string {
	return c.FormatMarkdown("Sources", 0)
}

// RenderMarkdown returns the text content with a deduplicated Sources footer appended when citations exist.
func (t *TextBlock) RenderMarkdown() string {
	if t == nil {
		return ""
	}

	sources := t.Citations.Markdown()
	text := strings.TrimRight(t.Text, "\n")

	switch {
	case text == "" && sources == "":
		return ""
	case text == "":
		return sources
	case sources == "":
		return t.Text
	default:
		return text + "\n\n" + sources
	}
}

// RenderMarkdown renders the structured fields of a server tool block into canonical Markdown.
func (s *ServerToolBlock) RenderMarkdown() string {
	if s == nil {
		return ""
	}

	var parts []string

	if queries := formatServerToolQueries(s.Queries); queries != "" {
		parts = append(parts, queries)
	}

	if actionLine := formatServerToolAction(s.Action, s.URL, s.Pattern); actionLine != "" {
		parts = append(parts, actionLine)
	}

	if input := formatServerToolInput(s.Input); input != "" {
		parts = append(parts, input)
	}

	if sources := s.Sources.FormatMarkdown("Consulted sources", maxDisplaySources); sources != "" {
		parts = append(parts, sources)
	}

	return strings.Join(parts, "\n\n")
}

func formatServerToolQueries(queries []string) string {
	var builder strings.Builder

	count := 0

	for _, query := range queries {
		trimmed := strings.TrimSpace(query)
		if trimmed == "" {
			continue
		}

		if count == 0 {
			builder.WriteString("**Queries:**\n")
		}

		fmt.Fprintf(&builder, "- `%s`\n", trimmed)

		count++
	}

	if count == 0 {
		return ""
	}

	return strings.TrimRight(builder.String(), "\n")
}

func formatServerToolAction(action ServerToolAction, rawURL, rawPattern string) string {
	url := strings.TrimSpace(rawURL)
	pattern := strings.TrimSpace(rawPattern)

	switch action {
	case ServerToolActionOpenPage:
		if url == "" {
			return ""
		}

		return "**Open page:** " + url
	case ServerToolActionFindInPage:
		return formatFindInPage(pattern, url)
	case ServerToolActionUnknown:
		if pattern != "" {
			return formatFindInPage(pattern, url)
		}

		if url != "" {
			return "**Open page:** " + url
		}

		return ""
	case ServerToolActionSearch:
		return ""
	default:
		return ""
	}
}

func formatFindInPage(pattern, url string) string {
	switch {
	case pattern != "" && url != "":
		return fmt.Sprintf("**Find in page:** `%s` on %s", pattern, url)
	case pattern != "":
		return fmt.Sprintf("**Find in page:** `%s`", pattern)
	case url != "":
		return "**Find in page:** " + url
	default:
		return ""
	}
}

func formatServerToolInput(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}

	var parsed map[string]any
	if err := json.Unmarshal([]byte(trimmed), &parsed); err != nil || len(parsed) == 0 {
		return fmt.Sprintf("`%s`", truncateString(trimmed, maxInputSummary))
	}

	lines := make([]string, 0, len(parsed))

	if query, ok := parsed["query"]; ok {
		if formatted := formatJSONValue(query); formatted != "" {
			lines = append(lines, "**Query:** "+formatted)
		}
	}

	keys := make([]string, 0, len(parsed))
	for key := range parsed {
		if key != "query" {
			keys = append(keys, key)
		}
	}

	slices.Sort(keys)

	for _, key := range keys {
		if formatted := formatJSONValue(parsed[key]); formatted != "" {
			lines = append(lines, fmt.Sprintf("**%s:** %s", key, formatted))
		}
	}

	return strings.Join(lines, "\n")
}

func formatJSONValue(val any) string {
	switch typed := val.(type) {
	case nil:
		return ""
	case string:
		trimmed := strings.TrimSpace(typed)
		if trimmed == "" {
			return ""
		}

		return fmt.Sprintf("`%s`", truncateString(trimmed, maxInputSummary))
	case []any:
		items := make([]string, 0, len(typed))
		for _, elem := range typed {
			if formatted := formatJSONValue(elem); formatted != "" {
				items = append(items, formatted)
			}
		}

		return strings.Join(items, ", ")
	default:
		data, err := json.Marshal(typed)
		if err != nil {
			return ""
		}

		return fmt.Sprintf("`%s`", truncateString(string(data), maxInputSummary))
	}
}

func truncateString(input string, maxRunes int) string {
	runes := []rune(input)
	if len(runes) <= maxRunes {
		return input
	}

	return string(runes[:maxRunes]) + "..."
}
