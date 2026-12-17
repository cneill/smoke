package llms_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/cneill/smoke/pkg/llms"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMessageTextBlockUpdate(t *testing.T) {
	t.Parallel()

	msg := llms.NewMessage(
		llms.WithID("123"),
		llms.WithTextContent("start"),
	)

	assert.Equal(t, "start", msg.TextContent())

	updated := msg.Update(
		llms.WithTextContent("updated"),
	)

	assert.Equal(t, "123", updated.ID)
	assert.Equal(t, "updated", updated.TextContent())
}

func TestDeduplicateAndFormatCitations(t *testing.T) {
	t.Parallel()

	original := llms.Citations{
		{URL: " https://example.com/a ", Title: ""},
		{URL: "https://example.com/b", Title: " Page [B]\nLine2 "},
		{URL: "https://example.com/a", Title: " Page A "},
		{URL: "https://example.com/b", Title: "Duplicate B"},
		{URL: "   "},
		{URL: "https://example.com/c"},
	}
	snapshot := append(llms.Citations(nil), original...)

	deduped := original.Deduplicated()
	assert.Equal(t, snapshot, original, "Deduplicated must not mutate receiver")
	assert.Equal(t, llms.Citations{
		{URL: "https://example.com/a", Title: "Page A"},
		{URL: "https://example.com/b", Title: "Page [B]\nLine2"},
		{URL: "https://example.com/c"},
	}, deduped)

	// Citations appearing inline in Text must still be rendered in Sources, without mutating Citations.
	block := &llms.TextBlock{
		Text:      "See https://example.com/a for details.",
		Citations: original,
	}

	rendered := block.RenderMarkdown()
	assert.Equal(t, snapshot, block.Citations, "RenderMarkdown must not mutate Citations")
	assert.Contains(t, rendered, "See https://example.com/a for details.")
	assert.Contains(t, rendered,
		"**Sources:**\n- [Page A](https://example.com/a)\n- [Page \\[B\\] Line2](https://example.com/b)\n- https://example.com/c")

	truncated := original.FormatMarkdown("Consulted sources", 2)
	assert.Equal(t,
		"**Consulted sources:**\n- [Page A](https://example.com/a)\n- [Page \\[B\\] Line2](https://example.com/b)\n- *...and 1 more*",
		truncated)
}

func TestServerToolBlockRenderMarkdown(t *testing.T) {
	t.Parallel()

	manySources := make(llms.Citations, 22)
	for i := range manySources {
		manySources[i] = llms.Citation{URL: fmt.Sprintf("https://example.com/%d", i)}
	}

	tests := []struct {
		name  string
		block *llms.ServerToolBlock
		want  string
	}{
		{name: "nil_block", block: nil, want: ""},
		{
			name:  "empty_search_omits_queries_header",
			block: &llms.ServerToolBlock{ID: "ws_1", Name: "web_search", Action: llms.ServerToolActionSearch, Queries: []string{"", "   "}},
			want:  "",
		},
		{
			name: "search_with_queries_and_deduped_sources",
			block: &llms.ServerToolBlock{
				ID: "ws_1", Name: "web_search", Action: llms.ServerToolActionSearch,
				Queries: []string{" go 1.25 ", "", "smoke tui"},
				Sources: llms.Citations{
					{URL: "https://go.dev"}, {URL: " https://go.dev "}, {URL: "https://example.com", Title: "Example"},
				},
			},
			want: "**Queries:**\n- `go 1.25`\n- `smoke tui`\n\n**Consulted sources:**\n- https://go.dev\n- [Example](https://example.com)",
		},
		{
			name:  "search_sources_capped_at_20",
			block: &llms.ServerToolBlock{ID: "ws_1", Name: "web_search", Action: llms.ServerToolActionSearch, Sources: manySources},
			want:  manySources.FormatMarkdown("Consulted sources", 20),
		},
		{
			name:  "open_page",
			block: &llms.ServerToolBlock{ID: "ws_1", Name: "web_search", Action: llms.ServerToolActionOpenPage, URL: " https://example.com "},
			want:  "**Open page:** https://example.com",
		},
		{
			name: "find_in_page_pattern_and_url",
			block: &llms.ServerToolBlock{
				ID: "ws_1", Name: "web_search", Action: llms.ServerToolActionFindInPage, Pattern: "release", URL: "https://go.dev",
			},
			want: "**Find in page:** `release` on https://go.dev",
		},
		{
			name:  "find_in_page_pattern_only",
			block: &llms.ServerToolBlock{ID: "ws_1", Name: "web_search", Action: llms.ServerToolActionFindInPage, Pattern: "release"},
			want:  "**Find in page:** `release`",
		},
		{
			name:  "find_in_page_url_only",
			block: &llms.ServerToolBlock{ID: "ws_1", Name: "web_search", Action: llms.ServerToolActionFindInPage, URL: "https://go.dev"},
			want:  "**Find in page:** https://go.dev",
		},
		{
			name:  "json_input_query_first_then_sorted_keys",
			block: &llms.ServerToolBlock{ID: "ct_1", Name: "x_search", Input: `{"z_key":10,"query":"smoke tui","a_key":["one","two"],"empty":null}`},
			want:  "**Query:** `smoke tui`\n**a_key:** `one`, `two`\n**z_key:** `10`",
		},
		{
			name:  "plain_input_truncated",
			block: &llms.ServerToolBlock{ID: "ct_1", Name: "x_search", Input: strings.Repeat("a", 250)},
			want:  "`" + strings.Repeat("a", 200) + "...`",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			assert.Equal(t, test.want, test.block.RenderMarkdown())
		})
	}
}

