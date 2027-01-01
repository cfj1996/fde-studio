package bizsession

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
)

// PatchActiveDraft patches the caller's single active timeline draft via Hub CAS.
func (s *TimelineService) PatchActiveDraft(ctx context.Context, caller CallerIdentity, expectedRev int64, sectionAspect string, values map[string]any, patches []DraftPatch) (*EmployeeTimeline, *DraftView, error) {
	if strings.TrimSpace(caller.UserID) == "" || strings.TrimSpace(caller.TenantID) == "" {
		return nil, nil, ErrUnauthorized
	}
	tl, err := s.repo.GetOrCreateTimeline(ctx, caller.TenantID, caller.UserID)
	if err != nil {
		return nil, nil, err
	}
	if tl.ActiveDraftRef == nil {
		return nil, nil, fmt.Errorf("%w: no active draft in timeline", ErrBadRequest)
	}
	if len(patches) == 0 {
		if strings.TrimSpace(sectionAspect) == "" || len(values) == 0 {
			return nil, nil, fmt.Errorf("%w: section_aspect and non-empty values or patches are required", ErrBadRequest)
		}
		patches = mapValuesToPatches(strings.TrimSpace(sectionAspect), values)
	}
	if expectedRev <= 0 {
		expectedRev = tl.ActiveDraftRef.Revision
	}
	dv, err := s.client.PatchDraft(ctx, caller.HubToken, tl.ActiveDraftRef.PackID, tl.ActiveDraftRef.DraftID, PatchDraftRequest{
		ExpectedRevision: expectedRev, Patches: patches,
	})
	if err != nil {
		return nil, nil, err
	}
	tl.ActiveDraftRef.Revision = dv.Revision
	tl.ActiveDraftRef.Status = "open"
	tl.ActiveDraftRef.A2UIForm = dv.A2UIForm
	tl.ActiveDraftRef.Draft = dv
	tl.ActiveDraftRef.PendingConfirm = nil
	if err := s.repo.UpdateTimelineCAS(ctx, tl); err != nil {
		return nil, nil, err
	}
	return tl, dv, nil
}

// FinishActiveDraft requests an authoritative diff card from Hub and appends KindConfirmDiff to the timeline.
func (s *TimelineService) FinishActiveDraft(ctx context.Context, caller CallerIdentity) (*EmployeeTimeline, *ConfirmView, *TimelineMessage, error) {
	if strings.TrimSpace(caller.UserID) == "" || strings.TrimSpace(caller.TenantID) == "" {
		return nil, nil, nil, ErrUnauthorized
	}
	tl, err := s.repo.GetOrCreateTimeline(ctx, caller.TenantID, caller.UserID)
	if err != nil {
		return nil, nil, nil, err
	}
	if tl.ActiveDraftRef == nil {
		return nil, nil, nil, fmt.Errorf("%w: no active draft to finish", ErrBadRequest)
	}
	cv, err := s.client.RequestConfirmation(ctx, caller.HubToken, tl.ActiveDraftRef.PackID, tl.ActiveDraftRef.DraftID)
	if err != nil {
		return nil, nil, nil, err
	}
	tl.ActiveDraftRef.Status = "awaiting_confirm"
	tl.ActiveDraftRef.PendingConfirm = cv.Confirm
	title := "请核对以下变更差异，确认无误后点击 [确认保存]"
	if cv.Confirm != nil && strings.TrimSpace(cv.Confirm.SummaryTitle) != "" {
		title = cv.Confirm.SummaryTitle
	}
	msg, err := s.repo.AppendMessage(ctx, &TimelineMessage{
		TimelineID:    tl.TimelineID,
		Role:          RoleAssistant,
		Kind:          KindConfirmDiff,
		OriginChannel: "web",
		PackID:        tl.ActiveDraftRef.PackID,
		Payload: map[string]any{
			"content": title,
			"confirm": cv.Confirm,
		},
	})
	if err != nil {
		return nil, nil, nil, err
	}
	if err := s.repo.UpdateTimelineCAS(ctx, tl); err != nil {
		return nil, nil, nil, err
	}
	return tl, cv, msg, nil
}

