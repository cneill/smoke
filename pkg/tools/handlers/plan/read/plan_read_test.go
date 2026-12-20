package planread_test

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/tools"
	planread "github.com/cneill/smoke/pkg/tools/handlers/plan/read"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlanReadDefaultsAndFlags(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name           string
		args           tools.Args
		expectContains []string
		expectExcludes []string
		errorContains  string
	}{
		{
			name:           "defaults to pending when no flags provided",
			args:           tools.Args{},
			expectContains: []string{"# Pending plan tasks", "`pending_task`"},
			expectExcludes: []string{"# Completed plan tasks", "`done_task`"},
		},
		{
			name:           "completed only",
			args:           tools.Args{"completed": true},
			expectContains: []string{"# Completed plan tasks", "`done_task`"},
			expectExcludes: []string{"# Pending plan tasks", "`pending_task`"},
		},
		{
			name:           "both pending and completed",
			args:           tools.Args{"pending": true, "completed": true},
			expectContains: []string{"# Pending plan tasks", "`pending_task`", "# Completed plan tasks", "`done_task`"},
		},
		{
			name:          "explicit false is not treated as omitted",
			args:          tools.Args{"pending": false},
			errorContains: "must set at least one",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			mgr := plan.NewManager(&bytes.Buffer{})
			require.NoError(t, mgr.HandleItem(plan.NewTaskItem("pending_task", "still todo", plan.OperationAdd).ToUnion()))
			require.NoError(t, mgr.HandleItem(plan.NewTaskItem("done_task", "already done", plan.OperationAdd).ToUnion()))
			require.NoError(t, mgr.HandleItem(plan.NewCompletionItem("finished", "done_task").ToUnion()))

			tool, err := planread.New(".", "test")
			require.NoError(t, err)

			wantsMgr, ok := tool.(tools.WantsPlanManager)
			require.True(t, ok)
			wantsMgr.SetPlanManager(mgr)

			out, err := tool.Run(context.Background(), test.args)
			if test.errorContains != "" {
				require.ErrorContains(t, err, test.errorContains)

				return
			}

			require.NoError(t, err)

			for _, s := range test.expectContains {
				assert.Contains(t, out.Text, s)
			}

			for _, s := range test.expectExcludes {
				assert.NotContains(t, out.Text, s)
			}
		})
	}
}

func TestPlanReadHeader(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		metadata     plan.Metadata
		addTask      bool
		expectedHead string
	}{
		{
			name:         "named plan with description",
			metadata:     plan.Metadata{Name: "Migrate Authentication", Description: "Replace session cookies with signed JWTs."},
			addTask:      true,
			expectedHead: "# Migrate Authentication\n\nReplace session cookies with signed JWTs.\n\n",
		},
		{
			name:         "named plan without description",
			metadata:     plan.Metadata{Name: "Refactor Validation"},
			addTask:      true,
			expectedHead: "# Refactor Validation\n\n",
		},
		{
			name:     "unnamed plan has no header",
			metadata: plan.Metadata{PlanID: "plan-1"},
			addTask:  true,
		},
		{
			name:         "named empty plan keeps the empty fallback under the header",
			metadata:     plan.Metadata{Name: "Empty Plan"},
			expectedHead: "# Empty Plan\n\nNo pending plan items.",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			mgr := plan.NewManager(&bytes.Buffer{})
			name := test.metadata.Name
			description := test.metadata.Description
			update := plan.MetadataUpdate{}

			if name != "" {
				update.Name = &name
			}

			if description != "" {
				update.Description = &description
			}

			require.NoError(t, mgr.UpdateMetadata(update))

			if test.addTask {
				require.NoError(t, mgr.HandleItem(plan.NewTaskItem("pending_task", "still todo", plan.OperationAdd).ToUnion()))
			}

			tool, err := planread.New(".", "test")
			require.NoError(t, err)

			wantsMgr, ok := tool.(tools.WantsPlanManager)
			require.True(t, ok)
			wantsMgr.SetPlanManager(mgr)

			out, err := tool.Run(context.Background(), tools.Args{})
			require.NoError(t, err)

			switch {
			case test.expectedHead == "":
				assert.Equal(t, out.Text, mgr.Render(plan.RenderOpts{Pending: true}))
			case test.addTask:
				assert.True(t, strings.HasPrefix(out.Text, test.expectedHead), "got %q", out.Text)
				assert.Contains(t, out.Text, "# Pending plan tasks")
			default:
				assert.Equal(t, test.expectedHead, out.Text)
			}
		})
	}
}
