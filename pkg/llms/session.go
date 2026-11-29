package llms

import (
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/cneill/smoke/pkg/llmctx/modes"
	"github.com/cneill/smoke/pkg/tools"
)

type Usage struct {
	TotalInputTokens           int64
	TotalOutputTokens          int64
	CurrentContextWindowTokens int64
}

type Session struct {
	Name            string       `json:"name"`
	CreatedAt       time.Time    `json:"created_at"`
	SystemMessage   string       `json:"system_message"`
	SystemAsMessage bool         `json:"system_as_message"` // Should we add the system message to the Messages slice?
	Messages        []*Message   `json:"messages"`
	messageMutex    sync.RWMutex `json:"-"`

	Tools  *tools.Manager `json:"-"`
	Config *Config        `json:"-"`

	usageMutex                 sync.RWMutex `json:"-"`
	InputTokens                int64        `json:"input_tokens"`
	OutputTokens               int64        `json:"output_tokens"`
	CurrentContextWindowTokens int64        `json:"current_context_window_tokens"`

	modeMutex sync.RWMutex `json:"-"`
	mode      modes.Mode   `json:"-"`
}

type SessionOpts struct {
	Name            string
	SystemMessage   string
	SystemAsMessage bool
	Tools           *tools.Manager
	Mode            modes.Mode
	Config          *Config
}

func (s *SessionOpts) OK() error {
	switch {
	case s.Name == "":
		return fmt.Errorf("missing session name")
	case s.SystemMessage == "":
		return fmt.Errorf("missing system message")
	case s.Tools == nil:
		return fmt.Errorf("missing tools manager")
	case s.Config == nil:
		return fmt.Errorf("missing LLM config")
	case s.Mode == "":
		return fmt.Errorf("missing mode")
	}

	return nil
}

// NewSession returns an initialized Session ready for messages.
func NewSession(opts *SessionOpts) (*Session, error) {
	if err := opts.OK(); err != nil {
		return nil, fmt.Errorf("session options error: %w", err)
	}

	session := &Session{
		Name:            opts.Name,
		SystemMessage:   opts.SystemMessage,
		SystemAsMessage: opts.SystemAsMessage,
		Messages:        []*Message{},
		Tools:           opts.Tools,
		Config:          opts.Config,

		CreatedAt: time.Now(),

		messageMutex: sync.RWMutex{},
		usageMutex:   sync.RWMutex{},
		modeMutex:    sync.RWMutex{},

		mode: opts.Mode,
	}

	if err := session.SetSystemMessage(opts.SystemMessage); err != nil {
		return nil, fmt.Errorf("failed to set system message: %w", err)
	}

	return session, nil
}

// SetSystemMessage sets the Session's system message, modifying the existing Message if necessary.
func (s *Session) SetSystemMessage(system string) error {
	s.SystemMessage = system

	// If we have an existing system message in the message log, replace it
	existingSystemMessage := false

	s.messageMutex.Lock()

	for messageIdx, message := range s.Messages {
		if message.Role == RoleSystem {
			existingSystemMessage = true
			newMessage := message.Update(WithTextContent(system))
			newMessage.Added = time.Now()
			s.Messages[messageIdx] = newMessage

			break
		}
	}

	s.messageMutex.Unlock()

	// If we don't already have one, and if we need to provide one for this LLM provider, add it
	if s.SystemAsMessage && !existingSystemMessage {
		systemMsg := SimpleMessage(RoleSystem, s.SystemMessage)
		if err := s.AddMessage(systemMsg); err != nil {
			return fmt.Errorf("failed to add system message: %w", err)
		}
	}

	return nil
}

// AddMessage adds an existing Message to the Session as-is.
func (s *Session) AddMessage(msg *Message) error {
	if err := msg.OK(); err != nil {
		return fmt.Errorf("failed to add message to session: %w", err)
	}

	s.messageMutex.Lock()
	defer s.messageMutex.Unlock()

	s.Messages = append(s.Messages, msg)

	return nil
}

