package plan_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManagerRenderStatusesAndDeps(t *testing.T) {
	t.Parallel()

	mgr := plan.NewManager(&bytes.Buffer{})

	require.NoError(t, mgr.HandleItem(
		plan.NewTaskItem("t_done", "finished task", plan.OperationAdd).ToUnion(),
	))
	require.NoError(t, mgr.HandleItem(
		plan.NewTaskItem("t_done_child", "finished child", plan.OperationAdd).
			SetParent("t_done").
			ToUnion(),
	))
	require.NoError(t, mgr.HandleItem(
		plan.NewTaskItem("t_obsolete", "dropped task", plan.OperationAdd).ToUnion(),
	))
	require.NoError(t, mgr.HandleItem(
		plan.NewTaskItem("t_failed", "blocked task", plan.OperationAdd).
			SetDependencies("t_done").
			ToUnion(),
	))
	require.NoError(t, mgr.HandleItem(
		plan.NewTaskItem("t_pending", "todo task", plan.OperationAdd).
			SetDependencies("t_done", "t_failed").
			ToUnion(),
	))

	require.NoError(t, mgr.HandleItem(
		plan.NewCompletionItem("all done", "t_done", "t_done_child").
			SetStatus(plan.CompletionStatusSuccess).
			ToUnion(),
	))
	require.NoError(t, mgr.HandleItem(
		plan.NewCompletionItem("superseded by new plan", "t_obsolete").
			SetStatus(plan.CompletionStatusObsolete).
			ToUnion(),
	))
	require.NoError(t, mgr.HandleItem(
		plan.NewCompletionItem("missing api key", "t_failed").
			SetStatus(plan.CompletionStatusFailed).
			ToUnion(),
	))

	pendingOut := mgr.Render(plan.RenderOpts{Pending: true})
	assert.Contains(t, pendingOut, "# Pending plan tasks")
	assert.NotContains(t, pendingOut, "# Completed plan tasks")
	assert.Contains(t, pendingOut, "`t_failed`")
	assert.Contains(t, pendingOut, "status=failed")
	assert.Contains(t, pendingOut, "depends_on=t_done")
	assert.Contains(t, pendingOut, "**Completion (failed):** missing api key")
	assert.Contains(t, pendingOut, "`t_pending`")
	assert.Contains(t, pendingOut, "depends_on=t_done, t_failed")
	assert.NotContains(t, pendingOut, "`t_obsolete`")
	assert.NotContains(t, pendingOut, "finished task")

	completedOut := mgr.Render(plan.RenderOpts{Completed: true})
	assert.NotContains(t, completedOut, "# Pending plan tasks")
	assert.Contains(t, completedOut, "# Completed plan tasks")
	assert.Contains(t, completedOut, "`t_done`")
	assert.Contains(t, completedOut, "status=success")
	assert.Contains(t, completedOut, "**Completion (success):** all done")
	assert.Equal(t, 1, strings.Count(completedOut, "`t_done_child`"), "completed child should not be rendered twice")
	assert.Contains(t, completedOut, "`t_obsolete`")
	assert.Contains(t, completedOut, "status=obsolete")
	assert.Contains(t, completedOut, "**Completion (obsolete):** superseded by new plan")
	assert.NotContains(t, completedOut, "`t_failed`")
	assert.NotContains(t, completedOut, "`t_pending`")
}

