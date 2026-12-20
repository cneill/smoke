// Package ui contains a Bubbletea model that wraps other models like [history.Model] and [input.Model], as well as the
// [*smoke.Smoke] struct that contains and modifies application state. It is the main model for the application,
// executed as part of the main() function.
package ui

import (
	"context"
	"fmt"
	"log/slog"
	"math"
	"os"
	"os/exec"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/cneill/smoke/internal/uimsg"
	"github.com/cneill/smoke/pkg/ask"
	"github.com/cneill/smoke/pkg/commands"
	"github.com/cneill/smoke/pkg/commands/handlers/edit"
	"github.com/cneill/smoke/pkg/commands/handlers/mode"
	"github.com/cneill/smoke/pkg/commands/handlers/plan"
	"github.com/cneill/smoke/pkg/commands/handlers/rank"
	"github.com/cneill/smoke/pkg/commands/handlers/summarize"
	"github.com/cneill/smoke/pkg/llms"
	"github.com/cneill/smoke/pkg/models/banner"
	"github.com/cneill/smoke/pkg/models/history"
	"github.com/cneill/smoke/pkg/models/input"
	"github.com/cneill/smoke/pkg/models/planpicker"
	planPkg "github.com/cneill/smoke/pkg/plan"
	"github.com/cneill/smoke/pkg/smoke"
	"golang.org/x/term"
)

const gap = "\n"

type Opts struct {
	Smoke *smoke.Smoke
}

func (o *Opts) OK() error {
	if o.Smoke == nil {
		return fmt.Errorf("missing smoke")
	}

	return nil
}

type Model struct {
	smoke *smoke.Smoke

	banner     *banner.Model
	history    *history.Model
	input      *input.Model
	planPicker *planpicker.Model
}

func New(opts *Opts) (*Model, error) {
	if err := opts.OK(); err != nil {
		return nil, fmt.Errorf("options error: %w", err)
	}

	var (
		width  = 200
		height = 50
		err    error
	)

	if fd := os.Stdout.Fd(); fd > math.MaxInt {
		slog.Warn("terminal stdout file descriptor larger than math.MaxInt; giving dummy width/height values")
	} else {
		width, height, err = term.GetSize(int(fd))
		if err != nil {
			return nil, fmt.Errorf("failed to get terminal size: %w", err)
		}
	}

	bannerModel := banner.New()

	historyOpts := &history.Opts{
		Width:       width,
		Height:      height - 2,
		InitContent: bannerModel.View(),
	}

	historyModel, err := history.New(historyOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to set up history view: %w", err)
	}

	inputOpts := &input.Opts{
		Width:            width,
		Height:           2,
		MaxHeight:        5,
		PlaceholderText:  "Enter your message...",
		CommandCompleter: opts.Smoke.CommandCompleter(),
		SkillCompleter:   opts.Smoke.SkillCompleter(),
		PathCompleter:    opts.Smoke.PathCompleter(),
		ModelInfo:        opts.Smoke.GetLLMConfig().ModelInfo,
	}

	inputModel, err := input.New(inputOpts)
	if err != nil {
		return nil, fmt.Errorf("failed to set up input view: %w", err)
	}

	model := &Model{
		smoke: opts.Smoke,

		banner:  bannerModel,
		history: historyModel,
		input:   inputModel,
	}

	return model, nil
}

