package ui

import (
	"encoding/json"
	"errors"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/janpuc/agent/internal/ops"
	"github.com/janpuc/agent/internal/ui/view"
)

// maxWriteBody caps the HTTP JSON body for chat writes, matching ops.maxArgs.
const maxWriteBody = 32 << 10

type chatWriteRequest struct {
	Text  string `json:"text"`
	Steer bool   `json:"steer"`
}

// chatWriteResponse is the only shape returned over HTTP for chat writes: the content-free
// ops.Receipt, whether it replayed, and the honest delivery state. Raw typed results and raw
// error strings are never sent.
type chatWriteResponse struct {
	Receipt  ops.Receipt   `json:"receipt"`
	Replayed bool          `json:"replayed"`
	Delivery string        `json:"delivery"`
	Error    *chatWriteErr `json:"error,omitempty"`
}

type chatWriteErr struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (h *liveHandler) opsHost() ops.Host {
	host := ops.NewHost(h.vh.Registry, h.home, h.vh.Name, h.vh.Root)
	host.Preflight = host.ValidateProjects
	return host
}

func (h *liveHandler) serveLiveChatWrite(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/conversations/")
	parts := strings.SplitN(rest, "/", 3)
	if len(parts) != 2 || parts[1] != "messages" {
		writeError(w, r, http.StatusNotFound, "not_found", "No resource at this path.")
		return
	}
	if r.Header.Get("X-Cockpit-Action") != "chat.send" {
		h.audit(h.actor(), "request_refused", "refused", auditIDs{})
		writeError(w, r, http.StatusForbidden, "forbidden", "Action header does not match this route.")
		return
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json.")
		return
	}
	actionID := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if !ops.ValidActionID(actionID) {
		writeError(w, r, http.StatusBadRequest, "invalid", "Idempotency-Key must be a valid ULID.")
		return
	}
	projectName, task, ok := splitConversation(parts[0])
	if !ok {
		writeError(w, r, http.StatusBadRequest, "invalid", "Invalid conversation id.")
		return
	}
	if !h.knownProject(projectName) {
		writeError(w, r, http.StatusNotFound, "not_found", "No project matches this id.")
		return
	}

	var body chatWriteRequest
	if !decodeChatWrite(w, r, &body) {
		writeError(w, r, http.StatusBadRequest, "invalid", "Request body must be a single JSON object with text.")
		return
	}

	op := "project.send"
	var argsBytes []byte
	if task != "" {
		op = "task.send"
		argsBytes, err = json.Marshal(ops.TaskSend{
			Project: projectName,
			Task:    task,
			Text:    body.Text,
			Steer:   body.Steer,
		})
	} else {
		argsBytes, err = json.Marshal(ops.ProjectSend{
			Project: projectName,
			Text:    body.Text,
			Steer:   body.Steer,
		})
	}
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid", "Could not encode arguments.")
		return
	}

	actor := ops.CockpitActor(h.trustedUser)
	_, receipt, execErr := h.opsHost().Execute(actor, ops.Request{
		ActionID: actionID,
		Op:       op,
		Args:     argsBytes,
	})

	delivery := deriveDelivery(h.vh.Root, projectName, task, actionID, receipt)
	h.audit(h.actor(), op, auditCodeForOps(execErr), auditIDs{
		ActionID: actionID,
		Project:  projectName,
		Task:     task,
	})

	if execErr == nil {
		status := http.StatusAccepted
		if receipt.Replayed || delivery == "delivered" {
			status = http.StatusOK
		}
		writeJSON(w, r, status, chatWriteResponse{
			Receipt:  receipt,
			Replayed: receipt.Replayed,
			Delivery: delivery,
		})
		return
	}

	code := ops.CodeOf(execErr)
	httpStatus, safeMsg := safeErrorForCode(code, receipt)
	writeJSON(w, r, httpStatus, chatWriteResponse{
		Receipt:  receipt,
		Replayed: receipt.Replayed,
		Delivery: delivery,
		Error:    &chatWriteErr{Code: string(code), Message: safeMsg},
	})
}

func decodeChatWrite(w http.ResponseWriter, r *http.Request, out *chatWriteRequest) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxWriteBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return false
	}
	var extra json.RawMessage
	return errors.Is(decoder.Decode(&extra), io.EOF)
}

