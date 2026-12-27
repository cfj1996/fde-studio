package wecomapi

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/callback"
)

func TestClient_AccessTokenCachingAndSendTemplateCard(t *testing.T) {
	var tokenCalls atomic.Int32
	var receivedCard map[string]any

	wecomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/gettoken":
			tokenCalls.Add(1)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errcode":      0,
				"errmsg":       "ok",
				"access_token": "wecom-app-token-01",
				"expires_in":   7200,
			})
		case "/cgi-bin/message/send":
			if r.URL.Query().Get("access_token") != "wecom-app-token-01" {
				http.Error(w, "bad token", http.StatusUnauthorized)
				return
			}
			_ = json.NewDecoder(r.Body).Decode(&receivedCard)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errcode": 0,
				"errmsg":  "ok",
				"msgid":   "msg-card-1",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	defer wecomSrv.Close()

	client, err := NewClient(ClientConfig{
		BaseURL:    wecomSrv.URL,
		CorpID:     "ww-corp-1",
		CorpSecret: "secret-1",
		AgentID:    1000009,
		HTTPClient: wecomSrv.Client(),
	})
	if err != nil {
		t.Fatalf("NewClient failed: %v", err)
	}

	signer, err := NewHostedURLSigner("https://hub.corp.internal", "h5-hmac-secret", 10*time.Minute)
	if err != nil {
		t.Fatalf("NewHostedURLSigner failed: %v", err)
	}
	wsURL := signer.SignWorkspaceURL("ws_101", "store_mgr_01")
	inboxURL := signer.SignInboxURL("store_mgr_01", "approvals")

	card := TemplateCard{
		MainTitle:    CardMainTitle{Title: "临期调价草稿已就绪", Desc: "上海一号店"},
		SubTitleText: "请点击进入协同工作区核对 Diff 并提交审批",
		HorizontalContentList: []CardKVItem{
			{KeyName: "工作区", Value: "ws_101"},
		},
		JumpList: []CardJumpItem{
			{Type: 1, URL: wsURL, Title: "打开协同工作区"},
			{Type: 1, URL: inboxURL, Title: "进入待办收件箱"},
		},
		CardAction: &CardAction{Type: 1, URL: wsURL},
	}

	if err := client.SendTemplateCard(context.Background(), "store_mgr_01", card); err != nil {
		t.Fatalf("SendTemplateCard failed: %v", err)
	}
	if err := client.SendTextMessage(context.Background(), "store_mgr_01", "hello"); err != nil {
		t.Fatalf("SendTextMessage failed: %v", err)
	}
	if tokenCalls.Load() != 1 {
		t.Fatalf("expected access_token cached across calls (1 gettoken), got %d", tokenCalls.Load())
	}
	if receivedCard["msgtype"] != "text" {
		t.Fatalf("expected 2nd call to be text, got %v", receivedCard["msgtype"])
	}

	// Verify signed URLs validate cleanly and reject tampering.
	claims, err := signer.VerifyURL(wsURL)
	if err != nil {
		t.Fatalf("VerifyURL(wsURL) failed: %v", err)
	}
	if claims.WorkspaceID != "ws_101" || claims.OwnerID != "store_mgr_01" {
		t.Fatalf("unexpected claims: %+v", claims)
	}
	if _, err := signer.VerifyURL(strings.Replace(wsURL, "store_mgr_01", "attacker_user", 1)); err == nil {
		t.Fatal("expected tampered URL owner_id to fail verification")
	}
}

