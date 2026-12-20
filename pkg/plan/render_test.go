package plan_test

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func newTimedCompletion(
	t *testing.T, completionTime time.Time, content string, status plan.CompletionStatus, taskIDs ...string,
) *plan.ItemUnion {
	t.Helper()

	completion := plan.NewCompletionItem(content, taskIDs...).SetStatus(status)
	completion.Time = completionTime

	return completion.ToUnion()
}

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

	completionTime := time.Date(2026, time.December, 20, 2, 34, 0, 0, time.UTC)

	require.NoError(t, mgr.HandleItem(
		newTimedCompletion(t, completionTime, "all done", plan.CompletionStatusSuccess, "t_done", "t_done_child"),
	))
	require.NoError(t, mgr.HandleItem(
		newTimedCompletion(t, completionTime, "superseded by new plan", plan.CompletionStatusObsolete, "t_obsolete"),
	))
	require.NoError(t, mgr.HandleItem(
		newTimedCompletion(t, completionTime, "missing api key", plan.CompletionStatusFailed, "t_failed"),
	))

	pendingOut := mgr.Render(plan.RenderOpts{Pending: true})
	assert.Contains(t, pendingOut, "# Pending plan tasks")
	assert.NotContains(t, pendingOut, "# Completed plan tasks")
	assert.Contains(t, pendingOut, "`t_failed`")
	assert.Contains(t, pendingOut, "status=failed")
	assert.Contains(t, pendingOut, "depends_on=t_done [success]")
	assert.Contains(t, pendingOut, "**Completion (failed, 2026-12-20 02:34:00):** missing api key")
	assert.NotContains(t, pendingOut, "status=pending")
	assert.Contains(t, pendingOut, "`t_pending`")
	assert.Contains(t, pendingOut, "depends_on=t_done [success], t_failed")
	assert.NotContains(t, pendingOut, "`t_obsolete`")
	assert.NotContains(t, pendingOut, "finished task")

	completedOut := mgr.Render(plan.RenderOpts{Completed: true})
	assert.NotContains(t, completedOut, "# Pending plan tasks")
	assert.Contains(t, completedOut, "# Completed plan tasks")
	assert.Contains(t, completedOut, "`t_done`")
	assert.Contains(t, completedOut, "status=success")
	assert.Contains(t, completedOut, "**Completion (success, 2026-12-20 02:34:00):** all done")
	assert.Equal(t, 1, strings.Count(completedOut, "`t_done_child`"), "completed child should not be rendered twice")
	assert.Contains(t, completedOut, "`t_obsolete`")
	assert.Contains(t, completedOut, "status=obsolete")
	assert.Contains(t, completedOut, "**Completion (obsolete, 2026-12-20 02:34:00):** superseded by new plan")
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

		partialCompletion := plan.NewCompletionItem("halfway done", "t1").
			SetStatus(plan.CompletionStatusPartial)
		partialCompletion.Time = time.Date(2026, time.December, 20, 2, 34, 0, 0, time.UTC)
		require.NoError(t, mgr.HandleItem(partialCompletion.ToUnion()))

		assert.Empty(t, mgr.Render(plan.RenderOpts{Completed: true}))

		pendingOut := mgr.Render(plan.RenderOpts{Pending: true})
		assert.Contains(t, pendingOut, "status=partial")
		assert.Contains(t, pendingOut, "**Completion (partial, 2026-12-20 02:34:00):** halfway done")
	})

	t.Run("latest completion note is shown inline while earlier attempts are listed separately", func(t *testing.T) {
		t.Parallel()

		mgr := plan.NewManager(&bytes.Buffer{})
		require.NoError(t, mgr.HandleItem(
			plan.NewTaskItem("t1", "task one", plan.OperationAdd).ToUnion(),
		))

		firstAttempt := plan.NewCompletionItem("first attempt failed", "t1").
			SetStatus(plan.CompletionStatusFailed)
		firstAttempt.Time = time.Date(2026, time.December, 20, 1, 0, 0, 0, time.UTC)
		require.NoError(t, mgr.HandleItem(firstAttempt.ToUnion()))

		secondAttempt := plan.NewCompletionItem("second attempt succeeded", "t1").
			SetStatus(plan.CompletionStatusSuccess)
		secondAttempt.Time = time.Date(2026, time.December, 20, 2, 0, 0, 0, time.UTC)
		require.NoError(t, mgr.HandleItem(secondAttempt.ToUnion()))

		assert.Empty(t, mgr.Render(plan.RenderOpts{Pending: true}))

		completedOut := mgr.Render(plan.RenderOpts{Completed: true})
		completedSection, historySection, found := strings.Cut(completedOut, "# Past completion attempts")
		require.True(t, found, completedOut)

		assert.Contains(t, completedSection, "status=success")
		assert.Contains(t, completedSection, "**Completion (success, 2026-12-20 02:00:00):** second attempt succeeded")
		assert.NotContains(t, completedSection, "first attempt failed")
		assert.Contains(t, historySection, "status=failed")
		assert.Contains(t, historySection, "`t1` (attempted 2026-12-20 01:00:00; status=failed): first attempt failed")
		assert.NotContains(t, historySection, "attempted 2026-12-20 02:00:00", "only superseded attempts belong in history")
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

func TestManagerRenderTimestampsAndOrder(t *testing.T) {
	t.Parallel()

	added := time.Date(2026, time.December, 20, 1, 0, 0, 0, time.UTC)
	secondAdded := added.Add(time.Minute)
	revised := added.Add(2 * time.Hour)

	mgr := plan.NewManager(&bytes.Buffer{})

	firstTask := plan.NewTaskItem("first_task", "first task", plan.OperationAdd)
	firstTask.Time = added
	require.NoError(t, mgr.HandleItem(firstTask.ToUnion()))

	secondTask := plan.NewTaskItem("second_task", "second task", plan.OperationAdd)
	secondTask.Time = secondAdded
	require.NoError(t, mgr.HandleItem(secondTask.ToUnion()))

	firstTaskUpdate := plan.NewTaskItem("first_task", "first task updated", plan.OperationUpdate)
	firstTaskUpdate.Time = revised
	require.NoError(t, mgr.HandleItem(firstTaskUpdate.ToUnion()))

	out := mgr.Render(plan.RenderOpts{Pending: true})

	assert.NotContains(t, out, "status=pending")
	assert.Contains(
		t, out,
		"`first_task` (added 2026-12-20 01:00:00; updated 2026-12-20 03:00:00): first task updated",
	)
	assert.Contains(t, out, "`second_task` (added 2026-12-20 01:01:00): second task")
	assert.Less(
		t, strings.Index(out, "`first_task`"), strings.Index(out, "`second_task`"),
		"a revised task should keep its original position",
	)
}

func TestManagerRenderHidesOrphanedContext(t *testing.T) {
	t.Parallel()

	added := time.Date(2026, time.December, 20, 1, 0, 0, 0, time.UTC)
	revised := added.Add(time.Hour)

	mgr := plan.NewManager(&bytes.Buffer{})

	task := plan.NewTaskItem("task1", "task one", plan.OperationAdd)
	task.Time = added
	require.NoError(t, mgr.HandleItem(task.ToUnion()))

	attached := plan.NewContextItem(plan.ContextTypeConstraint, "attached constraint", plan.OperationAdd).
		SetID("ctx_attached").
		SetOwners("task1")
	attached.Time = added
	require.NoError(t, mgr.HandleItem(attached.ToUnion()))

	orphan := plan.NewContextItem(plan.ContextTypeDecision, "inaccurate decision", plan.OperationAdd).
		SetID("ctx_orphan").
		SetOwners("task1")
	orphan.Time = added
	require.NoError(t, mgr.HandleItem(orphan.ToUnion()))

	orphanUpdate := plan.NewContextItem(plan.ContextTypeDecision, "inaccurate decision", plan.OperationUpdate).
		SetID("ctx_orphan").
		SetOwners()
	orphanUpdate.Time = revised
	require.NoError(t, mgr.HandleItem(orphanUpdate.ToUnion()))

	for _, opts := range []plan.RenderOpts{{Pending: true}, {Completed: true}, {Pending: true, Completed: true}} {
		out := mgr.Render(opts)

		assert.NotContains(t, out, "ctx_orphan", out)
		assert.NotContains(t, out, "inaccurate decision", out)
	}

	pendingOut := mgr.Render(plan.RenderOpts{Pending: true})
	assert.Contains(
		t, pendingOut,
		"`ctx_attached` (type=constraint; added 2026-12-20 01:00:00): attached constraint",
	)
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
			expectPendingContains:   []string{"`child_task`", "parent=parent_task [success]"},
			expectPendingExcludes:   []string{"`parent_task`"},
			expectCompletedContains: []string{"`parent_task`"},
			expectCompletedExcludes: []string{"`child_task`", "parent=parent_task"},
		},
		{
			name:                    "pending child of obsolete parent",
			parentStatus:            plan.CompletionStatusObsolete,
			expectPendingContains:   []string{"`child_task`", "parent=parent_task [obsolete]"},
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

func TestManagerRenderObsoleteDependencyAnnotation(t *testing.T) {
	t.Parallel()

	mgr := plan.NewManager(&bytes.Buffer{})
	require.NoError(t, mgr.ApplyItems([]*plan.ItemUnion{
		plan.NewTaskItem("t_old", "old task", plan.OperationAdd).ToUnion(),
		plan.NewTaskItem("t_next", "next task", plan.OperationAdd).SetDependencies("t_old").ToUnion(),
		plan.NewCompletionItem("dropped", "t_old").SetStatus(plan.CompletionStatusObsolete).ToUnion(),
	}))

	out := mgr.Render(plan.RenderOpts{Pending: true})
	assert.Contains(t, out, "depends_on=t_old [obsolete]")
}

func TestManagerRenderMultilineContent(t *testing.T) {
	t.Parallel()

	t1Time := time.Date(2026, time.December, 20, 1, 0, 0, 0, time.UTC)
	t2Time := time.Date(2026, time.December, 20, 2, 0, 0, 0, time.UTC)

	mgr := plan.NewManager(&bytes.Buffer{})

	parent := plan.NewTaskItem("t_parent", "parent line 1\nparent line 2", plan.OperationAdd)
	parent.Time = t1Time
	require.NoError(t, mgr.HandleItem(parent.ToUnion()))

	child := plan.NewTaskItem("t_child", "child line 1\nchild line 2", plan.OperationAdd).SetParent("t_parent")
	child.Time = t1Time
	require.NoError(t, mgr.HandleItem(child.ToUnion()))

	ctxItem := plan.NewContextItem(plan.ContextTypeDecision, "ctx line 1\n\nctx line 3", plan.OperationAdd).
		SetID("ctx_multi").
		SetOwners("t_parent")
	ctxItem.Time = t1Time
	require.NoError(t, mgr.HandleItem(ctxItem.ToUnion()))

	require.NoError(t, mgr.HandleItem(
		newTimedCompletion(t, t1Time, "attempt 1 line 1\nattempt 1 line 2", plan.CompletionStatusFailed, "t_parent"),
	))
	require.NoError(t, mgr.HandleItem(
		newTimedCompletion(t, t2Time, "attempt 2 line 1\nattempt 2 line 2", plan.CompletionStatusPartial, "t_parent"),
	))

	out := mgr.Render(plan.RenderOpts{Pending: true})

	assert.Contains(t, out, "* `t_parent` (added 2026-12-20 01:00:00; status=partial): parent line 1\n\tparent line 2\n")
	assert.Contains(t, out, "\t* **Completion (partial, 2026-12-20 02:00:00):** attempt 2 line 1\n\t\tattempt 2 line 2\n")
	assert.Contains(t, out, "\t\t* `ctx_multi` (type=decision; added 2026-12-20 01:00:00): ctx line 1\n\n\t\t\tctx line 3\n")
	assert.Contains(t, out, "\t\t* `t_child` (added 2026-12-20 01:00:00): child line 1\n\t\t\tchild line 2\n")
	assert.Contains(t, out, "* `t_parent` (attempted 2026-12-20 01:00:00; status=failed): attempt 1 line 1\n\tattempt 1 line 2\n")
}

func TestManagerRenderSharedContextDeduplication(t *testing.T) {
	t.Parallel()

	added := time.Date(2026, time.December, 20, 1, 0, 0, 0, time.UTC)

	mgr := plan.NewManager(&bytes.Buffer{})
	require.NoError(t, mgr.ApplyItems([]*plan.ItemUnion{
		plan.NewTaskItem("t_first", "first pending", plan.OperationAdd).ToUnion(),
		plan.NewTaskItem("t_second", "second pending", plan.OperationAdd).ToUnion(),
		plan.NewTaskItem("t_done", "completed task", plan.OperationAdd).ToUnion(),
	}))

	shared := plan.NewContextItem(plan.ContextTypeConstraint, "shared constraint body", plan.OperationAdd).
		SetID("ctx_shared").
		SetOwners("t_first", "t_second", "t_done")
	shared.Time = added
	require.NoError(t, mgr.HandleItem(shared.ToUnion()))
	require.NoError(t, mgr.HandleItem(
		newTimedCompletion(t, added, "done", plan.CompletionStatusSuccess, "t_done"),
	))

	bothOut := mgr.Render(plan.RenderOpts{Pending: true, Completed: true})
	assert.Equal(t, 1, strings.Count(bothOut, "shared constraint body"), bothOut)
	assert.Equal(t, 2, strings.Count(bothOut, "`ctx_shared` (see above)"), bothOut)
	assert.Contains(t, bothOut, "`ctx_shared` (type=constraint; added 2026-12-20 01:00:00): shared constraint body")

	// A separate Render call starts fresh and still renders the full body on first appearance.
	completedOnlyOut := mgr.Render(plan.RenderOpts{Completed: true})
	assert.Equal(t, 1, strings.Count(completedOnlyOut, "shared constraint body"), completedOnlyOut)
	assert.NotContains(t, completedOnlyOut, "(see above)")
}
