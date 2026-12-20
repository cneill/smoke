package plancompletion

import (
	"context"
	"fmt"
	"strings"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/tools"
	"github.com/cneill/smoke/pkg/utils"
)

const (
	ParamTaskIDs = "task_ids"
	ParamContent = "content"
	ParamStatus  = "status"
)

type PlanCompletion struct {
	ProjectPath string
	SessionName string
	PlanManager *plan.Manager
}

func New(projectPath, sessionName string) (tools.Tool, error) {
	return &PlanCompletion{
		ProjectPath: projectPath,
		SessionName: sessionName,
	}, nil
}

func (p *PlanCompletion) Name() string { return tools.NamePlanCompletion }
func (p *PlanCompletion) Description() string {
	examples := tools.CollectExamples(p.Examples()...)

	return "Record completion status and a brief note for one or more task IDs. Does not cascade between parents " +
		"and subtasks—list every task ID to update. Calling this again on a previously failed or partial task " +
		"updates its status." + examples
}

func (p *PlanCompletion) SetPlanManager(manager *plan.Manager) { p.PlanManager = manager }

func (p *PlanCompletion) Examples() tools.Examples {
	return tools.Examples{
		{
			Description: "Complete a parent task and its subtasks",
			Args: tools.Args{
				ParamTaskIDs: []string{"auth_jwt", "jwt_codec", "auth_middleware"},
				ParamContent: "Implemented JWT signing/validation and middleware; unit tests pass.",
				ParamStatus:  string(plan.CompletionStatusSuccess),
			},
		},
		{
			Description: "Mark an out-of-scope or superseded task as obsolete",
			Args: tools.Args{
				ParamTaskIDs: []string{"legacy_session_cleanup"},
				ParamContent: "Out of scope per user feedback.",
				ParamStatus:  string(plan.CompletionStatusObsolete),
			},
		},
	}
}

func (p *PlanCompletion) Params() tools.Params {
	return tools.Params{
		{
			Key:         ParamTaskIDs,
			Description: "Task IDs to mark with this status (must list parents and subtasks explicitly; no duplicates).",
			Type:        tools.ParamTypeArray,
			ItemType:    tools.ParamTypeString,
			Required:    true,
		},
		{
			Key:         ParamContent,
			Description: "Brief note explaining the outcome or what remains (required even for an obsolete task).",
			Type:        tools.ParamTypeString,
			Required:    true,
		},
		{
			Key: ParamStatus,
			Description: fmt.Sprintf(
				"Completion status. %q (default): finished. %q: blocked/cannot complete with available info (stays "+
					"pending). %q: partially done; explain what remains (stays pending). %q: no longer needed "+
					"(removed, out of scope, or superseded by a replan); counts as completed.",
				plan.CompletionStatusSuccess, plan.CompletionStatusFailed,
				plan.CompletionStatusPartial, plan.CompletionStatusObsolete,
			),
			Type:     tools.ParamTypeString,
			Required: false,
			EnumStringValues: utils.ToStrings(
				plan.CompletionStatusSuccess, plan.CompletionStatusFailed, plan.CompletionStatusPartial,
				plan.CompletionStatusObsolete,
			),
		},
	}
}

func (p *PlanCompletion) Run(_ context.Context, args tools.Args) (*tools.Output, error) {
	if p.PlanManager == nil {
		return nil, fmt.Errorf("plan manager not set")
	}

	taskIDs := args.GetStringSlice(ParamTaskIDs)
	if taskIDs == nil {
		return nil, fmt.Errorf("%w: no task IDs provided", tools.ErrArguments)
	}

	content := args.GetString(ParamContent)

	status := plan.CompletionStatusSuccess

	if statusStr := args.GetString(ParamStatus); statusStr != nil {
		status = plan.CompletionStatus(*statusStr)
	}

	// Validate that all provided IDs correspond to existing tasks
	for _, taskID := range taskIDs {
		item := p.PlanManager.GetItemByID(taskID)

		switch {
		case item == nil:
			return nil, fmt.Errorf("%w: ID %q does not exist", tools.ErrArguments, taskID)
		case item.Type() != plan.ItemTypeTask:
			return nil, fmt.Errorf(
				"%w: ID %q is a %s item, not a %s item", tools.ErrArguments, taskID, item.Type(), plan.ItemTypeTask,
			)
		}
	}

	completionItem := plan.NewCompletionItem(*content, taskIDs...).
		SetStatus(status)

	item := &plan.ItemUnion{CompletionItem: completionItem}
	if err := p.PlanManager.HandleItem(item); err != nil {
		return nil, err //nolint:wrapcheck
	}

	output := &tools.Output{
		Text: fmt.Sprintf(
			"Marked the following tasks as %s: %s", completionStatusLabel(status), strings.Join(taskIDs, ", "),
		),
	}

	return output, nil
}

func completionStatusLabel(status plan.CompletionStatus) string {
	switch status {
	case plan.CompletionStatusSuccess:
		return "completed"
	case plan.CompletionStatusFailed:
		return "failed"
	case plan.CompletionStatusPartial:
		return "partially completed"
	case plan.CompletionStatusObsolete:
		return "obsolete"
	case plan.CompletionStatusUnknown:
		return string(status)
	}

	return string(status)
}
