package planpicker

import (
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/mattn/go-runewidth"

	"github.com/cneill/smoke/pkg/plan"
)

type Message interface {
	isPlanPickerMessage()
}

type messageType struct{}

func (m messageType) isPlanPickerMessage() {}

type SelectedMessage struct {
	messageType

	Plan plan.Metadata
}

type CanceledMessage struct {
	messageType
}

type scrollTickMsg struct {
	id int
}

type Model struct {
	plans        []plan.Metadata
	selected     int
	width        int
	height       int
	styles       Styles
	scrollTickID int
	scrollOffset int
	scrollPause  int
}

func New(plans []plan.Metadata, width, height int) *Model {
	return &Model{
		plans:       plans,
		width:       width,
		height:      height,
		styles:      InitStyles(),
		scrollPause: scrollPauseTicks,
	}
}

func (m *Model) Init() tea.Cmd {
	return m.startScrollCmd()
}

func (m *Model) Update(msg tea.Msg) (*Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = msg.Width
		m.height = msg.Height

		return m, m.resetScroll()
	case scrollTickMsg:
		return m, m.handleScrollTick(msg)
	case tea.KeyMsg:
		return m, m.handleKey(msg)
	}

	return m, nil
}

func (m *Model) View() string {
	var sb strings.Builder

	fmt.Fprintln(&sb, m.styles.Title.Render("Select a saved plan"))
	fmt.Fprintln(&sb, m.styles.Help.Render("Use ↑/↓ or j/k to move, Enter to resume, Esc to cancel."))
	fmt.Fprintln(&sb)

	if len(m.plans) == 0 {
		fmt.Fprintln(&sb, m.styles.Empty.Render("No saved plans for this project."))
		return m.styles.SizedContainer(m.width).Render(sb.String())
	}

	start, end := m.visiblePlanRange()
	for index := start; index < end; index++ {
		fmt.Fprintln(&sb, m.renderPlan(index))
	}

	if end-start < len(m.plans) {
		fmt.Fprintln(&sb)
		fmt.Fprintln(&sb, m.styles.Count.Render(fmt.Sprintf("Showing %d-%d of %d saved plans", start+1, end, len(m.plans))))
	}

	return m.styles.SizedContainer(m.width).Render(sb.String())
}

func (m *Model) handleKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c", "q":
		return func() tea.Msg { return CanceledMessage{} }
	case "enter":
		if len(m.plans) == 0 {
			return func() tea.Msg { return CanceledMessage{} }
		}

		selected := m.plans[m.selected]

		return func() tea.Msg { return SelectedMessage{Plan: selected} }
	case "up", "k":
		if m.selected > 0 {
			m.selected--

			return m.resetScroll()
		}
	case "down", "j":
		if m.selected < len(m.plans)-1 {
			m.selected++

			return m.resetScroll()
		}
	}

	return nil
}

const (
	// chromeLines is the number of lines used by everything except the plan list: container border (2) + container
	// padding (2) + title/help/blank (3) + blank/count footer (2) + trailing newline from the last Fprintln (1).
	chromeLines = 10
	// linesPerPlan is the maximum number of lines a single plan entry takes up (name + details, description, log path).
	linesPerPlan = 3

	cursorWidth        = 2
	subLineIndentWidth = 4

	scrollTickInterval = 120 * time.Millisecond
	scrollPauseTicks   = 12
)

func (m *Model) visiblePlanRange() (int, int) {
	limit := min(len(m.plans), max(1, (m.height-chromeLines)/linesPerPlan))
	start := max(0, m.selected-limit+1)

	return start, start + limit
}

func (m *Model) renderPlan(index int) string {
	selected := index == m.selected

	cursor := "  "
	if selected {
		cursor = m.styles.Cursor.Render("➜ ")
	}

	plan := m.plans[index]

	lines := []string{cursor + m.renderPlanTitle(plan, selected)}

	if plan.Name != "" && plan.Description != "" {
		descWidth := m.lineWidth(selected, subLineIndentWidth)

		var desc string
		if selected {
			desc = scrollSlice(plan.Description, m.scrollOffset, descWidth)
		} else {
			desc = truncateText(plan.Description, descWidth)
		}

		lines = append(lines, "  "+m.styles.DescriptionStyle(selected).Render("  "+desc))
	}

	if plan.LogPath != "" {
		logPath := truncateText(plan.LogPath, m.lineWidth(selected, subLineIndentWidth))
		lines = append(lines, "  "+m.styles.LogPathStyle(selected).Render("  "+logPath))
	}

	return m.styles.ItemStyle(selected).Render(strings.Join(lines, "\n"))
}

