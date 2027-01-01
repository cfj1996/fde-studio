package bizsession

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const timelineSSEHeartbeatInterval = 15 * time.Second

func (h *Handler) handleGetTimeline(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	if h.timeline == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "timeline service is not configured")
		return
	}
	beforeSeq, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("before_seq")), 10, 64)
	afterSeq, _ := strconv.ParseInt(strings.TrimSpace(r.URL.Query().Get("after_seq")), 10, 64)
	limit, _ := strconv.Atoi(strings.TrimSpace(r.URL.Query().Get("limit")))

	page, err := h.timeline.GetTimeline(r.Context(), caller, beforeSeq, afterSeq, limit)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (h *Handler) handleTopicReset(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	if h.timeline == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "timeline service is not configured")
		return
	}
	var req TopicResetRequest
	if err := decodeJSON(w, r, &req, true); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	resp, err := h.timeline.ResetTopic(r.Context(), caller, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *Handler) handleStartTimelineRun(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	if h.timeline == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "timeline service is not configured")
		return
	}
	var req StartTimelineRunRequest
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	idemKey := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
	resp, err := h.timeline.StartRun(r.Context(), caller, idemKey, req)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, resp)
}

func (h *Handler) handleStreamTimelineRun(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	if h.timeline == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "timeline service is not configured")
		return
	}
	runID := strings.TrimSpace(r.PathValue("runId"))
	if runID == "" {
		writeErr(w, http.StatusBadRequest, "bad_request", "runId is required")
		return
	}
	var lastEventID int64
	rawLast := firstNonBlank(r.Header.Get("Last-Event-ID"), r.URL.Query().Get("last_event_id"))
	if rawLast != "" {
		parsed, err := strconv.ParseInt(rawLast, 10, 64)
		if err != nil || parsed < 0 {
			writeErr(w, http.StatusBadRequest, "invalid_last_event_id", "Last-Event-ID must be a non-negative integer")
			return
		}
		lastEventID = parsed
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "streaming_unsupported", "streaming unsupported by response writer")
		return
	}
	evCh, err := h.timeline.SubscribeRun(r.Context(), caller, runID, lastEventID)
	if err != nil {
		writeDomainError(w, err)
		return
	}

	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	flusher.Flush()

	heartbeat := time.NewTicker(timelineSSEHeartbeatInterval)
	defer heartbeat.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case <-heartbeat.C:
			_, _ = fmt.Fprint(w, ": keepalive\n\n")
			flusher.Flush()
		case evt, open := <-evCh:
			if !open {
				return
			}
			raw, mErr := json.Marshal(evt)
			if mErr != nil {
				continue
			}
			_, _ = fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", evt.ID, evt.Type, raw)
			flusher.Flush()
		}
	}
}

func (h *Handler) handleCancelTimelineRun(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	if h.timeline == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "timeline service is not configured")
		return
	}
	runID := strings.TrimSpace(r.PathValue("runId"))
	status, err := h.timeline.CancelRun(caller, runID)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"run_id": runID,
		"status": status,
	})
}

func (h *Handler) handlePatchTimelineDraft(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	if h.timeline == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "timeline service is not configured")
		return
	}
	var req struct {
		ExpectedRevision int64          `json:"expected_revision"`
		SectionAspect    string         `json:"section_aspect"`
		Values           map[string]any `json:"values"`
		Patches          []DraftPatch   `json:"patches"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	tl, dv, err := h.timeline.PatchActiveDraft(r.Context(), caller, req.ExpectedRevision, req.SectionAspect, req.Values, req.Patches)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"timeline": tl, "draft": dv})
}

func (h *Handler) handleFinishTimelineDraft(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	if h.timeline == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "timeline service is not configured")
		return
	}
	tl, cv, msg, err := h.timeline.FinishActiveDraft(r.Context(), caller)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"timeline": tl, "confirm": cv.Confirm, "message": msg})
}

func (h *Handler) handleConfirmTimelineDraft(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	if h.timeline == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "timeline service is not configured")
		return
	}
	var req struct {
		ConfirmToken string `json:"confirm_token"`
	}
	if err := decodeJSON(w, r, &req, false); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	tl, ev, msg, err := h.timeline.ConfirmActiveDraft(r.Context(), caller, req.ConfirmToken)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"timeline": tl, "report": ev.Report, "message": msg})
}

func (h *Handler) handleDiscardTimelineDraft(w http.ResponseWriter, r *http.Request, caller CallerIdentity) {
	if h.timeline == nil {
		writeErr(w, http.StatusNotImplemented, "not_implemented", "timeline service is not configured")
		return
	}
	var req struct {
		Park bool `json:"park"`
	}
	if err := decodeJSON(w, r, &req, true); err != nil {
		writeErr(w, http.StatusBadRequest, "bad_request", err.Error())
		return
	}
	tl, err := h.timeline.DiscardActiveDraft(r.Context(), caller, req.Park)
	if err != nil {
		writeDomainError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"timeline": tl})
}