func (m *Model) Init() tea.Cmd {
	cmds := tea.Batch(m.history.Init(), m.input.Init())
	return cmds
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) { //nolint:cyclop
	if m.planPicker != nil {
		if _, ok := msg.(planpicker.Message); !ok {
			picker, cmd := m.planPicker.Update(msg)
			m.planPicker = picker

			return m, cmd
		}
	}

	cmds := []tea.Cmd{}

	inputModel, inputCmd := m.input.Update(msg)
	m.input = inputModel

	if inputCmd != nil {
		cmds = append(cmds, inputCmd)
	}

	// don't send key messages to history unless the input is unfocused or waiting
	if _, ok := msg.(tea.KeyMsg); !ok || ok && (!m.input.Focused() || m.input.Waiting()) {
		historyModel, historyCmd := m.history.Update(msg)
		m.history = historyModel

		if historyCmd != nil {
			cmds = append(cmds, historyCmd)
		}
	}

	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		layoutHeight := m.input.LayoutHeight()
		m.history.Resize(msg.Width, msg.Height-(layoutHeight+1)) // +1 for the border/statusline
		m.input.Resize(msg.Width, layoutHeight)
	case tea.KeyMsg:
		switch msg.Type { //nolint:exhaustive,gocritic
		case tea.KeyCtrlC:
			return m, tea.Quit
		}
	case input.Message:
		cmds = append(cmds, m.handleInputMessage(msg))
	case commands.Message:
		cmds = append(cmds, m.handleCommandMessage(msg))
	case planpicker.Message:
		cmds = append(cmds, m.handlePlanPickerMessage(msg))
	case smoke.Message:
		cmds = append(cmds, m.handleSmokeMessage(msg))
	case ask.Message:
		cmds = append(cmds, m.handleAskMessage(msg))
	case *uimsg.Error:
		slog.Error("got raw error in ui event loop", "err", msg.Err)
		cmds = append(cmds, updateHistory(msg))
	}

	return m, tea.Batch(cmds...)
}

func (m *Model) View() string {
	if m.planPicker != nil {
		return m.planPicker.View()
	}

	return fmt.Sprintf("%s%s%s", m.history.View(), gap, m.input.View())
}

// Banner prints the banner model's content, for use on exit.
func (m *Model) Banner() string {
	return m.banner.View()
}

// HistoryContent returns the full rendered message history without the banner, for terminal scrollback on exit.
func (m *Model) HistoryContent() string {
	return m.history.Content()
}

// Handle messages coming from the input bubbletea model.
func (m *Model) handleInputMessage(msg input.Message) tea.Cmd {
	cmds := []tea.Cmd{}

	switch msg := msg.(type) {
	case input.ResizeMessage:
		layoutHeight := m.input.LayoutHeight()
		delta := layoutHeight - m.input.GetHeight() // growth/shrink of full input chrome
		width := m.history.GetWidth()
		m.history.Resize(width, m.history.GetHeight()-delta)
		m.input.Resize(width, layoutHeight)

	case input.ShiftModeMessage:
		if err := m.smoke.ShiftMode(); err != nil {
			return updateHistory(err)
		}

	case input.UserMessage:
		llmMessage := llms.SimpleMessage(llms.RoleUser, msg.Content)
		// Applied synchronously so it can't land after (and wipe) the first reasoning deltas of the conversation.
		cmds = append(cmds, m.conversationToHistory(llmMessage))
		cmds = append(cmds, m.input.SetWaiting(true))

		cmd, err := m.smoke.HandleUserMessage(llmMessage)
		if err != nil {
			return updateHistory(err)
		}

		cmds = append(cmds, cmd)

	case input.CancelUserMessage:
		m.smoke.CancelUserMessage(msg.Err)
	}

	return tea.Batch(cmds...)
}

// Handle messages coming from the main Smoke controller.
func (m *Model) handleSmokeMessage(msg smoke.Message) tea.Cmd {
	cmds := []tea.Cmd{}

	switch msg := msg.(type) {
	case smoke.AssistantResponseMessage:
		cmds = append(cmds, m.handleAssistantResponse(msg))
	case smoke.AssistantUpdatedStreamMessage:
		cmds = append(cmds, m.conversationToHistory(msg.Message))
	case smoke.AssistantReasoningDeltaMessage:
		cmds = append(cmds, m.applyHistory(history.ReasoningUpdate{
			LLMInfo: msg.LLMInfo,
			Delta:   msg.Text,
		}))
	case smoke.ToolCallResponseMessage:
		cmds = append(cmds, m.handleToolCallResponse(msg))
	case smoke.UsageUpdateMessage, smoke.ModeMessage:
		newInput, cmd := m.input.Update(msg)
		m.input = newInput

		cmds = append(cmds, cmd)
	case smoke.AssistantTurnEndedMessage:
		cmds = append(cmds, m.applyHistory(history.ReasoningClear{}))
	}

	return tea.Batch(cmds...)
}

