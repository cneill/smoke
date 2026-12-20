package planupdate

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/tools"
	"github.com/cneill/smoke/pkg/utils"
)

const (
	ParamTasks             = "tasks"
	ParamTasksContent      = "content"
	ParamTasksID           = "id"
	ParamTasksParentID     = "parent_id"
	ParamTasksDependencies = "dependencies"

	ParamContext        = "context"
	ParamContextType    = "type"
	ParamContextContent = "content"
	ParamContextID      = "id"
	ParamContextOwners  = "owners"
)

type PlanUpdate struct {
	ProjectPath string
	SessionName string
	PlanManager *plan.Manager
}

func New(projectPath, sessionName string) (tools.Tool, error) {
	return &PlanUpdate{
		ProjectPath: projectPath,
		SessionName: sessionName,
	}, nil
}

func (p *PlanUpdate) Name() string { return tools.NamePlanUpdate }
func (p *PlanUpdate) Description() string {
	examples := tools.CollectExamples(p.Examples()...)

	return "Update existing tasks and/or context items by ID. Omitted fields keep their current values. " +
		"Pass \"\" for `parent_id` to detach a task, or `[]` for `dependencies`/`owners` to clear them." + examples
}

func (p *PlanUpdate) SetPlanManager(manager *plan.Manager) { p.PlanManager = manager }

func (p *PlanUpdate) Examples() tools.Examples {
	return tools.Examples{
		{
			Description: "Partially update a task (re-parent and replace dependencies) and reassign a context item's owners",
			Args: tools.Args{
				ParamTasks: []tools.Args{
					{
						ParamTasksID:           "validate_input",
						ParamTasksParentID:     "service_layer",
						ParamTasksDependencies: []string{"define_schema"},
					},
				},
				ParamContext: []tools.Args{
					{
						ParamContextID:     "schema_constraint",
						ParamContextOwners: []string{"validate_input", "define_schema"},
					},
				},
			},
		},
	}
}

func (p *PlanUpdate) Params() tools.Params {
	return tools.Params{
		{
			Key:         ParamTasks,
			Description: "Existing tasks to update.",
			Type:        tools.ParamTypeArray,
			Required:    false,
			ItemType:    tools.ParamTypeObject,
			NestedParams: tools.Params{
				{
					Key:         ParamTasksID,
					Description: "ID of the existing task.",
					Type:        tools.ParamTypeString,
					Required:    true,
				},
				{
					Key:         ParamTasksContent,
					Description: "Updated task description.",
					Type:        tools.ParamTypeString,
					Required:    false,
				},
				{
					Key:         ParamTasksParentID,
					Description: "New parent task ID, or \"\" to detach.",
					Type:        tools.ParamTypeString,
					Required:    false,
				},
				{
					Key:         ParamTasksDependencies,
					Description: "Full replacement list of dependency task IDs (pass [] to clear).",
					Type:        tools.ParamTypeArray,
					ItemType:    tools.ParamTypeString,
					Required:    false,
				},
			},
		},
		{
			Key:         ParamContext,
			Description: "Existing context items to update.",
			Type:        tools.ParamTypeArray,
			Required:    false,
			ItemType:    tools.ParamTypeObject,
			NestedParams: tools.Params{
				{
					Key:         ParamContextID,
					Description: "ID of the existing context item.",
					Type:        tools.ParamTypeString,
					Required:    true,
				},
				{
					Key:         ParamContextContent,
					Description: "Updated context content.",
					Type:        tools.ParamTypeString,
					Required:    false,
				},
				{
					Key: ParamContextType,
					Description: fmt.Sprintf(
						"%q: source code snippet to avoid re-reading; %q: user design decision; %q: external info "+
							"or rationale; %q: user/codebase/external constraint; %q: existing project pattern.",
						plan.ContextTypeCode, plan.ContextTypeDecision, plan.ContextTypeReference,
						plan.ContextTypeConstraint, plan.ContextTypeConvention,
					),
					Type: tools.ParamTypeString,
					EnumStringValues: utils.ToStrings(
						plan.ContextTypeCode, plan.ContextTypeConstraint, plan.ContextTypeDecision,
						plan.ContextTypeConvention, plan.ContextTypeReference,
					),
					Required: false,
				},
				{
					Key:         ParamContextOwners,
					Description: "Full replacement list of task IDs this context applies to (pass [] to clear/orphan).",
					Type:        tools.ParamTypeArray,
					ItemType:    tools.ParamTypeString,
					Required:    false,
				},
			},
		},
	}
}

func (p *PlanUpdate) Run(_ context.Context, args tools.Args) (*tools.Output, error) {
	if p.PlanManager == nil {
		return nil, fmt.Errorf("plan manager not set")
	}

	taskItems, contextItems, err := p.buildItems(args)
	if err != nil {
		return nil, err
	}

	if len(taskItems) == 0 && len(contextItems) == 0 {
		return nil, fmt.Errorf("no tasks or context items were provided to update")
	}

	allItems := make([]*plan.ItemUnion, 0, len(taskItems)+len(contextItems))
	allItems = append(allItems, taskItems...)
	allItems = append(allItems, contextItems...)

	if err := p.PlanManager.ApplyItems(allItems); err != nil {
		return nil, fmt.Errorf("invalid plan update: %w", err)
	}

	return &tools.Output{Text: updateOutput(taskItems, contextItems)}, nil
}

