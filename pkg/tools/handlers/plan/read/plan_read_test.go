package planread_test

import (
	"bytes"
	"context"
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
			name:          "explicitly disabling both returns argument error",
			args:          tools.Args{"pending": false, "completed": false},
			errorContains: "must set at least one",
		},
		{
			name:          "explicitly disabling pending without completed returns argument error",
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
