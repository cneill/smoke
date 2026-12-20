package planadd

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

	ParamMetadata            = "metadata"
	ParamMetadataName        = "name"
	ParamMetadataDescription = "description"
)

type PlanAdd struct {
	ProjectPath string
	SessionName string
	PlanManager *plan.Manager
}

func New(projectPath, sessionName string) (tools.Tool, error) {
	return &PlanAdd{
		ProjectPath: projectPath,
		SessionName: sessionName,
	}, nil
}

func (p *PlanAdd) Name() string { return tools.NamePlanAdd }
func (p *PlanAdd) Description() string {
	examples := tools.CollectExamples(p.Examples()...)

	return "Add tasks/subtasks and/or context items to the plan, and/or set the plan's name and description via " +
		"`metadata`. Every plan must have a name: if the plan doesn't have one yet, include `metadata.name` in this " +
		"call. Use subtasks for work spanning multiple files/functions extensively; consolidate small related edits " +
		"into one task. Tasks are processed in order, so any ID referenced by `parent_id` or `dependencies` must " +
		"already exist or appear earlier in the same call. Task and context IDs share a single namespace (an ID may " +
		"be used only once across both item types); IDs must be non-empty, contain no whitespace, and appear at most " +
		"once per list." +
		examples
}

func (p *PlanAdd) SetPlanManager(manager *plan.Manager) { p.PlanManager = manager }

func (p *PlanAdd) Examples() tools.Examples {
	return tools.Examples{
		{
			Description: "Add a named plan, a parent task, two subtasks with a dependency, and a context item",
			Args: tools.Args{
				ParamMetadata: tools.Args{
					ParamMetadataName:        "Migrate Authentication to JWT Tokens",
					ParamMetadataDescription: "Replace session cookies with signed JWTs and update HTTP middleware.",
				},
				ParamTasks: []tools.Args{
					{
						ParamTasksID:      "auth_jwt",
						ParamTasksContent: "Migrate authentication from sessions to JWT tokens",
					},
					{
						ParamTasksID:       "jwt_codec",
						ParamTasksContent:  "Implement JWT signing and validation in pkg/auth",
						ParamTasksParentID: "auth_jwt",
					},
					{
						ParamTasksID:           "auth_middleware",
						ParamTasksContent:      "Update HTTP middleware to validate JWTs",
						ParamTasksParentID:     "auth_jwt",
						ParamTasksDependencies: []string{"jwt_codec"},
					},
				},
				ParamContext: []tools.Args{
					{
						ParamContextID:      "jwt_alg_constraint",
						ParamContextContent: "Reject the 'none' signature algorithm",
						ParamContextOwners:  []string{"jwt_codec"},
						ParamContextType:    plan.ContextTypeConstraint,
					},
				},
			},
		},
	}
}

func (p *PlanAdd) Params() tools.Params {
	return tools.Params{
		metadataParam(),
		tasksParam(),
		{
			Key:         ParamContext,
			Description: "Context items to associate with tasks.",
			Type:        tools.ParamTypeArray,
			Required:    false,
			ItemType:    tools.ParamTypeObject,
			NestedParams: tools.Params{
				{
					Key:         ParamContextID,
					Description: "Short, unique context ID (no whitespace; shared namespace with task IDs).",
					Type:        tools.ParamTypeString,
					Required:    true,
				},
				{
					Key:         ParamContextContent,
					Description: "Context details relevant to implementing the owned tasks.",
					Type:        tools.ParamTypeString,
					Required:    true,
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
					Required: true,
				},
				{
					Key:         ParamContextOwners,
					Description: "Task IDs this context applies to (at least one, no duplicates; must already exist or be in this call).",
					Type:        tools.ParamTypeArray,
					ItemType:    tools.ParamTypeString,
					Required:    true,
				},
			},
		},
	}
}

func metadataParam() tools.Param {
	return tools.Param{
		Key: ParamMetadata,
		Description: "Plan-level metadata for the plan as a whole (not for individual tasks). Omit to leave the " +
			"plan's name and description unchanged.",
		Type:     tools.ParamTypeObject,
		Required: false,
		NestedParams: tools.Params{
			{
				Key: ParamMetadataName,
				Description: fmt.Sprintf(
					"Short single-line plan name (max %d characters; inner whitespace is collapsed to single "+
						"spaces). Required if the plan has no name yet, and can't be cleared.",
					plan.MaxNameLength,
				),
				Type:     tools.ParamTypeString,
				Required: false,
			},
			{
				Key: ParamMetadataDescription,
				Description: fmt.Sprintf(
					"Optional single-line plan description (max %d characters; inner whitespace is collapsed to "+
						"single spaces). Pass \"\" to clear it.",
					plan.MaxDescriptionLength,
				),
				Type:     tools.ParamTypeString,
				Required: false,
			},
		},
	}
}

