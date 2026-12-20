package planpicker_test

import (
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cneill/smoke/pkg/models/planpicker"
	"github.com/cneill/smoke/pkg/plan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSelectedDescriptionHorizontalScroll(t *testing.T) {
	t.Parallel()

	longDesc := "START " + strings.Repeat("middle ", 20) + "THE_END"
	plans := []plan.Metadata{
		{
			PlanID:      "plan-1",
			SessionName: "main",
			LastUsedAt:  time.Now(),
			Name:        "First Plan",
			Description: longDesc,
		},
		{
			PlanID:      "plan-2",
			SessionName: "main",
			LastUsedAt:  time.Now(),
			Name:        "Second Plan",
			Description: "Short.",
		},
	}

	model := planpicker.New(plans, 80, 24)
	tickCmd := model.Init()
	require.NotNil(t, tickCmd)

	// Capture a single tick message once, then replay it deterministically without sleeping.
	tickMsg := tickCmd()

	// Initially shows the start, not the end.
	initialView := model.View()
	assert.Contains(t, initialView, "START ")
	assert.NotContains(t, initialView, "THE_END")

	// Advance ticks until the end of the description scrolls into view.
	reachedEnd := false

	for range 200 {
		var cmd tea.Cmd

		model, cmd = model.Update(tickMsg)
		require.NotNil(t, cmd)

		if strings.Contains(model.View(), "THE_END") {
			reachedEnd = true
			break
		}
	}

	require.True(t, reachedEnd, "expected description to scroll to THE_END")
	assert.NotContains(t, model.View(), "START ")

	// Advance ticks through the end pause until it wraps back to the start.
	wrapped := false

	for range 50 {
		var cmd tea.Cmd

		model, cmd = model.Update(tickMsg)
		require.NotNil(t, cmd)

		if strings.Contains(model.View(), "START ") {
			wrapped = true
			break
		}
	}

	require.True(t, wrapped, "expected description to wrap back to START")

	// Moving selection to a short plan stops ticking, and stale ticks from the prior selection are ignored.
	model, cmd := model.Update(tea.KeyMsg{Type: tea.KeyDown})
	assert.Nil(t, cmd)

	_, cmd = model.Update(tickMsg)
	assert.Nil(t, cmd)
}