// LastByRole returns the most recent message from the specified Role, or nil if there are none.
func (s *Session) LastByRole(role Role) *Message {
	s.messageMutex.RLock()
	defer s.messageMutex.RUnlock()

	for _, msg := range slices.Backward(s.Messages) {
		if msg.Role == role {
			return msg
		}
	}

	return nil
}

// LastRunByRole returns the "run" of the most recent messages from the specified Role, or nil if there are none.
func (s *Session) LastRunByRole(role Role) []*Message {
	s.messageMutex.RLock()
	defer s.messageMutex.RUnlock()

	results := make([]*Message, 0, len(s.Messages))

	for _, msg := range slices.Backward(s.Messages) {
		if len(results) > 0 && msg.Role != role {
			break
		}

		if msg.Role == role {
			results = append(results, msg)
		}
	}

	slices.Reverse(results)

	return results
}

func (s *Session) Last() *Message {
	if len(s.Messages) == 0 {
		return nil
	}

	s.messageMutex.RLock()
	defer s.messageMutex.RUnlock()

	return s.Messages[len(s.Messages)-1]
}

// UpdateUsage should be called with the total input/output token usage from the latest response.
func (s *Session) UpdateUsage(inputTokens, outputTokens int64) {
	s.usageMutex.Lock()
	defer s.usageMutex.Unlock()

	s.InputTokens += inputTokens
	s.OutputTokens += outputTokens
	s.CurrentContextWindowTokens = inputTokens + outputTokens
}

func (s *Session) GetUsage() Usage {
	s.usageMutex.RLock()
	defer s.usageMutex.RUnlock()

	return Usage{
		TotalInputTokens:           s.InputTokens,
		TotalOutputTokens:          s.OutputTokens,
		CurrentContextWindowTokens: s.CurrentContextWindowTokens,
	}
}

type MessageCount struct {
	UserMessages      int
	AssistantMessages int
	ToolCallMessages  int
}

func (s *Session) MessageCount() MessageCount {
	s.messageMutex.RLock()
	defer s.messageMutex.RUnlock()

	result := MessageCount{}

	for _, msg := range s.Messages {
		switch msg.Role { //nolint:exhaustive
		case RoleAssistant:
			result.AssistantMessages++
		case RoleTool:
			result.ToolCallMessages++
		case RoleUser:
			result.UserMessages++
		}
	}

	return result
}

// ReplaceMessages searches the Session's messages for messages with the same IDs as those in 'searches' and keeps up
// with the last index, adding the messages from 'replacements' after that index. This assumes that the messages in
// 'searches' are in the same order as they would appear in the Session.
func (s *Session) ReplaceMessages(searches, replacements []*Message) {
	s.messageMutex.Lock()
	defer s.messageMutex.Unlock()

	newMessages := make([]*Message, 0, len(s.Messages))
	lastIndex := len(s.Messages)

	for _, msg := range s.Messages {
		found := false

		for _, search := range searches {
			if msg.ID == search.ID {
				found = true
				lastIndex = len(newMessages) - 1

				break
			}
		}

		if !found {
			newMessages = append(newMessages, msg)
		}
	}

	if lastIndex >= len(s.Messages)-1 {
		newMessages = append(newMessages, replacements...)
	} else {
		tempMessages := append([]*Message{}, newMessages[:lastIndex+1]...)
		tempMessages = append(tempMessages, replacements...)
		tempMessages = append(tempMessages, newMessages[lastIndex+1:]...)
		newMessages = tempMessages
	}

	s.Messages = newMessages
}

func (s *Session) SetMode(mode modes.Mode) {
	s.modeMutex.Lock()
	defer s.modeMutex.Unlock()

	s.mode = mode
}

func (s *Session) GetMode() modes.Mode {
	s.modeMutex.RLock()
	defer s.modeMutex.RUnlock()

	return s.mode
}

func (s *Session) Teardown() error {
	if s.Tools != nil {
		if err := s.Tools.Teardown(); err != nil {
			return fmt.Errorf("session %q teardown failed: %w", s.Name, err)
		}
	}

	return nil
}