// Handle messages from the ask manager. These are part of an in-flight tool call, so history updates are applied
// synchronously to keep them ordered relative to the conversation messages that follow once the ask is resolved.
func (m *Model) handleAskMessage(msg ask.Message) tea.Cmd {
	cmds := []tea.Cmd{}

	switch msg := msg.(type) {
	case ask.RequestMessage:
		cmds = append(cmds, m.input.SetWaiting(false))
		cmds = append(cmds, m.conversationToHistory(msg))

		m.input.BeginAsk()
	case ask.UserInputMessage:
		response, err := m.smoke.HandleAskUserInput(msg)
		if err != nil {
			cmds = append(cmds, m.conversationToHistory(err))
			break
		}

		m.input.ClearAsk()
		cmds = append(cmds, m.input.SetWaiting(true))
		cmds = append(cmds, m.conversationToHistory(response))
	case ask.UserCanceledMessage:
		if err := m.smoke.CancelAsk(); err != nil {
			cmds = append(cmds, m.conversationToHistory(err))
			break
		}

		m.input.ClearAsk()
		cmds = append(cmds, m.input.SetWaiting(true))
		cmds = append(cmds, m.conversationToHistory(msg))
	}

	return tea.Batch(cmds...)
}

func (m *Model) handleAssistantResponse(response smoke.AssistantResponseMessage) tea.Cmd {
	cmds := []tea.Cmd{
		m.input.SetWaiting(false),
	}

	if response.Err != nil {
		cmds = append(cmds, m.conversationToHistory(response.Err))
	} else {
		cmds = append(cmds, m.conversationToHistory(response.Message))
	}

	return tea.Batch(cmds...)
}

func (m *Model) handleToolCallResponse(response smoke.ToolCallResponseMessage) tea.Cmd {
	cmds := []tea.Cmd{}

	if response.Err != nil {
		cmds = append(cmds, m.conversationToHistory(response.Err))
	} else {
		for _, message := range response.Messages {
			cmds = append(cmds, m.conversationToHistory(message))
		}
	}

	return tea.Batch(cmds...)
}