// renderPlanTitle renders the first line of a plan entry: the plan's name (or its display name if it has no name) and,
// for named plans, its ID, session, and time, truncated to fit on a single line.
func (m *Model) renderPlanTitle(plan plan.Metadata, selected bool) string {
	nameStyle := m.styles.PlanNameStyle(selected)
	maxWidth := m.lineWidth(selected, cursorWidth)

	if plan.Name == "" {
		return nameStyle.Render(truncateText(plan.DisplayName(), maxWidth))
	}

	details := " (" + plan.Details() + ")"
	if maxWidth <= 0 {
		return nameStyle.Render(plan.Name) + m.styles.LogPathStyle(selected).Render(details)
	}

	nameWidth := runewidth.StringWidth(plan.Name)
	if nameWidth >= maxWidth {
		return nameStyle.Render(truncateText(plan.Name, maxWidth))
	}

	remaining := maxWidth - nameWidth
	details = truncateText(details, remaining)

	return nameStyle.Render(plan.Name) + m.styles.LogPathStyle(selected).Render(details)
}

func (m *Model) lineWidth(selected bool, indent int) int {
	if m.width <= 0 {
		return 0
	}

	containerWidth := max(20, m.width-2)
	innerWidth := containerWidth - m.styles.Container.GetHorizontalPadding()
	itemFrame := m.styles.ItemStyle(selected).GetHorizontalFrameSize()

	return max(1, innerWidth-itemFrame-indent)
}

func (m *Model) resetScroll() tea.Cmd {
	m.scrollTickID++
	m.scrollOffset = 0
	m.scrollPause = scrollPauseTicks

	return m.startScrollCmd()
}

func (m *Model) startScrollCmd() tea.Cmd {
	if m.selectedDescriptionMaxOffset() <= 0 {
		return nil
	}

	id := m.scrollTickID

	return tea.Tick(scrollTickInterval, func(time.Time) tea.Msg {
		return scrollTickMsg{id: id}
	})
}

func (m *Model) handleScrollTick(msg scrollTickMsg) tea.Cmd {
	if msg.id != m.scrollTickID {
		return nil
	}

	maxOffset := m.selectedDescriptionMaxOffset()
	if maxOffset <= 0 {
		return nil
	}

	switch {
	case m.scrollPause > 0:
		m.scrollPause--
	case m.scrollOffset < maxOffset:
		m.scrollOffset++
		if m.scrollOffset == maxOffset {
			m.scrollPause = scrollPauseTicks
		}
	default:
		m.scrollOffset = 0
		m.scrollPause = scrollPauseTicks
	}

	return m.startScrollCmd()
}

func (m *Model) selectedDescriptionMaxOffset() int {
	if m.selected < 0 || m.selected >= len(m.plans) {
		return 0
	}

	plan := m.plans[m.selected]
	if plan.Name == "" || plan.Description == "" {
		return 0
	}

	return maxScrollOffset(plan.Description, m.lineWidth(true, subLineIndentWidth))
}

func truncateText(text string, maxWidth int) string {
	if maxWidth <= 0 || runewidth.StringWidth(text) <= maxWidth {
		return text
	}

	return runewidth.Truncate(text, maxWidth, "…")
}

func maxScrollOffset(text string, maxWidth int) int {
	if maxWidth <= 0 || runewidth.StringWidth(text) <= maxWidth {
		return 0
	}

	runes := []rune(text)
	suffixWidth := 0
	start := len(runes)

	for start > 0 {
		w := runewidth.RuneWidth(runes[start-1])
		if suffixWidth+w > maxWidth {
			break
		}

		suffixWidth += w
		start--
	}

	if start >= len(runes) {
		return len(runes) - 1
	}

	return start
}

func scrollSlice(text string, offset, maxWidth int) string {
	if maxWidth <= 0 || runewidth.StringWidth(text) <= maxWidth {
		return text
	}

	runes := []rune(text)
	offset = min(max(0, offset), maxScrollOffset(text, maxWidth))

	return runewidth.Truncate(string(runes[offset:]), maxWidth, "")
}