func TestSilentLoginHandler_EnforcesWorkspaceOwnerMatch(t *testing.T) {
	wecomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/gettoken":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errcode":      0,
				"access_token": "tok-oauth",
				"expires_in":   7200,
			})
		case "/cgi-bin/auth/getuserinfo":
			code := r.URL.Query().Get("code")
			switch code {
			case "code-owner":
				_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "userid": "store_mgr_01"})
			case "code-other":
				_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "userid": "intruder_02"})
			default:
				_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 40029, "errmsg": "invalid code"})
			}
		}
	}))
	defer wecomSrv.Close()

	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/workspaces/ws_200/owner" {
			_ = json.NewEncoder(w).Encode(map[string]string{
				"workspace_id": "ws_200",
				"owner_id":     "store_mgr_01",
			})
			return
		}
		http.NotFound(w, r)
	}))
	defer hubSrv.Close()

	wecomClient, _ := NewClient(ClientConfig{
		BaseURL:    wecomSrv.URL,
		CorpID:     "ww-1",
		CorpSecret: "sec-1",
		HTTPClient: wecomSrv.Client(),
	})
	signer, _ := NewHostedURLSigner("https://hub.corp.internal", "h5-secret", 15*time.Minute)
	handler := &SilentLoginHandler{
		Resolver: wecomClient,
		Lookup: &HubWorkspaceLookup{
			HubBaseURL: hubSrv.URL,
			HTTPClient: hubSrv.Client(),
		},
		Signer: signer,
	}

	signedTarget := signer.SignWorkspaceURL("ws_200", "store_mgr_01")

	// 1. Matching owner succeeds.
	qOK := url.Values{
		"code":   {"code-owner"},
		"target": {signedTarget},
	}
	reqOK := httptest.NewRequest(http.MethodGet, "/wecom/oauth2/callback?"+qOK.Encode(), nil)
	recOK := httptest.NewRecorder()
	handler.ServeHTTP(recOK, reqOK)
	if recOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for matching owner, got %d: %s", recOK.Code, recOK.Body.String())
	}
	var respOK SilentLoginResponse
	if err := json.NewDecoder(recOK.Body).Decode(&respOK); err != nil {
		t.Fatalf("decode ok response: %v", err)
	}
	if respOK.UserID != "store_mgr_01" || !respOK.OwnerVerified || respOK.WorkspaceID != "ws_200" {
		t.Fatalf("unexpected silent login response: %+v", respOK)
	}

	// 2. Mismatched user (forwarded link / session hijack attempt) MUST be blocked with 403!
	qBad := url.Values{
		"code":         {"code-other"},
		"workspace_id": {"ws_200"},
	}
	reqBad := httptest.NewRequest(http.MethodGet, "/wecom/oauth2/callback?"+qBad.Encode(), nil)
	recBad := httptest.NewRecorder()
	handler.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 ERR_OWNER_MISMATCH for mismatched user, got %d: %s", recBad.Code, recBad.Body.String())
	}
	if !strings.Contains(recBad.Body.String(), "ERR_OWNER_MISMATCH") {
		t.Fatalf("expected ERR_OWNER_MISMATCH body, got %s", recBad.Body.String())
	}

	// 3. Unknown workspace fails closed (403).
	qMissing := url.Values{
		"code":         {"code-owner"},
		"workspace_id": {"ws_unknown"},
	}
	reqMissing := httptest.NewRequest(http.MethodGet, "/wecom/oauth2/callback?"+qMissing.Encode(), nil)
	recMissing := httptest.NewRecorder()
	handler.ServeHTTP(recMissing, reqMissing)
	if recMissing.Code != http.StatusForbidden {
		t.Fatalf("expected 403 fail-closed when workspace lookup fails, got %d", recMissing.Code)
	}

	// 4. Personal Inbox silent login (no workspace_id) succeeds for authenticated employee.
	qInbox := url.Values{
		"code": {"code-other"},
		"tab":  {"approvals"},
	}
	reqInbox := httptest.NewRequest(http.MethodGet, "/wecom/oauth2/callback?"+qInbox.Encode(), nil)
	recInbox := httptest.NewRecorder()
	handler.ServeHTTP(recInbox, reqInbox)
	if recInbox.Code != http.StatusOK {
		t.Fatalf("expected 200 for personal inbox silent login, got %d: %s", recInbox.Code, recInbox.Body.String())
	}

	// 5. Real WeCom OAuth2 redirect round-trip: WrapWeComOAuth2URL puts signedH5URL in `state` query param.
	wrappedURL := WrapWeComOAuth2URL("ww-1", 100001, "https://bot.corp.internal/wecom/oauth2/callback", signedTarget)
	parsedWrap, err := url.Parse(wrappedURL)
	if err != nil {
		t.Fatalf("parse wrapped oauth2 URL: %v", err)
	}
	wecomState := parsedWrap.Query().Get("state")
	if wecomState != signedTarget {
		t.Fatalf("expected state=%q, got %q", signedTarget, wecomState)
	}

	// 5a. Matching owner via `?code=...&state=<signedTarget>` opens ws_200 (does NOT drop to inbox).
	qStateOK := url.Values{"code": {"code-owner"}, "state": {wecomState}}
	reqStateOK := httptest.NewRequest(http.MethodGet, "/wecom/oauth2/callback?"+qStateOK.Encode(), nil)
	recStateOK := httptest.NewRecorder()
	handler.ServeHTTP(recStateOK, reqStateOK)
	if recStateOK.Code != http.StatusOK {
		t.Fatalf("expected 200 for state round-trip matching owner, got %d: %s", recStateOK.Code, recStateOK.Body.String())
	}
	var respStateOK SilentLoginResponse
	if err := json.NewDecoder(recStateOK.Body).Decode(&respStateOK); err != nil {
		t.Fatalf("decode state ok response: %v", err)
	}
	if respStateOK.WorkspaceID != "ws_200" || !respStateOK.OwnerVerified || !strings.Contains(respStateOK.SignedH5URL, "/h5/workspace/ws_200") {
		t.Fatalf("expected ws_200 workspace redirect via state param, got %+v", respStateOK)
	}

	// 5b. Mismatched user via `?code=...&state=<signedTarget>` MUST be rejected with 403 ERR_OWNER_MISMATCH.
	qStateBad := url.Values{"code": {"code-other"}, "state": {wecomState}}
	reqStateBad := httptest.NewRequest(http.MethodGet, "/wecom/oauth2/callback?"+qStateBad.Encode(), nil)
	recStateBad := httptest.NewRecorder()
	handler.ServeHTTP(recStateBad, reqStateBad)
	if recStateBad.Code != http.StatusForbidden || !strings.Contains(recStateBad.Body.String(), "ERR_OWNER_MISMATCH") {
		t.Fatalf("expected 403 ERR_OWNER_MISMATCH for state round-trip mismatch, got %d: %s", recStateBad.Code, recStateBad.Body.String())
	}
}