func TestManagerRenderCompletionEdgeCases(t *testing.T) {
	t.Parallel()

	t.Run("completed view is empty when only failed or partial tasks exist", func(t *testing.T) {
		t.Parallel()

		mgr := plan.NewManager(&bytes.Buffer{})
		require.NoError(t, mgr.HandleItem(
			plan.NewTaskItem("t1", "task one", plan.OperationAdd).ToUnion(),
		))
		require.NoError(t, mgr.HandleItem(
			plan.NewCompletionItem("halfway done", "t1").
				SetStatus(plan.CompletionStatusPartial).
				ToUnion(),
		))

		assert.Empty(t, mgr.Render(plan.RenderOpts{Completed: true}))

		pendingOut := mgr.Render(plan.RenderOpts{Pending: true})
		assert.Contains(t, pendingOut, "status=partial")
		assert.Contains(t, pendingOut, "**Completion (partial):** halfway done")
	})

	t.Run("latest completion note is shown inline while earlier attempts are listed separately", func(t *testing.T) {
		t.Parallel()

		mgr := plan.NewManager(&bytes.Buffer{})
		require.NoError(t, mgr.HandleItem(
			plan.NewTaskItem("t1", "task one", plan.OperationAdd).ToUnion(),
		))
		require.NoError(t, mgr.HandleItem(
			plan.NewCompletionItem("first attempt failed", "t1").
				SetStatus(plan.CompletionStatusFailed).
				ToUnion(),
		))
		require.NoError(t, mgr.HandleItem(
			plan.NewCompletionItem("second attempt succeeded", "t1").
				SetStatus(plan.CompletionStatusSuccess).
				ToUnion(),
		))

		assert.Empty(t, mgr.Render(plan.RenderOpts{Pending: true}))

		completedOut := mgr.Render(plan.RenderOpts{Completed: true})
		completedSection, historySection, found := strings.Cut(completedOut, "# Past completion attempts")
		require.True(t, found, completedOut)

		assert.Contains(t, completedSection, "status=success")
		assert.Contains(t, completedSection, "**Completion (success):** second attempt succeeded")
		assert.NotContains(t, completedSection, "first attempt failed")
		assert.Contains(t, historySection, "status=failed")
		assert.Contains(t, historySection, "first attempt failed")
	})

	t.Run("completion history is scoped to rendered views", func(t *testing.T) {
		t.Parallel()

		mgr := plan.NewManager(&bytes.Buffer{})
		require.NoError(t, mgr.HandleItem(
			plan.NewTaskItem("t_pending", "pending task", plan.OperationAdd).ToUnion(),
		))
		require.NoError(t, mgr.HandleItem(
			plan.NewCompletionItem("initial failure", "t_pending").
				SetStatus(plan.CompletionStatusFailed).
				ToUnion(),
		))
		require.NoError(t, mgr.HandleItem(
			plan.NewCompletionItem("now partial", "t_pending").
				SetStatus(plan.CompletionStatusPartial).
				ToUnion(),
		))

		assert.Empty(t, mgr.Render(plan.RenderOpts{Completed: true}))

		pendingOut := mgr.Render(plan.RenderOpts{Pending: true})
		pendingSection, historySection, found := strings.Cut(pendingOut, "# Past completion attempts")
		require.True(t, found, pendingOut)
		assert.Contains(t, pendingSection, "now partial")
		assert.Contains(t, historySection, "initial failure")
	})
}

func assertRenderSection(t *testing.T, section string, expectContains, expectExcludes []string) {
	t.Helper()

	for _, s := range expectContains {
		assert.Contains(t, section, s)
	}

	for _, s := range expectExcludes {
		assert.NotContains(t, section, s)
	}
}

func TestManagerRenderMixedStatusSubtasks(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name                    string
		parentStatus            plan.CompletionStatus // empty means pending
		childStatus             plan.CompletionStatus // empty means pending
		expectPendingContains   []string
		expectPendingExcludes   []string
		expectCompletedContains []string
		expectCompletedExcludes []string
	}{
		{
			name:                    "completed child of pending parent",
			childStatus:             plan.CompletionStatusSuccess,
			expectPendingContains:   []string{"`parent_task`"},
			expectPendingExcludes:   []string{"`child_task`", "parent=parent_task"},
			expectCompletedContains: []string{"`child_task`", "parent=parent_task"},
			expectCompletedExcludes: []string{"`parent_task`"},
		},
		{
			name:                    "pending child of completed parent",
			parentStatus:            plan.CompletionStatusSuccess,
			expectPendingContains:   []string{"`child_task`", "parent=parent_task"},
			expectPendingExcludes:   []string{"`parent_task`"},
			expectCompletedContains: []string{"`parent_task`"},
			expectCompletedExcludes: []string{"`child_task`", "parent=parent_task"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()

			mgr := plan.NewManager(&bytes.Buffer{})
			require.NoError(t, mgr.HandleItem(
				plan.NewTaskItem("parent_task", "parent task", plan.OperationAdd).ToUnion(),
			))
			require.NoError(t, mgr.HandleItem(
				plan.NewTaskItem("child_task", "child task", plan.OperationAdd).
					SetParent("parent_task").
					ToUnion(),
			))

			if test.parentStatus != "" {
				require.NoError(t, mgr.HandleItem(
					plan.NewCompletionItem("parent note", "parent_task").
						SetStatus(test.parentStatus).
						ToUnion(),
				))
			}

			if test.childStatus != "" {
				require.NoError(t, mgr.HandleItem(
					plan.NewCompletionItem("child note", "child_task").
						SetStatus(test.childStatus).
						ToUnion(),
				))
			}

			out := mgr.Render(plan.RenderOpts{Pending: true, Completed: true})
			pendingSection, completedSection, found := strings.Cut(out, "# Completed plan tasks")
			require.True(t, found, out)

			assert.Equal(t, 1, strings.Count(out, "`parent_task`"), out)
			assert.Equal(t, 1, strings.Count(out, "`child_task`"), out)

			assertRenderSection(t, pendingSection, test.expectPendingContains, test.expectPendingExcludes)
			assertRenderSection(t, completedSection, test.expectCompletedContains, test.expectCompletedExcludes)
		})
	}
}
