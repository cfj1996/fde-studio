package bizsession

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"testing"
)

type fakeAssetRuntimeClient struct {
	*fakeRuntimeClient
	lastVSQuery   string
	lastVSID      string
	lastChannelID string
	lastFilename  string
	lastUploadLen int
	lastPatches   []DraftPatch
}

func (f *fakeAssetRuntimeClient) QueryValueSet(_ context.Context, _, packID, valueSetID, rawQuery string) (map[string]any, error) {
	f.lastVSID = valueSetID
	f.lastVSQuery = rawQuery
	return map[string]any{
		"pack_id":      packID,
		"value_set_id": valueSetID,
		"items":        []map[string]any{{"value": "sup_1", "label": "华东仓"}},
		"has_more":     false,
	}, nil
}

func (f *fakeAssetRuntimeClient) UploadAsset(_ context.Context, _, packID, channelID, filename string, data []byte) (map[string]any, error) {
	f.lastChannelID = channelID
	f.lastFilename = filename
	f.lastUploadLen = len(data)
	return map[string]any{
		"pack_id": packID,
		"url":     "https://cdn.example.test/uploads/abc.png",
		"asset_id": "ast_1",
	}, nil
}

func (f *fakeAssetRuntimeClient) PatchDraft(ctx context.Context, token, packID, draftID string, req PatchDraftRequest) (*DraftView, error) {
	f.lastPatches = append([]DraftPatch(nil), req.Patches...)
	return f.fakeRuntimeClient.PatchDraft(ctx, token, packID, draftID, req)
}

func TestReadQueryEmitsKindA2UIViewAndTriggerOpPrefill(t *testing.T) {
	fc := newFakeRuntimeClient()
	fc.readResult = &ReadResultView{
		PackID: "kp-mall", Version: "0.2.1", OpID: "mall.product.get_detail", Status: "ready",
		Data: map[string]any{"id": "p_100", "name": "风衣"},
		A2UIView: map[string]any{
			"view_id": "mall.product.overview",
			"title":   "商品概览",
			"blocks":  []any{map[string]any{"id": "kpi", "type": "kpi_grid"}},
		},
	}
	orch := NewOrchestrator(fc, nil, nil)
	caller := CallerIdentity{UserID: "emp_1", TenantID: "t_1", HubToken: "tok_1"}
	st, err := orch.CreateSession(context.Background(), caller, "kp-mall", false)
	if err != nil {
		t.Fatalf("CreateSession: %v", err)
	}

	st, err = orch.HandleMessage(context.Background(), caller, st.SessionID, SendMessageRequest{
		Content: "查询商品详情",
	})
	if err != nil {
		t.Fatalf("HandleMessage read: %v", err)
	}
	last := st.Messages[len(st.Messages)-1]
	if last.Kind != KindA2UIView {
		t.Fatalf("expected kind=%s, got %s", KindA2UIView, last.Kind)
	}
	if last.A2UIView["view_id"] != "mall.product.overview" {
		t.Fatalf("unexpected a2ui_view payload: %#v", last.A2UIView)
	}

	st, err = orch.HandleMessage(context.Background(), caller, st.SessionID, SendMessageRequest{
		Content:     "调价",
		TriggerOpID: "mall.product.set_level_price",
		Prefill:     map[string]any{"product_id": "p_100", "discount": "0.9"},
	})
	if err != nil {
		t.Fatalf("HandleMessage trigger_op_id with prefill: %v", err)
	}
	if got := fc.lastOpenReq.Initial["level_price"]["product_id"]; got != "p_100" {
		t.Fatalf("expected prefill product_id=p_100, got %#v", fc.lastOpenReq.Initial)
	}
	if st.ActiveDraftID == "" {
		t.Fatalf("expected active draft opened")
	}
}

