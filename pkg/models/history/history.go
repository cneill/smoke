// Package history contains a Bubbletea model for holding onto LLM chat history and other items like errors, tool calls,
// prompt commands, etc.
package history

import (
	"fmt"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/cneill/smoke/pkg/llms"
)

type Opts struct {
	Width       int
	Height      int
	InitContent string
}

func (o *Opts) OK() error {
	switch {
	case o.Width <= 0:
		return fmt.Errorf("width must be >0")
	case o.Height <= 0:
		return fmt.Errorf("height must be >0")
	}

	return nil
}

type reasoningState struct {
	llmInfo *llms.LLMInfo
	builder strings.Builder
}

type Model struct {
	viewport viewport.Model
	renderer *Renderer

	initContent      string
	log              *Log
	cachedLogContent string

	reasoning        *reasoningState
	reasoningSpinner spinner.Model

	pendingG  bool
	lastGTime time.Time
}

func New(opts *Opts) (*Model, error) {
	if err := opts.OK(); err != nil {
		return nil, fmt.Errorf("options error: %w", err)
	}

	renderer, err := NewRenderer(opts.Width)
	if err != nil {
		return nil, err
	}

	reasoningSpinner := spinner.New()
	reasoningSpinner.Spinner = spinner.MiniDot

	model := &Model{
		viewport: getViewport(opts),
		renderer: renderer,

		initContent:      opts.InitContent,
		log:              NewLog(),
		reasoningSpinner: reasoningSpinner,
	}

	return model, nil
}

func getViewport(opts *Opts) viewport.Model {
	newViewport := viewport.New(opts.Width, opts.Height)
	newViewport.SetContent(opts.InitContent)

	keyMap := viewport.DefaultKeyMap()
	keyMap.PageUp = key.NewBinding(
		key.WithKeys("pgup", "ctrl+b"),
		key.WithHelp("pgup/ctrl+b", "page up"),
	)
	keyMap.PageDown = key.NewBinding(
		key.WithKeys("pgdown", "ctrl+f"),
		key.WithHelp("pgdown/ctrl+f", "page down"),
	)

	newViewport.KeyMap = keyMap

	return newViewport
}

func (m *Model) Init() tea.Cmd {
	return nil
}

func (m *Model) Update(msg tea.Msg) (*Model, tea.Cmd) {
	wasAtBottom := m.viewport.AtBottom()

	switch msg := msg.(type) {
	case ContentUpdate:
		m.reasoning = nil
		m.log.AddMessage(msg.Message)
		m.cachedLogContent = m.renderLogContent()
		m.refreshViewportContent(wasAtBottom)
	case ContentRefresh:
		m.reasoning = nil
		m.log.RefreshLog(msg.Log)
		m.cachedLogContent = m.renderLogContent()
		m.refreshViewportContent(wasAtBottom)
	case ReasoningUpdate:
		return m, m.handleReasoningUpdate(msg, wasAtBottom)
	case ReasoningClear:
		if m.reasoning != nil {
			m.reasoning = nil
			m.refreshViewportContent(wasAtBottom)
		}
	case spinner.TickMsg:
		return m, m.handleSpinnerTick(msg, wasAtBottom)
	case tea.KeyMsg:
		return m, m.handleKeyMsg(msg)

	default:
		var cmd tea.Cmd

		m.viewport, cmd = m.viewport.Update(msg)

		return m, cmd
	}

	return m, nil
}

func (m *Model) View() string {
	return m.viewport.View()
}

// Content returns the full rendered history log, not just the portion visible in the viewport.
// Initial viewport content and ephemeral reasoning summaries are excluded, even when the log is empty.
func (m *Model) Content() string {
	return m.cachedLogContent
}

func (m *Model) Resize(width, height int) {
	wasAtBottom := m.viewport.AtBottom()
	widthChanged := width != m.viewport.Width

	m.viewport.Width, m.viewport.Height = width, height

	// TODO: This may or may not be the right move here - more efficient, but seems to result in long lines getting
	// chopped even when resizing the width...
	if widthChanged {
		m.renderer.Resize(width)
		m.cachedLogContent = m.renderLogContent()
	}

	m.refreshViewportContent(wasAtBottom)
}

func (m *Model) GetWidth() int {
	return m.viewport.Width
}

func (m *Model) GetHeight() int {
	return m.viewport.Height
}

func (m *Model) handleReasoningUpdate(msg ReasoningUpdate, wasAtBottom bool) tea.Cmd {
	wasInactive := m.reasoning == nil

	if wasInactive && strings.TrimSpace(msg.Delta) == "" {
		return nil
	}

	if wasInactive {
		m.reasoning = &reasoningState{llmInfo: msg.LLMInfo}
	}

	m.reasoning.builder.WriteString(msg.Delta)
	m.refreshViewportContent(wasAtBottom)

	if wasInactive {
		return m.reasoningSpinner.Tick
	}

	return nil
}

func (m *Model) handleSpinnerTick(msg spinner.TickMsg, wasAtBottom bool) tea.Cmd {
	if m.reasoning == nil {
		return nil
	}

	var cmd tea.Cmd

	m.reasoningSpinner, cmd = m.reasoningSpinner.Update(msg)
	m.refreshViewportContent(wasAtBottom)

	return cmd
}

func (m *Model) handleKeyMsg(msg tea.KeyMsg) tea.Cmd {
	var cmd tea.Cmd

	// Handle VIM-like scrolling commands
	switch msg.String() {
	case "G":
		m.viewport.GotoBottom()
		m.pendingG = false
	case "g":
		if m.pendingG && time.Since(m.lastGTime) <= time.Second {
			m.viewport.GotoTop()
			m.pendingG = false
		} else {
			m.lastGTime = time.Now()
			m.pendingG = true
		}
	default:
		m.pendingG = false
		m.viewport, cmd = m.viewport.Update(msg)
	}

	return cmd
}

func (m *Model) refreshViewportContent(wasAtBottom bool) {
	var content string

	switch {
	case m.reasoning != nil:
		content = m.cachedLogContent + m.renderReasoningBubble() + "\n"
	case strings.TrimSpace(m.cachedLogContent) != "":
		content = m.cachedLogContent
	default:
		content = m.initContent
	}

	m.viewport.SetContent(content)

	if wasAtBottom {
		m.viewport.GotoBottom()
	}
}

func (m *Model) renderReasoningBubble() string {
	if m.reasoning == nil {
		return ""
	}

	bubble := BubbleForReasoning(m.reasoning.llmInfo, m.reasoning.builder.String(), m.reasoningSpinner.View(), m.renderer.Styles())
	if bubble.IsEmpty() {
		return ""
	}

	return m.renderer.RenderBubble(bubble)
}

func (m *Model) renderLogContent() string {
	builder := &strings.Builder{}
	styles := m.renderer.Styles()

	for _, item := range m.log.Messages() {
		bubble := BubbleForHistoryItem(item, styles)
		// Currently used for epmty Assistant messages
		// TODO: make this less convoluted
		if bubble.IsEmpty() {
			continue
		}

		fmt.Fprint(builder, m.renderer.RenderBubble(bubble))
		builder.WriteRune('\n')
	}

	return builder.String()
}