// Handle messages from prompt command handlers.
func (m *Model) handleCommandMessage(msg commands.Message) tea.Cmd { //nolint:cyclop,funlen,gocognit
	cmds := []tea.Cmd{}

	switch msg := msg.(type) {
	// This is the message we receive from the input model to execute a prompt command.
	case commands.PromptMessage:
		cmd, err := m.smoke.HandleCommand(msg)
		if err != nil {
			cmds = append(cmds, updateHistory(err))
		} else if cmd != nil {
			cmds = append(cmds, cmd)
		}

	case commands.HistoryUpdateMessage:
		cmds = append(cmds, updateHistory(msg))

	case commands.SessionUpdateMessage:
		if err := m.smoke.SetSession(msg.Session); err != nil {
			cmds = append(cmds, updateHistory(fmt.Errorf("failed to update session: %w", err)))
			break
		}

		if msg.ResetSystemMessage {
			system, err := m.smoke.SystemPrompt(msg.Session.GetMode())
			if err != nil {
				cmds = append(cmds, updateHistory(fmt.Errorf("failed to refresh system promt: %w", err)))
				break
			}

			if err := msg.Session.SetSystemMessage(system); err != nil {
				cmds = append(cmds, updateHistory(fmt.Errorf("failed to reset system prompt: %w", err)))
				break
			}
		}

		if msg.ResetPlan {
			if err := m.smoke.StartNewPlan(); err != nil {
				cmds = append(cmds, updateHistory(fmt.Errorf("failed to start fresh plan: %w", err)))
				break
			}
		}

		cmds = append(cmds, updateHistory(msg))

		if msg.ResetHistory {
			newLog := make([]any, len(msg.Session.Messages))

			for i, msg := range msg.Session.Messages {
				newLog[i] = msg
			}

			resetHistory := func() tea.Msg {
				return history.ContentRefresh{
					Log: newLog,
				}
			}

			cmds = append(cmds, resetHistory)
		}

	case mode.Message:
		if err := m.smoke.SetMode(msg.Mode); err != nil {
			cmds = append(cmds, updateHistory(err))
			break
		}

		cmds = append(cmds, updateHistory(msg))

	case edit.RequestMessage:
		slog.Debug("got request to open temp file in editor", "file_path", msg.Path, "description", msg.Description, "editor", msg.Editor)

		execCmd := exec.CommandContext(context.TODO(), msg.Editor, msg.Path) //nolint:gosec // Already sanitized
		teaCmd := tea.ExecProcess(execCmd, func(err error) tea.Msg {
			return edit.ResultMessage{
				RequestMessage: msg,
				Err:            err,
			}
		})

		cmds = append(cmds, teaCmd)

	case edit.ResultMessage:
		if msg.Err != nil {
			cmds = append(cmds, updateHistory(fmt.Errorf("edit failed: %w", msg.Err)))
		} else {
			msg := commands.HistoryUpdateMessage{
				PromptMessage: msg.PromptMessage,
				Message:       "Opened file " + msg.Path + " with " + msg.Editor,
			}

			cmds = append(cmds, updateHistory(msg))
		}

	case summarize.SessionSummarizeMessage:
		cmd, err := m.smoke.HandleSummarizeMessage(msg)
		if err != nil {
			cmds = append(cmds, updateHistory(err))
		} else {
			cmds = append(cmds, cmd)
		}

	case rank.RequestMessage:
		cmd, err := m.smoke.HandleRankRequestMessage(msg)
		if err != nil {
			cmds = append(cmds, updateHistory(err))
		} else {
			cmds = append(cmds, cmd)
		}

	case plan.Message:
		return m.handlePlanMessage(msg)
	}

	return tea.Batch(cmds...)
}

func (m *Model) handlePlanMessage(msg plan.Message) tea.Cmd {
	cmds := []tea.Cmd{}

	switch msg.Command {
	case plan.CommandCurrent:
		current := m.smoke.CurrentPlan()
		cmds = append(cmds, updateHistory(commands.HistoryUpdateMessage{
			PromptMessage: msg.PromptMessage,
			Content: &uimsg.HistoryContent{Blocks: []uimsg.HistoryBlock{
				{
					Type:   uimsg.HistoryBlockFields,
					Title:  "Plan metadata",
					Fields: planMetadataFields(current),
				},
				{
					Type:  uimsg.HistoryBlockMarkdown,
					Title: "Plan contents",
					Text: func() string {
						content := m.smoke.PlanManager().Render(planPkg.RenderOpts{
							Pending:   true,
							Completed: true,
						})
						if strings.TrimSpace(content) == "" {
							return "Plan is empty."
						}

						return content
					}(),
				},
			}},
		}))
	case plan.CommandNew:
		if err := m.smoke.StartNewPlan(); err != nil {
			cmds = append(cmds, updateHistory(err))
			break
		}

		cmds = append(cmds, updateHistory(commands.HistoryUpdateMessage{
			PromptMessage: msg.PromptMessage,
			Message:       "Started a fresh plan for this session. The plan log will be created on the first plan write.",
		}))
	case plan.CommandResume:
		plans, err := m.smoke.ListPlans()
		if err != nil {
			cmds = append(cmds, updateHistory(err))
			break
		}

		if len(plans) == 0 {
			cmds = append(cmds, updateHistory(commands.HistoryUpdateMessage{
				PromptMessage: msg.PromptMessage,
				Message:       "No saved plans for this project.",
			}))

			break
		}

		m.planPicker = planpicker.New(plans, m.history.GetWidth(), m.history.GetHeight()+m.input.GetHeight()+1)
		cmds = append(cmds, m.planPicker.Init())
	}

	return tea.Batch(cmds...)
}