func TestStreamingMessageUpdates(t *testing.T) {
	t.Parallel()

	msg := llms.NewMessage(
		llms.WithID("resp_1"),
		llms.WithRole(llms.RoleAssistant),
	)

	// Commentary text block before server tool.
	msg = msg.Update(
		llms.WithTextDelta("msg_1", "Let me search"),
		llms.WithTextDelta("msg_1", " for that."),
	)

	// Server tool starts, then updates in-place.
	msg = msg.Update(
		llms.WithServerToolUpdate(llms.ServerToolBlock{
			ID:     "ws_1",
			Name:   "web_search",
			Status: llms.ServerToolStatusInProgress,
		}),
	)
	msg = msg.Update(
		llms.WithServerToolUpdate(llms.ServerToolBlock{
			ID:      "ws_1",
			Name:    "web_search",
			Status:  llms.ServerToolStatusCompleted,
			Action:  llms.ServerToolActionSearch,
			Queries: []string{"golang"},
		}),
	)

	// Final answer text block after server tool, plus citations.
	msg = msg.Update(
		llms.WithTextDelta("msg_2", "Go is great."),
		llms.WithTextCitation("msg_2", llms.Citation{URL: "https://go.dev", Title: "Go"}),
		llms.WithTextCitation("msg_2", llms.Citation{URL: "https://go.dev", Title: "Go"}),
	)

	require.NoError(t, msg.OK())
	require.Len(t, msg.Blocks, 3)

	assert.Equal(t, llms.BlockTypeText, msg.Blocks[0].Type())
	assert.Equal(t, "msg_1", msg.Blocks[0].Text.ID)
	assert.Equal(t, "Let me search for that.", msg.Blocks[0].Text.Text)

	assert.Equal(t, llms.BlockTypeServerTool, msg.Blocks[1].Type())
	assert.Equal(t, llms.ServerToolStatusCompleted, msg.Blocks[1].ServerTool.Status)
	assert.Equal(t, []string{"golang"}, msg.Blocks[1].ServerTool.Queries)

	assert.Equal(t, llms.BlockTypeText, msg.Blocks[2].Type())
	assert.Equal(t, "msg_2", msg.Blocks[2].Text.ID)
	assert.Equal(t, "Go is great.", msg.Blocks[2].Text.Text)
	assert.Len(t, msg.Blocks[2].Text.Citations, 2)

	// Server tools are separate from client tool calls.
	assert.True(t, msg.HasServerTools())
	assert.False(t, msg.HasToolCalls())
	assert.Empty(t, msg.ToolCalls())

	// ToMarkdown includes server tools and deduplicated sources in order.
	md := msg.ToMarkdown()
	assert.Contains(t, md, "Let me search for that.")
	assert.Contains(t, md, "**Server tool:** `web_search`\n\n**Queries:**\n- `golang`")
	assert.Contains(t, md, "Go is great.\n\n**Sources:**\n- [Go](https://go.dev)")
}

func TestTextDeltaAndCitationTargetSameBlock(t *testing.T) {
	t.Parallel()

	citation := llms.Citation{URL: "https://example.com", Title: "Example"}

	tests := []struct {
		name           string
		initialBlocks  []llms.Block
		blockID        string
		wantBlockCount int
		wantTargetIdx  int
	}{
		{
			name:           "named_block_appends_new",
			initialBlocks:  []llms.Block{llms.TextContentBlock("before")},
			blockID:        "msg_2",
			wantBlockCount: 2,
			wantTargetIdx:  1,
		},
		{
			name: "named_block_after_server_tool_starts_new_trailing_block",
			initialBlocks: []llms.Block{
				{Text: &llms.TextBlock{ID: "msg_1", Text: "start"}},
				llms.ServerToolContentBlock(llms.ServerToolBlock{ID: "ws_1", Name: "web_search"}),
			},
			blockID:        "msg_1",
			wantBlockCount: 3,
			wantTargetIdx:  2,
		},
		{
			name:           "empty_id_appends_to_trailing_unnamed_text",
			initialBlocks:  []llms.Block{llms.TextContentBlock("start")},
			blockID:        "",
			wantBlockCount: 1,
			wantTargetIdx:  0,
		},
		{
			name: "empty_id_after_server_tool_starts_new_block",
			initialBlocks: []llms.Block{
				llms.TextContentBlock("before"),
				llms.ServerToolContentBlock(llms.ServerToolBlock{ID: "ws_1", Name: "web_search"}),
			},
			blockID:        "",
			wantBlockCount: 3,
			wantTargetIdx:  2,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			msg := llms.NewMessage(
				llms.WithRole(llms.RoleAssistant),
				llms.WithBlocks(test.initialBlocks...),
			)
			msg = msg.Update(
				llms.WithTextDelta(test.blockID, " delta"),
				llms.WithTextCitation(test.blockID, citation),
			)

			require.Len(t, msg.Blocks, test.wantBlockCount)
			target := msg.Blocks[test.wantTargetIdx]
			require.Equal(t, llms.BlockTypeText, target.Type())
			assert.Contains(t, target.Text.Text, " delta")
			assert.Equal(t, llms.Citations{citation}, target.Text.Citations)
		})
	}
}
