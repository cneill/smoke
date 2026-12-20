package planpicker_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/cneill/smoke/pkg/models/planpicker"
	"github.com/cneill/smoke/pkg/plan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPickerSelectAndCancel(t *testing.T) {
	t.Parallel()

	plans := []plan.Metadata{
		{PlanID: "first", SessionName: "main", LastUsedAt: time.Now()},
		{PlanID: "second", SessionName: "main", LastUsedAt: time.Now().Add(-time.Minute)},
	}

	model := planpicker.New(plans, 80, 20)
	model, cmd := model.Update(tea.KeyMsg{Type: tea.KeyDown})
	require.Nil(t, cmd)

	_, cmd = model.Update(tea.KeyMsg{Type: tea.KeyEnter})
	require.NotNil(t, cmd)

	selected, ok := cmd().(planpicker.SelectedMessage)
	require.True(t, ok)
	assert.Equal(t, "second", selected.Plan.PlanID)

	_, cmd = model.Update(tea.KeyMsg{Type: tea.KeyEsc})
	require.NotNil(t, cmd)
	assert.IsType(t, planpicker.CanceledMessage{}, cmd())
}

func TestPickerRendersPlanMetadata(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		plan         plan.Metadata
		wantContains []string
		wantExcludes []string
	}{
		{
			name: "named plan with description shows all three lines",
			plan: plan.Metadata{
				PlanID:      "plan-1",
				SessionName: "main",
				LastUsedAt:  time.Now(),
				Name:        "Migrate Authentication to JWT Tokens",
				Description: "Replace session cookies with signed JWTs.",
				LogPath:     "/tmp/plans/plan-1.jsonl",
			},
			wantContains: []string{
				"Migrate Authentication to JWT Tokens",
				"(plan-1, main, ",
				"Replace session cookies with signed JWTs.",
				"/tmp/plans/plan-1.jsonl",
			},
		},
		{
			name: "named plan without description omits the description line",
			plan: plan.Metadata{
				PlanID:      "plan-2",
				SessionName: "main",
				LastUsedAt:  time.Now(),
				Name:        "Refactor Service Layer Validation",
				LogPath:     "/tmp/plans/plan-2.jsonl",
			},
			wantContains: []string{"Refactor Service Layer Validation", "(plan-2, main, ", "/tmp/plans/plan-2.jsonl"},
		},
		{
			name: "unnamed plan falls back to its display name and hides the description",
			plan: plan.Metadata{
				PlanID:      "plan-3",
				SessionName: "main",
				LastUsedAt:  time.Now(),
				Description: "Description for an unnamed plan.",
				LogPath:     "/tmp/plans/plan-3.jsonl",
			},
			wantContains: []string{"plan-3 (main, ", "/tmp/plans/plan-3.jsonl"},
			wantExcludes: []string{"Description for an unnamed plan.", "(plan-3, main, "},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			model := planpicker.New([]plan.Metadata{test.plan}, 120, 40)
			view := model.View()

			for _, want := range test.wantContains {
				assert.Contains(t, view, want)
			}

			for _, exclude := range test.wantExcludes {
				assert.NotContains(t, view, exclude)
			}
		})
	}
}

func TestPickerViewFitsHeight(t *testing.T) {
	t.Parallel()

	longName := strings.Repeat("A", plan.MaxNameLength)
	longDesc := strings.Repeat("This is a long plan description. ", 8)[:plan.MaxDescriptionLength]

	tests := []struct {
		name        string
		numPlans    int
		width       int
		height      int
		planName    string
		description string
	}{
		{name: "few_plans_tall_screen", numPlans: 3, width: 120, height: 40},
		{name: "many_plans_tall_screen", numPlans: 30, width: 120, height: 40},
		{name: "many_plans_short_screen", numPlans: 30, width: 120, height: 15},
		{name: "plans_equal_line_budget", numPlans: 20, width: 120, height: 30},
		{
			name:        "max_length_metadata_narrow_screen",
			numPlans:    10,
			width:       80,
			height:      24,
			planName:    longName,
			description: longDesc,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			plans := make([]plan.Metadata, test.numPlans)
			for planIdx := range plans {
				name := test.planName
				if name == "" {
					name = fmt.Sprintf("Plan %02d", planIdx)
				}

				desc := test.description
				if desc == "" {
					desc = fmt.Sprintf("Description for plan %02d.", planIdx)
				}

				plans[planIdx] = plan.Metadata{
					PlanID:      fmt.Sprintf("plan-%02d", planIdx),
					SessionName: "main",
					LastUsedAt:  time.Now(),
					Name:        name,
					Description: desc,
					LogPath:     fmt.Sprintf("/tmp/plans/plan-%02d.jsonl", planIdx),
				}
			}

			model := planpicker.New(plans, test.width, test.height)

			// Walk the selection through every plan, checking the view never overflows and always shows the selection.
			for i := range plans {
				view := model.View()
				assert.LessOrEqual(t, lipgloss.Height(view), test.height, "selected index %d", i)

				if test.planName == "" {
					assert.Contains(t, view, plans[i].PlanID, "selected index %d", i)
				}

				model, _ = model.Update(tea.KeyMsg{Type: tea.KeyDown})
			}
		})
	}
}

func TestPickerTruncatesUnselectedAndScrollsSelectedDescription(t *testing.T) {
	t.Parallel()

	longDesc := "START " + strings.Repeat("middle ", 25) + "END"
	plans := []plan.Metadata{
		{
			PlanID:      "plan-1",
			SessionName: "main",
			LastUsedAt:  time.Now(),
			Name:        "First Plan",
			Description: longDesc,
			LogPath:     "/tmp/plans/plan-1.jsonl",
		},
		{
			PlanID:      "plan-2",
			SessionName: "main",
			LastUsedAt:  time.Now(),
			Name:        "Second Plan",
			Description: longDesc,
			LogPath:     "/tmp/plans/plan-2.jsonl",
		},
	}

	model := planpicker.New(plans, 80, 24)
	assert.NotNil(t, model.Init(), "overflowing selected description should start scroll ticks")

	view := model.View()
	assert.LessOrEqual(t, lipgloss.Height(view), 24)
	// Unselected plan's overflowing description is truncated with an ellipsis.
	assert.Contains(t, view, "…")

	// Short description needs no scroll ticks.
	shortModel := planpicker.New([]plan.Metadata{
		{PlanID: "plan-3", SessionName: "main", Name: "Short", Description: "Fits easily."},
	}, 80, 24)
	assert.Nil(t, shortModel.Init())
}
