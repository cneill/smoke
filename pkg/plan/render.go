package plan

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
)

type RenderOpts struct {
	Pending   bool
	Completed bool
}

func (m *Manager) Render(opts RenderOpts) string {
	builder := &strings.Builder{}
	renderedIDs := map[string]struct{}{}

	if opts.Pending {
		for id := range m.printPendingTasks(builder) {
			renderedIDs[id] = struct{}{}
		}
	}

	if opts.Completed {
		for id := range m.printCompletedTasks(builder) {
			renderedIDs[id] = struct{}{}
		}
	}

	m.printCompletionHistory(renderedIDs, builder)

	return builder.String()
}

func (m *Manager) printPendingTasks(builder *strings.Builder) map[string]struct{} {
	pending := m.GetPendingTasks()
	if len(pending) == 0 {
		return nil
	}

	pendingIDs := make(map[string]struct{}, len(pending))
	for _, task := range pending {
		pendingIDs[task.ID] = struct{}{}
	}

	fmt.Fprint(builder, "\n# Pending plan tasks\n\n")

	for _, task := range pending {
		if _, parentPending := pendingIDs[task.Parent]; task.Parent != "" && parentPending {
			continue
		}

		m.printNested(task, 0, false, pendingIDs, builder)
	}

	return pendingIDs
}

func (m *Manager) printCompletedTasks(builder *strings.Builder) map[string]struct{} {
	completedStatuses := m.Completed()
	if len(completedStatuses) == 0 {
		return nil
	}

	ordered := []*TaskItem{}
	completedIDs := map[string]struct{}{}

	for id, status := range completedStatuses {
		if !isTerminalStatus(status) {
			continue
		}

		item := m.GetItemByID(id)
		if item == nil || item.TaskItem == nil {
			continue
		}

		ordered = append(ordered, item.TaskItem)
		completedIDs[id] = struct{}{}
	}

	if len(ordered) == 0 {
		return nil
	}

	fmt.Fprint(builder, "\n# Completed plan tasks\n\n")

	sort.Slice(ordered, func(i, j int) bool {
		return ordered[i].Time.Before(ordered[j].Time)
	})

	for _, task := range ordered {
		if _, parentCompleted := completedIDs[task.Parent]; task.Parent != "" && parentCompleted {
			continue
		}

		m.printNested(task, 0, true, completedIDs, builder)
	}

	return completedIDs
}

// printCompletionHistory renders superseded completion attempts for tasks included in the rendered view.
func (m *Manager) printCompletionHistory(renderedIDs map[string]struct{}, builder *strings.Builder) {
	if len(renderedIDs) == 0 {
		return
	}

	type pastAttempt struct {
		taskID  string
		attempt *CompletionItem
	}

	pastAttempts := []pastAttempt{}

	for taskID := range renderedIDs {
		attempts := m.CompletionAttempts(taskID)
		if len(attempts) < 2 {
			continue
		}

		for _, attempt := range attempts[:len(attempts)-1] {
			pastAttempts = append(pastAttempts, pastAttempt{taskID: taskID, attempt: attempt})
		}
	}

	if len(pastAttempts) == 0 {
		return
	}

	slices.SortFunc(pastAttempts, func(a, b pastAttempt) int {
		return a.attempt.Time.Compare(b.attempt.Time)
	})

	fmt.Fprint(builder, "\n# Past completion attempts\n\n")

	for _, past := range pastAttempts {
		fmt.Fprintf(
			builder,
			"* `%s` (added %s; status=%s): %s\n",
			past.taskID, past.attempt.Time.Format(time.DateTime), past.attempt.Status, past.attempt.Content,
		)
	}
}

func (m *Manager) printNested(task *TaskItem, indent int, addStatus bool, visible map[string]struct{}, builder *strings.Builder) {
	spacing := strings.Repeat("\t", indent)
	comp := m.GetLatestCompletionFor(task.ID)
	includeParent := indent == 0 && task.Parent != ""

	fmt.Fprintf(builder, "%s* `%s` (%s): %s\n", spacing, task.ID, taskMeta(task, comp, addStatus, includeParent), task.Content)

	if comp != nil {
		fmt.Fprintf(builder, "%s\t* **Completion (%s):** %s\n", spacing, comp.Status, comp.Content)
	}

	m.printTaskContext(task, spacing, builder)
	m.printNestedChildren(task, indent, visible, builder)
}

func taskMeta(task *TaskItem, comp *CompletionItem, addStatus, includeParent bool) string {
	metaParts := []string{"added " + task.Time.Format(time.DateTime)}

	switch {
	case comp != nil:
		metaParts = append(metaParts, "status="+string(comp.Status))
	case addStatus:
		metaParts = append(metaParts, "status=pending")
	}

	if includeParent {
		metaParts = append(metaParts, "parent="+task.Parent)
	}

	if len(task.Dependencies) > 0 {
		metaParts = append(metaParts, "depends_on="+strings.Join(task.Dependencies, ", "))
	}

	return strings.Join(metaParts, "; ")
}

func (m *Manager) printTaskContext(task *TaskItem, spacing string, builder *strings.Builder) {
	context := m.GetContextFor(task.ID)
	if len(context) == 0 {
		return
	}

	fmt.Fprintf(builder, "%s\t* **Context for `%s`:**\n", spacing, task.ID)

	for _, context := range context {
		fmt.Fprintf(builder, "%s\t\t* `%s` (type=%s): %s\n", spacing, context.ID, context.ContextType, context.Content)
	}
}

func (m *Manager) printNestedChildren(task *TaskItem, indent int, visible map[string]struct{}, builder *strings.Builder) {
	children := m.GetChildrenFor(task.ID)
	if len(children) == 0 {
		return
	}

	visibleChildren := make([]*TaskItem, 0, len(children))

	for _, child := range children {
		if _, ok := visible[child.ID]; ok {
			visibleChildren = append(visibleChildren, child)
		}
	}

	if len(visibleChildren) == 0 {
		return
	}

	spacing := strings.Repeat("\t", indent)
	fmt.Fprintf(builder, "%s\t* **Children for `%s`:**\n", spacing, task.ID)

	for _, child := range visibleChildren {
		m.printNested(child, indent+2, true, visible, builder)
	}
}