func deriveDelivery(root, project, task, actionID string, receipt ops.Receipt) string {
	if status := view.DeliveryStatus(root, project, task, actionID); status != "" {
		return status
	}
	if receipt.Outcome == ops.OutcomeUncertain {
		return "uncertain"
	}
	if receipt.Outcome == ops.OutcomeDone {
		return "queued"
	}
	if queued, ok := receipt.Fields["queued"].(bool); ok && queued {
		return "queued"
	}
	return "failed"
}

func auditCodeForOps(err error) string {
	if err == nil {
		return "ok"
	}
	switch ops.CodeOf(err) {
	case ops.CodeRefused:
		return "refused"
	case ops.CodeNotFound, ops.CodeUnknownProject:
		return "not_found"
	case ops.CodeConflict, ops.CodeArchived, ops.CodeActionConflict, ops.CodeInProgress:
		return "conflict"
	case ops.CodeInvalid, ops.CodeUsage:
		return "invalid"
	case ops.CodeUncertain:
		return "uncertain"
	case ops.CodeUnrecorded:
		return "unrecorded"
	default:
		return "failed"
	}
}

// safeErrorForCode maps an ops error code to an HTTP status and fixed user-facing message.
// Raw error strings from below ops never leave the server.
func safeErrorForCode(code ops.Code, receipt ops.Receipt) (int, string) {
	if queued, ok := receipt.Fields["queued"].(bool); ok && queued {
		return http.StatusAccepted, "Saved in the queue, but the agent did not start yet. It will read this once it starts."
	}
	switch code {
	case ops.CodeUsage, ops.CodeInvalid:
		return http.StatusBadRequest, "Message text is empty, too long or invalid."
	case ops.CodeRefused:
		return http.StatusForbidden, "This action is not allowed."
	case ops.CodeUnknownProject, ops.CodeNotFound:
		return http.StatusNotFound, "This conversation was not found."
	case ops.CodeArchived:
		return http.StatusConflict, "This project is archived and does not accept messages."
	case ops.CodeConflict:
		return http.StatusConflict, "This conversation is closed and cannot receive messages."
	case ops.CodeActionConflict:
		return http.StatusConflict, "This action id was already used for a different request."
	case ops.CodeInProgress:
		return http.StatusConflict, "This action is already in progress."
	case ops.CodeUncertain:
		return http.StatusConflict, "Previous send did not finish recording. Check the chat before sending again."
	case ops.CodeUnrecorded:
		return http.StatusServiceUnavailable, "Could not record this action durably, so nothing was sent."
	default:
		return http.StatusInternalServerError, "Could not queue the message."
	}
}

type taskNewRequest struct {
	Slug  string `json:"slug"`
	Brief string `json:"brief"`
	Model string `json:"model,omitempty"`
}

type scratchNewRequest struct {
	Slug  string `json:"slug,omitempty"`
	Brief string `json:"brief"`
}

type actionWriteResponse struct {
	Receipt  ops.Receipt   `json:"receipt"`
	Replayed bool          `json:"replayed"`
	Error    *chatWriteErr `json:"error,omitempty"`
}

func decodeStrictJSON(w http.ResponseWriter, r *http.Request, out any) bool {
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxWriteBody))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return false
	}
	var extra json.RawMessage
	return errors.Is(decoder.Decode(&extra), io.EOF)
}

func (h *liveHandler) requireWriteHeaders(w http.ResponseWriter, r *http.Request, expectedAction string) (string, bool) {
	if r.Header.Get("X-Cockpit-Action") != expectedAction {
		h.audit(h.actor(), "request_refused", "refused", auditIDs{})
		writeError(w, r, http.StatusForbidden, "forbidden", "Action header does not match this route.")
		return "", false
	}
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		writeError(w, r, http.StatusUnsupportedMediaType, "unsupported_media_type", "Content-Type must be application/json.")
		return "", false
	}
	actionID := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	if !ops.ValidActionID(actionID) {
		writeError(w, r, http.StatusBadRequest, "invalid", "Idempotency-Key must be a valid ULID.")
		return "", false
	}
	return actionID, true
}

