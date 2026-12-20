package planread

import (
	"context"
	"fmt"
	"strings"

	"github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/tools"
)

const (
	ParamPending   = "pending"
	ParamCompleted = "completed"
)

type PlanRead struct {
	ProjectPath string
	SessionName string
	PlanManager *plan.Manager
}

func New(projectPath, sessionName string) (tools.Tool, error) {
	return &PlanRead{
		ProjectPath: projectPath,
		SessionName: sessionName,
	}, nil
}

func (p *PlanRead) Name() string { return tools.NamePlanRead }
func (p *PlanRead) Description() string {
	examples := tools.CollectExamples(p.Examples()...)

	return "Read the current plan state: tasks, subtasks, dependencies, completion statuses/notes, and context. " +
		"Superseded completion attempts are listed in a separate section. " +
		"Defaults to pending items only when neither flag is provided." + examples
}

func (p *PlanRead) SetPlanManager(manager *plan.Manager) { p.PlanManager = manager }

func (p *PlanRead) Examples() tools.Examples {
	return tools.Examples{
		{
			Description: "Read all pending and completed tasks in the current plan",
			Args: tools.Args{
				ParamPending:   true,
				ParamCompleted: true,
			},
		},
	}
}

func (p *PlanRead) Params() tools.Params {
	return tools.Params{
		{
			Key:         ParamPending,
			Description: "Include pending tasks (including failed/partial). Defaults to true if neither flag is set.",
			Type:        tools.ParamTypeBoolean,
		},
		{
			Key:         ParamCompleted,
			Description: "Include completed tasks (success and obsolete).",
			Type:        tools.ParamTypeBoolean,
		},
	}
}

func (p *PlanRead) Run(_ context.Context, args tools.Args) (*tools.Output, error) { //nolint:cyclop
	if p.PlanManager == nil {
		return nil, fmt.Errorf("plan manager not set")
	}

	pendingRaw := args.GetBool(ParamPending)
	completedRaw := args.GetBool(ParamCompleted)

	var pending, completed bool

	if pendingRaw == nil && completedRaw == nil {
		pending = true
	} else {
		if pendingRaw != nil {
			pending = *pendingRaw
		}

		if completedRaw != nil {
			completed = *completedRaw
		}
	}

	if !pending && !completed {
		return nil, fmt.Errorf("%w: must set at least one of %q / %q to true", tools.ErrArguments, ParamPending, ParamCompleted)
	}

	content := p.PlanManager.Render(plan.RenderOpts{
		Pending:   pending,
		Completed: completed,
	})
	if content == "" {
		switch {
		case pending && !completed:
			content = "No pending plan items."
		case completed && !pending:
			content = "No completed plan items."
		case completed && pending:
			content = "No existing plan items."
		}
	}

	if header := planHeader(p.PlanManager.Metadata()); header != "" {
		content = header + "\n\n" + content
	}

	output := &tools.Output{
		Text: content,
	}

	return output, nil
}

// planHeader renders the plan's name and description as Markdown, or an empty string when the plan has neither.
func planHeader(metadata plan.Metadata) string {
	sections := []string{}

	if metadata.Name != "" {
		sections = append(sections, "# "+metadata.Name)
	}

	if metadata.Description != "" {
		sections = append(sections, metadata.Description)
	}

	return strings.Join(sections, "\n\n")
}