func TestApprovalBridge_ForwardsNativeAndTemplateCardApprovals(t *testing.T) {
	bridgeSecret := "bridge-hmac-secret-99"
	var gotPath, gotSig, gotTS, gotTrace string
	var gotPayload ApprovalForwardPayload

	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotSig = r.Header.Get("X-WeCom-Bridge-Sig")
		gotTS = r.Header.Get("X-WeCom-Bridge-Timestamp")
		gotTrace = r.Header.Get("X-Hub-Trace-Id")

		raw, _ := io.ReadAll(r.Body)
		expectedSig := ComputeBridgeSignature([]byte(bridgeSecret), gotTS, raw)
		if gotSig != expectedSig {
			http.Error(w, "invalid bridge signature", http.StatusForbidden)
			return
		}
		if r.Header.Get("Authorization") != "" {
			http.Error(w, "MCP agent bearer token must not be used for human approval bridge", http.StatusBadRequest)
			return
		}
		_ = json.Unmarshal(raw, &gotPayload)
		_ = json.NewEncoder(w).Encode(ApprovalForwardResult{
			ChangeID:       gotPayload.ChangeID,
			Status:         "executed",
			ApproverUserID: gotPayload.ApproverUserID,
			Message:        "saved once and readback verified",
		})
	}))
	defer hubSrv.Close()

	bridge, err := NewApprovalBridge(hubSrv.URL, bridgeSecret, nil, hubSrv.Client())
	if err != nil {
		t.Fatalf("NewApprovalBridge failed: %v", err)
	}

	// 1. WeCom native approval (sys_approval_change -> SpStatus=2 approved).
	bridge.Bind(ApprovalBinding{
		ExternalKey:   "202612270001",
		ChangeID:      "chg_price_88",
		ApprovalToken: "one-time-tok-88",
		WorkspaceID:   "ws_price_88",
		OwnerID:       "store_mgr_01",
	})

	res, err := bridge.ForwardNativeApproval(context.Background(), &callback.ApprovalInfo{
		SpNo:     "202612270001",
		SpName:   "临期商品调价审批",
		SpStatus: 2,
		Applyer:  callback.ApprovalUser{UserId: "store_mgr_01"},
		SpRecords: []callback.ApprovalStep{
			{
				SpStatus: 2,
				Details: []callback.ApprovalDetail{
					{
						Approver: callback.ApprovalUser{UserId: "finance_mgr_07"},
						Speech:   "同意75折出清",
						SpStatus: 2,
						SpTime:   1735265000,
					},
				},
			},
		},
	}, "trace-appr-88")
	if err != nil {
		t.Fatalf("ForwardNativeApproval failed: %v", err)
	}
	if gotPath != "/api/v1/approvals/chg_price_88/confirm" || gotTrace != "trace-appr-88" {
		t.Fatalf("unexpected hub request: path=%q trace=%q", gotPath, gotTrace)
	}
	if gotPayload.ApproverUserID != "finance_mgr_07" || gotPayload.ApprovalToken != "one-time-tok-88" || gotPayload.Decision != DecisionApprove {
		t.Fatalf("unexpected forwarded payload: %+v", gotPayload)
	}
	if res.Status != "executed" {
		t.Fatalf("unexpected hub approval result: %+v", res)
	}

	// Single-use binding was consumed; replaying same SpNo must fail with ErrBindingNotFound.
	if _, err := bridge.ForwardNativeApproval(context.Background(), &callback.ApprovalInfo{
		SpNo:     "202612270001",
		SpStatus: 2,
	}, "trace-replay"); err == nil {
		t.Fatal("expected replayed SpNo to fail after binding consumption")
	}

	// 2. Template card reject button click forwards to /reject.
	bridge.Bind(ApprovalBinding{
		ExternalKey:   "task-card-99",
		ChangeID:      "chg_stock_99",
		ApprovalToken: "one-time-tok-99",
	})
	rejRes, err := bridge.ForwardTemplateCardApproval(context.Background(), callback.CallbackEvent{
		FromUserName: "ops_director_03",
		Event:        "template_card_event",
		TaskId:       "task-card-99",
		EventKey:     "reject:chg_stock_99",
		TraceID:      "trace-rej-99",
	})
	if err != nil {
		t.Fatalf("ForwardTemplateCardApproval failed: %v", err)
	}
	if gotPath != "/api/v1/approvals/chg_stock_99/reject" || gotPayload.Decision != DecisionReject || rejRes.ApproverUserID != "ops_director_03" {
		t.Fatalf("unexpected reject forward: path=%q payload=%+v res=%+v", gotPath, gotPayload, rejRes)
	}
}