func (h *liveHandler) executeAction(w http.ResponseWriter, r *http.Request, actionID, op, project, task string, args any) {
	argsBytes, err := json.Marshal(args)
	if err != nil {
		writeError(w, r, http.StatusBadRequest, "invalid", "Could not encode arguments.")
		return
	}
	actor := ops.CockpitActor(h.trustedUser)
	_, receipt, execErr := h.opsHost().Execute(actor, ops.Request{
		ActionID: actionID,
		Op:       op,
		Args:     argsBytes,
	})
	h.audit(h.actor(), op, auditCodeForOps(execErr), auditIDs{
		ActionID: actionID,
		Project:  project,
		Task:     task,
	})
	if execErr == nil {
		status := http.StatusAccepted
		if receipt.Replayed {
			status = http.StatusOK
		}
		writeJSON(w, r, status, actionWriteResponse{Receipt: receipt, Replayed: receipt.Replayed})
		return
	}
	code := ops.CodeOf(execErr)
	httpStatus, safeMsg := safeErrorForCode(code, receipt)
	writeJSON(w, r, httpStatus, actionWriteResponse{
		Receipt:  receipt,
		Replayed: receipt.Replayed,
		Error:    &chatWriteErr{Code: string(code), Message: safeMsg},
	})
}

func (h *liveHandler) serveLiveScratchWrite(w http.ResponseWriter, r *http.Request) {
	actionID, ok := h.requireWriteHeaders(w, r, "scratch.new")
	if !ok {
		return
	}
	var body scratchNewRequest
	if !decodeStrictJSON(w, r, &body) || strings.TrimSpace(body.Brief) == "" {
		writeError(w, r, http.StatusBadRequest, "invalid", "Request body must be a JSON object with brief.")
		return
	}
	h.executeAction(w, r, actionID, "scratch.new", "scratch", body.Slug, ops.ScratchNew{
		Slug:  strings.TrimSpace(body.Slug),
		Brief: body.Brief,
	})
}

func (h *liveHandler) serveLiveProjectWrite(w http.ResponseWriter, r *http.Request) {
	rest := strings.TrimPrefix(r.URL.Path, "/api/v1/projects/")
	parts := strings.Split(rest, "/")
	if len(parts) == 1 && parts[0] != "" {
		w.Header().Set("Allow", "GET, HEAD")
		writeError(w, r, http.StatusMethodNotAllowed, "method_not_allowed", "Method not allowed.")
		return
	}
	if len(parts) < 2 || parts[0] == "" {
		writeError(w, r, http.StatusNotFound, "not_found", "No resource at this path.")
		return
	}
	projectName := parts[0]
	if !h.knownProject(projectName) {
		writeError(w, r, http.StatusNotFound, "not_found", "No project matches this id.")
		return
	}

	switch {
	case len(parts) == 2 && parts[1] == "tasks":
		actionID, ok := h.requireWriteHeaders(w, r, "task.new")
		if !ok {
			return
		}
		var body taskNewRequest
		if !decodeStrictJSON(w, r, &body) || strings.TrimSpace(body.Slug) == "" || strings.TrimSpace(body.Brief) == "" {
			writeError(w, r, http.StatusBadRequest, "invalid", "Request body must include slug and brief.")
			return
		}
		h.executeAction(w, r, actionID, "task.new", projectName, body.Slug, ops.TaskNew{
			Project: projectName,
			ID:      strings.TrimSpace(body.Slug),
			Brief:   body.Brief,
			Model:   strings.TrimSpace(body.Model),
		})
	case len(parts) == 4 && parts[1] == "tasks" && parts[3] == "close":
		actionID, ok := h.requireWriteHeaders(w, r, "task.close")
		if !ok {
			return
		}
		taskID := parts[2]
		h.executeAction(w, r, actionID, "task.close", projectName, taskID, ops.TaskRef{Project: projectName, Task: taskID})
	case len(parts) == 4 && parts[1] == "tasks" && parts[3] == "restart":
		actionID, ok := h.requireWriteHeaders(w, r, "task.restart")
		if !ok {
			return
		}
		taskID := parts[2]
		h.executeAction(w, r, actionID, "task.restart", projectName, taskID, ops.TaskRef{Project: projectName, Task: taskID})
	case len(parts) == 2 && parts[1] == "restart":
		actionID, ok := h.requireWriteHeaders(w, r, "project.restart")
		if !ok {
			return
		}
		h.executeAction(w, r, actionID, "restart", projectName, "", ops.ProjectRef{Project: projectName})
	case len(parts) == 2 && parts[1] == "open":
		actionID, ok := h.requireWriteHeaders(w, r, "project.open")
		if !ok {
			return
		}
		h.executeAction(w, r, actionID, "open", projectName, "", ops.ProjectRef{Project: projectName})
	default:
		writeError(w, r, http.StatusNotFound, "not_found", "No resource at this path.")
	}
}
