package llms

type Event interface {
	isEvent() // expand later?
}

type EventTextDelta struct {
	ID      string
	BlockID string
	Text    string
}

func (e EventTextDelta) isEvent() {}

type EventTextCitation struct {
	ID       string
	BlockID  string
	Citation Citation
}

func (e EventTextCitation) isEvent() {}

type EventServerToolUpdate struct {
	ID   string
	Tool ServerToolBlock
}

func (e EventServerToolUpdate) isEvent() {}

type EventReasoningDelta struct {
	ID   string
	Text string
}

func (e EventReasoningDelta) isEvent() {}

type EventToolCallsRequested struct {
	Message *Message
}

func (e EventToolCallsRequested) isEvent() {}

type EventToolCallResults struct {
	Messages []*Message
}

func (e EventToolCallResults) isEvent() {}

type EventUsageUpdate struct {
	InputTokens  int64
	OutputTokens int64
}

func (e EventUsageUpdate) isEvent() {}

type EventFinalMessage struct {
	Message *Message
}

func (e EventFinalMessage) isEvent() {}

type EventError struct {
	Err error
}

func (e EventError) isEvent() {}

type EventDone struct{}

func (e EventDone) isEvent() {}
