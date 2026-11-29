package ops

import (
	"errors"
	"strings"

	"github.com/janpuc/agent/internal/requests"
)

// Ask is one request to the owner of another project. Who asks is the Caller.
type Ask struct {
	Target string `json:"target"`
	Text   string `json:"text"`
}

// Reply answers a request in the inbox of the project that received it. NeedsJan marks an answer
// that cannot complete without the operator.
type Reply struct {
	Project  string `json:"project"`
	Request  string `json:"request"`
	Text     string `json:"text"`
	NeedsJan bool   `json:"needsJan"`
}

// Sent is a request or reply that is stored in its target's inbox, or delivered to the remote
// host that keeps it.
type Sent struct {
	ID        string `json:"id"`
	From      string `json:"from"`
	To        string `json:"to"`
	InReplyTo string `json:"inReplyTo,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
}

// Ask delivers one request from caller.
func (h Host) Ask(caller Caller, in Ask) (Sent, error) {
	if err := h.takesRequests(in.Target); err != nil {
		return Sent{}, err
	}
	item, err := requests.Ask(h.Registry, h.Home, h.Name, h.Root, in.Target, in.Text, caller.Sender,
		caller.Task != "", caller.Operator)
	if err != nil {
		return Sent{}, requestError(err)
	}
	return Sent{ID: item.ID, From: item.From, To: item.To}, nil
}

// Reply answers a request. caller is the project of the session it runs in, which must be the
// project that received the request.
func (h Host) Reply(caller Caller, in Reply) (Sent, error) {
	if !h.owns(in.Project) {
		return Sent{}, fail(CodeRefused, "Replies must originate on this project's host")
	}
	outcome := requests.OutcomeDone
	if in.NeedsJan {
		outcome = requests.OutcomeNeedsJan
	}
	item, err := requests.Reply(h.Registry, h.Home, h.Name, h.Root, in.Project, in.Request, in.Text, outcome, caller.Project)
	if err != nil {
		return Sent{}, requestError(err)
	}
	return Sent{ID: item.ID, From: item.From, To: item.To, InReplyTo: item.InReplyTo, Outcome: item.Outcome}, nil
}

// requestError gives the request refusals their codes.
func requestError(err error) error {
	message := err.Error()
	switch {
	case errors.Is(err, requests.ErrRefused):
		return &Error{Code: CodeRefused, Message: message}
	case strings.HasPrefix(message, "Unknown project: "), strings.HasPrefix(message, "Unknown sender project: "):
		return &Error{Code: CodeUnknownProject, Message: message}
	case strings.HasSuffix(message, ": archived, not taking requests"):
		return &Error{Code: CodeArchived, Message: message}
	case strings.HasPrefix(message, "Invalid "), strings.HasSuffix(message, " needs text"),
		message == "Reply exceeds inbox payload limit":
		return &Error{Code: CodeInvalid, Message: message}
	case strings.Contains(message, ": no request "):
		return &Error{Code: CodeNotFound, Message: message}
	case strings.HasSuffix(message, ": workspace is not initialized yet"):
		return &Error{Code: CodeConflict, Message: message}
	}
	return err
}