func (m *Model) handlePlanPickerMessage(msg planpicker.Message) tea.Cmd {
	cmds := []tea.Cmd{}

	switch msg := msg.(type) {
	case planpicker.SelectedMessage:
		m.planPicker = nil

		metadata, err := m.smoke.ResumePlan(msg.Plan.PlanID)
		if err != nil {
			cmds = append(cmds, updateHistory(err))
			break
		}

		cmds = append(cmds, updateHistory(commands.HistoryUpdateMessage{
			PromptMessage: commands.PromptMessage{Command: "plan", Args: []string{"resume"}},
			Message:       resumedMessage(metadata),
		}))
	case planpicker.CanceledMessage:
		m.planPicker = nil

		cmds = append(cmds, updateHistory(commands.HistoryUpdateMessage{
			PromptMessage: commands.PromptMessage{Command: "plan", Args: []string{"resume"}},
			Message:       "Canceled plan resume.",
		}))
	}

	return tea.Batch(cmds...)
}

// planMetadataFields builds the /plan current metadata block, showing the plan's name and description when set.
func planMetadataFields(current planPkg.Metadata) []uimsg.HistoryField {
	fields := []uimsg.HistoryField{}

	if current.Name != "" {
		fields = append(fields, uimsg.NewField("Name", current.Name))
	}

	if current.Description != "" {
		fields = append(fields, uimsg.NewField("Description", current.Description))
	}

	return append(fields,
		uimsg.NewField("Plan ID", current.PlanID),
		uimsg.NewField("Session", current.SessionName),
		uimsg.NewField("Project", current.ProjectPath),
		uimsg.NewField("Log path", current.LogPath),
	)
}

// resumedMessage builds the history message shown after resuming a plan, including its name when it has one.
func resumedMessage(metadata planPkg.Metadata) string {
	if metadata.Name == "" {
		return "Resumed plan " + metadata.PlanID + "."
	}

	return fmt.Sprintf("Resumed plan %q (%s).", metadata.Name, metadata.PlanID)
}

// applyHistory synchronously updates the history model, for control / update messages where ordering matters.
func (m *Model) applyHistory(msg any) tea.Cmd {
	var cmd tea.Cmd

	m.history, cmd = m.history.Update(msg)

	return cmd
}

// conversationToHistory synchronously delivers content updates to history, for anything originating from (or
// immediately preceding) the conversation loop. Reasoning deltas are accumulated in history and reset by any
// ContentUpdate, so these must not be reordered relative to them.
func (m *Model) conversationToHistory(msg any) tea.Cmd {
	return m.applyHistory(newContentUpdate(msg))
}

// newContentUpdate wraps msg in a [history.ContentUpdate], converting regular errors to *uimsg.Error.
func newContentUpdate(msg any) history.ContentUpdate {
	if err, ok := msg.(error); ok {
		if _, ok := msg.(*uimsg.Error); !ok {
			msg = uimsg.ToError(err)
		}
	}

	return history.ContentUpdate{Message: msg}
}

// updateHistory takes any item and returns a tea.Cmd that will add it to the history viewport. This is used for
// asynchronous updates that originate in the UI, usually added to tea.Batch for handling.
func updateHistory(msg any) tea.Cmd {
	return uimsg.MsgToCmd(newContentUpdate(msg))
}