func (p *PlanUpdate) buildItems(args tools.Args) ([]*plan.ItemUnion, []*plan.ItemUnion, error) {
	var (
		taskItems, contextItems []*plan.ItemUnion
		err                     error
	)

	if tasks := args.GetArgsObjectSlice(ParamTasks); tasks != nil {
		taskItems, err = p.buildTasks(tasks)
		if err != nil {
			return nil, nil, err
		}
	}

	if context := args.GetArgsObjectSlice(ParamContext); context != nil {
		contextItems, err = p.buildContext(context)
		if err != nil {
			return nil, nil, err
		}
	}

	return taskItems, contextItems, nil
}

func (p *PlanUpdate) buildTasks(tasks []tools.Args) ([]*plan.ItemUnion, error) {
	items := make([]*plan.ItemUnion, len(tasks))
	staged := map[string]*plan.TaskItem{}

	for taskIdx, rawTask := range tasks {
		slog.Debug("Updating task details", "num", taskIdx, "task", rawTask)
		id := rawTask.GetString(ParamTasksID)

		existing := staged[*id]
		if existing == nil {
			item := p.PlanManager.GetItemByID(*id)
			if item == nil {
				return nil, fmt.Errorf("no existing task with the ID %q was found to update", *id)
			}

			if item.Type() != plan.ItemTypeTask {
				return nil, fmt.Errorf("item with ID %q is a %s, not a task", *id, item.Type())
			}

			existing = item.TaskItem
		}

		content := rawTask.GetString(ParamTasksContent)
		if content == nil {
			content = &existing.Content
		}

		parentID := rawTask.GetString(ParamTasksParentID)
		if parentID == nil {
			parentID = &existing.Parent
		}

		dependencies := rawTask.GetStringSlice(ParamTasksDependencies)
		if dependencies == nil {
			dependencies = append([]string{}, existing.Dependencies...)
		}

		task := plan.NewTaskItem(*id, *content, plan.OperationUpdate).
			SetParent(*parentID).
			SetDependencies(dependencies...)

		staged[*id] = task
		items[taskIdx] = task.ToUnion()
	}

	return items, nil
}

func (p *PlanUpdate) buildContext(context []tools.Args) ([]*plan.ItemUnion, error) {
	items := make([]*plan.ItemUnion, len(context))
	staged := map[string]*plan.ContextItem{}

	for contextIdx, rawContext := range context {
		slog.Debug("Updating context details", "num", contextIdx, "context", rawContext)

		id := rawContext.GetString(ParamContextID)

		existing := staged[*id]
		if existing == nil {
			item := p.PlanManager.GetItemByID(*id)
			if item == nil {
				return nil, fmt.Errorf("no existing context item with the ID %q was found to update", *id)
			}

			if item.Type() != plan.ItemTypeContext {
				return nil, fmt.Errorf("item with ID %q is a %s, not a context item", *id, item.Type())
			}

			existing = item.ContextItem
		}

		contextType := rawContext.GetString(ParamContextType)
		if contextType == nil {
			existingType := string(existing.ContextType)
			contextType = &existingType
		}

		content := rawContext.GetString(ParamContextContent)
		if content == nil {
			content = &existing.Content
		}

		owners := rawContext.GetStringSlice(ParamContextOwners)
		if owners == nil {
			owners = append([]string{}, existing.Owners...)
		}

		contextItem := plan.NewContextItem(plan.ContextType(*contextType), *content, plan.OperationUpdate).
			SetID(*id).
			SetOwners(owners...)

		staged[*id] = contextItem
		items[contextIdx] = contextItem.ToUnion()
	}

	return items, nil
}

func updateOutput(taskItems, contextItems []*plan.ItemUnion) string {
	parts := []string{}

	if len(taskItems) > 0 {
		parts = append(parts, "tasks with IDs "+strings.Join(itemIDs(taskItems), ", "))
	}

	if len(contextItems) > 0 {
		ctxMsg := "context items with IDs " + strings.Join(itemIDs(contextItems), ", ")

		var orphaned []string

		for _, item := range contextItems {
			if len(item.ContextItem.Owners) == 0 {
				orphaned = append(orphaned, item.ID())
			}
		}

		if len(orphaned) > 0 {
			ctxMsg += fmt.Sprintf(" (orphaned with no owners: %s)", strings.Join(orphaned, ", "))
		}

		parts = append(parts, ctxMsg)
	}

	return "Updated " + strings.Join(parts, "; ")
}

func itemIDs(items []*plan.ItemUnion) []string {
	ids := make([]string, len(items))

	for idx, item := range items {
		ids[idx] = item.ID()
	}

	return ids
}