func tasksParam() tools.Param {
	return tools.Param{
		Key:         ParamTasks,
		Description: "Tasks to add.",
		Type:        tools.ParamTypeArray,
		Required:    false,
		ItemType:    tools.ParamTypeObject,
		NestedParams: tools.Params{
			{
				Key:         ParamTasksID,
				Description: "Short, unique task ID (no whitespace; shared namespace with context IDs).",
				Type:        tools.ParamTypeString,
				Required:    true,
			},
			{
				Key: ParamTasksContent,
				Description: "Concise task description with enough detail to implement even after a " +
					"conversation reset.",
				Type:     tools.ParamTypeString,
				Required: true,
			},
			{
				Key:         ParamTasksParentID,
				Description: "Parent task ID if this is a subtask.",
				Type:        tools.ParamTypeString,
				Required:    false,
			},
			{
				Key:         ParamTasksDependencies,
				Description: "IDs of tasks that must be completed before this task (no duplicates).",
				Type:        tools.ParamTypeArray,
				ItemType:    tools.ParamTypeString,
				Required:    false,
			},
		},
	}
}

func (p *PlanAdd) Run(_ context.Context, args tools.Args) (*tools.Output, error) {
	if p.PlanManager == nil {
		return nil, fmt.Errorf("plan manager not set")
	}

	metadataUpdate := metadataUpdateFromArgs(args)
	if err := p.PlanManager.ValidateMetadata(metadataUpdate); err != nil {
		return nil, fmt.Errorf("%w: plan metadata: %w", tools.ErrArguments, err)
	}

	var (
		taskItems    []*plan.ItemUnion
		contextItems []*plan.ItemUnion
	)

	if tasks := args.GetArgsObjectSlice(ParamTasks); tasks != nil {
		taskItems = p.buildTasks(tasks)
	}

	if context := args.GetArgsObjectSlice(ParamContext); context != nil {
		contextItems = p.buildContext(context)
	}

	allItems := make([]*plan.ItemUnion, 0, len(taskItems)+len(contextItems))
	allItems = append(allItems, taskItems...)
	allItems = append(allItems, contextItems...)

	if len(allItems) == 0 && metadataUpdate.IsZero() {
		return nil, fmt.Errorf("%w: nothing to add", tools.ErrArguments)
	}

	if len(allItems) > 0 {
		if err := p.PlanManager.ApplyItems(allItems); err != nil {
			return nil, err //nolint:wrapcheck
		}
	}

	if err := p.PlanManager.UpdateMetadata(metadataUpdate); err != nil {
		return nil, err //nolint:wrapcheck
	}

	output := &tools.Output{
		Text: addOutput(len(taskItems), len(contextItems), !metadataUpdate.IsZero()),
	}

	return output, nil
}

func (p *PlanAdd) buildTasks(tasks []tools.Args) []*plan.ItemUnion {
	items := make([]*plan.ItemUnion, len(tasks))

	for taskIdx, rawTask := range tasks {
		slog.Debug("Task details", "num", taskIdx, "task", rawTask)
		id := rawTask.GetString(ParamTasksID)
		content := rawTask.GetString(ParamTasksContent)
		parentID := rawTask.GetString(ParamTasksParentID)
		dependencies := rawTask.GetStringSlice(ParamTasksDependencies)

		task := plan.NewTaskItem(*id, *content, plan.OperationAdd)

		if parentID != nil {
			task = task.SetParent(*parentID)
		}

		if dependencies != nil {
			task = task.SetDependencies(dependencies...)
		}

		items[taskIdx] = task.ToUnion()
	}

	return items
}

func (p *PlanAdd) buildContext(context []tools.Args) []*plan.ItemUnion {
	items := make([]*plan.ItemUnion, len(context))

	for contextIdx, rawContext := range context {
		slog.Debug("Context details", "num", contextIdx, "context", rawContext)
		rawContextType := rawContext.GetString(ParamContextType)
		content := rawContext.GetString(ParamContextContent)
		id := rawContext.GetString(ParamContextID)
		owners := rawContext.GetStringSlice(ParamContextOwners)

		contextItem := plan.NewContextItem(plan.ContextType(*rawContextType), *content, plan.OperationAdd).
			SetOwners(owners...).
			SetID(*id)

		items[contextIdx] = contextItem.ToUnion()
	}

	return items
}

func metadataUpdateFromArgs(args tools.Args) plan.MetadataUpdate {
	metadataArgs := args.GetArgsObject(ParamMetadata)
	if metadataArgs == nil {
		return plan.MetadataUpdate{}
	}

	return plan.MetadataUpdate{
		Name:        metadataArgs.GetString(ParamMetadataName),
		Description: metadataArgs.GetString(ParamMetadataDescription),
	}
}

func addOutput(taskCount, contextCount int, metadataChanged bool) string {
	parts := []string{}

	if taskCount > 0 || contextCount > 0 {
		parts = append(parts, fmt.Sprintf("Added %d tasks and %d context items", taskCount, contextCount))
	}

	if metadataChanged {
		parts = append(parts, "Updated plan metadata")
	}

	return strings.Join(parts, "; ")
}