func TestSessionAssetsAndRowOpPatchEndpoints(t *testing.T) {
	fc := &fakeAssetRuntimeClient{fakeRuntimeClient: newFakeRuntimeClient()}
	orch := NewOrchestrator(fc, nil, nil)
	h := NewHandler(HandlerConfig{
		Client:       fc,
		Orchestrator: orch,
		AuthFunc: func(r *http.Request) (*CallerIdentity, error) {
			switch r.Header.Get("X-Test-User") {
			case "u1":
				return &CallerIdentity{UserID: "u1", TenantID: "t1", HubToken: "hub_u1"}, nil
			case "u2":
				return &CallerIdentity{UserID: "u2", TenantID: "t1", HubToken: "hub_u2"}, nil
			default:
				return nil, ErrUnauthorized
			}
		},
	})
	mux := http.NewServeMux()
	h.RegisterRoutes(mux)

	// Create session as u1
	req := httptest.NewRequest(http.MethodPost, "/api/v2/agent/sessions", bytes.NewBufferString(`{"pack_id":"kp-mall"}`))
	req.Header.Set("X-Test-User", "u1")
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create session status=%d body=%s", rec.Code, rec.Body.String())
	}
	var st BizSessionState
	if err := json.Unmarshal(rec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode session: %v", err)
	}

	// Query value-set as owner u1
	vsReq := httptest.NewRequest(http.MethodGet, "/api/v2/agent/sessions/"+st.SessionID+"/value-sets/suppliers?q=华东&parent_id=root", nil)
	vsReq.Header.Set("X-Test-User", "u1")
	vsRec := httptest.NewRecorder()
	mux.ServeHTTP(vsRec, vsReq)
	if vsRec.Code != http.StatusOK {
		t.Fatalf("value-set status=%d body=%s", vsRec.Code, vsRec.Body.String())
	}
	if fc.lastVSID != "suppliers" || fc.lastVSQuery != "q=华东&parent_id=root" {
		t.Fatalf("unexpected proxied value-set call: id=%q query=%q", fc.lastVSID, fc.lastVSQuery)
	}

	// Cross-user access must be rejected
	vsOther := httptest.NewRequest(http.MethodGet, "/api/v2/agent/sessions/"+st.SessionID+"/value-sets/suppliers", nil)
	vsOther.Header.Set("X-Test-User", "u2")
	vsOtherRec := httptest.NewRecorder()
	mux.ServeHTTP(vsOtherRec, vsOther)
	if vsOtherRec.Code != http.StatusForbidden && vsOtherRec.Code != http.StatusNotFound {
		t.Fatalf("expected 403/404 for cross-user value-set, got %d", vsOtherRec.Code)
	}

	// Upload multipart asset as owner u1
	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	fw, err := mw.CreateFormFile("file", "photo.png")
	if err != nil {
		t.Fatalf("CreateFormFile: %v", err)
	}
	_, _ = fw.Write([]byte("fake-png-bytes"))
	_ = mw.Close()

	upReq := httptest.NewRequest(http.MethodPost, "/api/v2/agent/sessions/"+st.SessionID+"/uploads/product_images", &body)
	upReq.Header.Set("Content-Type", mw.FormDataContentType())
	upReq.Header.Set("X-Test-User", "u1")
	upRec := httptest.NewRecorder()
	mux.ServeHTTP(upRec, upReq)
	if upRec.Code != http.StatusOK {
		t.Fatalf("upload status=%d body=%s", upRec.Code, upRec.Body.String())
	}
	if fc.lastChannelID != "product_images" || fc.lastFilename != "photo.png" || fc.lastUploadLen != 14 {
		t.Fatalf("unexpected proxied upload: channel=%q file=%q len=%d", fc.lastChannelID, fc.lastFilename, fc.lastUploadLen)
	}

	// Open draft & send explicit row_op patch
	openReq := httptest.NewRequest(http.MethodPost, "/api/v2/agent/sessions/"+st.SessionID+"/messages", bytes.NewBufferString(`{"content":"新建","trigger_op_id":"mall.product.create_basic"}`))
	openReq.Header.Set("X-Test-User", "u1")
	openRec := httptest.NewRecorder()
	mux.ServeHTTP(openRec, openReq)
	if openRec.Code != http.StatusOK {
		t.Fatalf("open draft status=%d body=%s", openRec.Code, openRec.Body.String())
	}
	if err := json.Unmarshal(openRec.Body.Bytes(), &st); err != nil {
		t.Fatalf("decode open draft: %v", err)
	}

	patchBody := `{"expected_revision":1,"patches":[{"section_aspect":"basic","field":"items","row_op":"insert","row_id":"r_1","value":{"sku":"S1"}}]}`
	pReq := httptest.NewRequest(http.MethodPatch, "/api/v2/agent/sessions/"+st.SessionID+"/draft", bytes.NewBufferString(patchBody))
	pReq.Header.Set("X-Test-User", "u1")
	pRec := httptest.NewRecorder()
	mux.ServeHTTP(pRec, pReq)
	if pRec.Code != http.StatusOK {
		t.Fatalf("patch row_op status=%d body=%s", pRec.Code, pRec.Body.String())
	}
	if len(fc.lastPatches) != 1 || fc.lastPatches[0].RowOp != "insert" || fc.lastPatches[0].RowID != "r_1" {
		t.Fatalf("expected row_op insert forwarded, got %#v", fc.lastPatches)
	}
}