// ConfirmActiveDraft executes a self-confirmed write commit (non-cancelable during commit) and appends receipt.
func (s *TimelineService) ConfirmActiveDraft(ctx context.Context, caller CallerIdentity, confirmToken string) (*EmployeeTimeline, *ExecuteView, *TimelineMessage, error) {
	if strings.TrimSpace(caller.UserID) == "" || strings.TrimSpace(caller.TenantID) == "" {
		return nil, nil, nil, ErrUnauthorized
	}
	tok := strings.TrimSpace(confirmToken)
	if tok == "" {
		return nil, nil, nil, fmt.Errorf("%w: confirm_token is required", ErrBadRequest)
	}
	tl, err := s.repo.GetOrCreateTimeline(ctx, caller.TenantID, caller.UserID)
	if err != nil {
		return nil, nil, nil, err
	}
	if tl.ActiveDraftRef == nil {
		return nil, nil, nil, fmt.Errorf("%w: no active draft awaiting confirmation", ErrBadRequest)
	}
	// Mark active run non-cancelable during final write commit execution.
	if tl.ActiveRunID != "" {
		s.runHub.SetCancelable(tl.ActiveRunID, false)
	}
	packID, draftID := tl.ActiveDraftRef.PackID, tl.ActiveDraftRef.DraftID
	ev, err := s.client.ConfirmAndExecute(ctx, caller.HubToken, packID, draftID, tok)
	if err != nil {
		return nil, nil, nil, err
	}
	tl.ActiveDraftRef = nil
	if ev.Report != nil {
		for _, st := range ev.Report.Steps {
			if pid, ok := st.Output["product_id"]; ok && fmtVal(pid) != "" {
				if tl.FocusByPack == nil {
					tl.FocusByPack = map[string]*FocusItem{}
				}
				tl.FocusByPack[packID] = &FocusItem{
					PackID: packID, ObjectID: "mall.product", Key: fmtVal(pid),
					FetchedAt: s.now().UTC().Format(time.RFC3339),
				}
				break
			}
		}
	}
	msg, err := s.repo.AppendMessage(ctx, &TimelineMessage{
		TimelineID:    tl.TimelineID,
		Role:          RoleAssistant,
		Kind:          KindExecutionReport,
		OriginChannel: "web",
		PackID:        packID,
		Payload: map[string]any{
			"content":          formatExecutionSummary(ev.Report),
			"execution_report": ev.Report,
		},
	})
	if err != nil {
		return nil, nil, nil, err
	}
	if err := s.repo.UpdateTimelineCAS(ctx, tl); err != nil {
		return nil, nil, nil, err
	}
	return tl, ev, msg, nil
}

// DiscardActiveDraft parks or discards the caller's active timeline draft.
func (s *TimelineService) DiscardActiveDraft(ctx context.Context, caller CallerIdentity, park bool) (*EmployeeTimeline, error) {
	if strings.TrimSpace(caller.UserID) == "" || strings.TrimSpace(caller.TenantID) == "" {
		return nil, ErrUnauthorized
	}
	tl, err := s.repo.GetOrCreateTimeline(ctx, caller.TenantID, caller.UserID)
	if err != nil {
		return nil, err
	}
	if tl.ActiveDraftRef != nil {
		if park {
			tl.ActiveDraftRef.Status = "parked"
		} else {
			tl.ActiveDraftRef = nil
		}
		if err := s.repo.UpdateTimelineCAS(ctx, tl); err != nil {
			return nil, err
		}
	}
	return tl, nil
}

// AppendApprovalReceipt writes an approval status / final execution readback receipt card
// back into the initiator's single timeline (NEVER exposing initiator history to approver).
func (s *TimelineService) AppendApprovalReceipt(
	ctx context.Context,
	tenantID, initiatorUserID, kind, packID, content string,
	approval *ApprovalPlanView,
	report *ExecutionReport,
) (*TimelineMessage, error) {
	tid, uid := strings.TrimSpace(tenantID), strings.TrimSpace(initiatorUserID)
	if tid == "" || uid == "" {
		return nil, nil
	}
	tl, err := s.repo.GetOrCreateTimeline(ctx, tid, uid)
	if err != nil {
		return nil, err
	}
	payload := map[string]any{"content": content}
	if approval != nil {
		payload["approval"] = approval
	}
	if report != nil {
		payload["execution_report"] = report
	}
	if approval != nil && (approval.Status == "executed" || approval.Status == "rejected" || approval.Status == "withdrawn") {
		if tl.ActiveDraftRef != nil && tl.ActiveDraftRef.DraftID == approval.DraftID {
			tl.ActiveDraftRef = nil
			if casErr := s.repo.UpdateTimelineCAS(ctx, tl); errors.Is(casErr, ErrSessionConflict) {
				if latest, lErr := s.repo.GetOrCreateTimeline(ctx, tid, uid); lErr == nil && latest.ActiveDraftRef != nil && latest.ActiveDraftRef.DraftID == approval.DraftID {
					latest.ActiveDraftRef = nil
					_ = s.repo.UpdateTimelineCAS(ctx, latest)
				}
			}
		}
	}
	return s.repo.AppendMessage(ctx, &TimelineMessage{
		TimelineID:    tl.TimelineID,
		Role:          RoleAssistant,
		Kind:          firstNonBlank(kind, KindApprovalCard),
		OriginChannel: "web",
		PackID:        strings.TrimSpace(packID),
		Payload:       payload,
	})
}
