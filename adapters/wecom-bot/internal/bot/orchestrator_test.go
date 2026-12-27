package bot

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/callback"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/mcpclient"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/multimodal"
	"github.com/cfj1996/fde-studio/adapters/wecom-bot/internal/wecomapi"
)

func TestEndToEnd_WeComPhotoToR2AssetRefToMCPToCard_AndNativeApproval(t *testing.T) {
	var mu sync.Mutex
	var sentCards []map[string]any
	var hubApprovalCalled bool
	var mcpReceivedAssetID string
	var mcpClientTier string
	cardSentCh := make(chan struct{}, 4)
	approvalDoneCh := make(chan struct{}, 2)

	// 1. Mock WeCom API server (gettoken, media/get, message/send).
	wecomSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/cgi-bin/gettoken":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"errcode": 0, "access_token": "wecom-tok-e2e", "expires_in": 7200,
			})
		case "/cgi-bin/media/get":
			w.Header().Set("Content-Type", "image/jpeg")
			w.Header().Set("Content-Disposition", `attachment; filename="damaged_milk.jpg"`)
			_, _ = w.Write([]byte("\xff\xd8\xff\xe0E2E-PHOTO-BYTES"))
		case "/cgi-bin/message/send":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			mu.Lock()
			sentCards = append(sentCards, body)
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(map[string]any{"errcode": 0, "errmsg": "ok"})
			cardSentCh <- struct{}{}
		default:
			http.NotFound(w, r)
		}
	}))
	defer wecomSrv.Close()

	// 2. Mock Front-End Vision OCR/Barcode server (strictly outside Hub).
	visionSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(multimodal.VisionResult{
			OCRText: "鲜牛奶 临期效期 2026-12-28 建议8折处理",
			Fields:  map[string]string{"sku_code": "SKU-MILK-250", "expiry_date": "2026-12-28"},
			Barcodes: []multimodal.Barcode{
				{Format: "EAN_13", Value: "6901234567892"},
			},
		})
	}))
	defer visionSrv.Close()

	// 3. Mock SSO Token Exchange + Enterprise Hub (/mcp, /api/v1/assets/upload, /api/v1/approvals/*/confirm).
	bridgeSecret := "e2e-bridge-secret"
	hubSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/oauth/token":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"access_token": "hub-jwt-read-stage",
				"token_type":   "Bearer",
				"expires_in":   300,
				"scope":        "read stage",
			})
		case r.URL.Path == "/api/v1/assets/upload":
			if r.Header.Get("Authorization") != "Bearer hub-jwt-read-stage" {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			_ = r.ParseMultipartForm(4 << 20)
			_ = json.NewEncoder(w).Encode(multimodal.AssetRef{
				AssetID:   "ast_e2e_001",
				Mode:      "r2_hub_staging",
				ObjectKey: "staging/store-replenish/ast_e2e_001",
				MIME:      "image/jpeg",
				SizeBytes: 19,
			})
		case r.URL.Path == "/mcp":
			raw, _ := io.ReadAll(r.Body)
			if strings.Contains(strings.ToLower(string(raw)), ";base64,") {
				http.Error(w, "base64 forbidden in Hub MCP", http.StatusBadRequest)
				return
			}
			var rpc struct {
				ID     int64          `json:"id"`
				Method string         `json:"method"`
				Params map[string]any `json:"params"`
			}
			_ = json.Unmarshal(raw, &rpc)
			mu.Lock()
			mcpClientTier = r.Header.Get("X-FDE-Client-Tier")
			mu.Unlock()

			if rpc.Method == "initialize" {
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpc.ID,
					"result": map[string]any{
						"protocolVersion": mcpclient.MCPProtocolVersion,
						"clientTier":      "L2_WECOM",
					},
				})
				return
			}
			if rpc.Method == "tools/call" {
				args, _ := rpc.Params["arguments"].(map[string]any)
				if asset, ok := args["evidence_asset"].(map[string]any); ok {
					mu.Lock()
					mcpReceivedAssetID, _ = asset["asset_id"].(string)
					mu.Unlock()
				}
				_ = json.NewEncoder(w).Encode(map[string]any{
					"jsonrpc": "2.0",
					"id":      rpc.ID,
					"result": map[string]any{
						"content": []map[string]any{
							{"type": "text", "text": "已识别临期牛奶并打开协同草稿 ws_e2e_77"},
						},
						"structuredContent": map[string]any{
							"workspace_id": "ws_e2e_77",
							"template_card": map[string]any{
								"title":    "临期调价工作区已创建",
								"subtitle": "SKU-MILK-250 · 凭证已归档",
							},
						},
					},
				})
				return
			}
		case r.URL.Path == "/api/v1/approvals/chg_e2e_77/confirm":
			mu.Lock()
			hubApprovalCalled = true
			mu.Unlock()
			_ = json.NewEncoder(w).Encode(wecomapi.ApprovalForwardResult{
				ChangeID:       "chg_e2e_77",
				Status:         "executed",
				ApproverUserID: "finance_mgr_01",
			})
			approvalDoneCh <- struct{}{}
		default:
			http.NotFound(w, r)
		}
	}))
	defer hubSrv.Close()

	wecomClient, err := wecomapi.NewClient(wecomapi.ClientConfig{
		BaseURL: wecomSrv.URL, CorpID: "ww-e2e", CorpSecret: "sec", AgentID: 100001, HTTPClient: wecomSrv.Client(),
	})
	if err != nil {
		t.Fatalf("wecomapi.NewClient: %v", err)
	}
	signer, err := wecomapi.NewHostedURLSigner(hubSrv.URL, "h5-e2e-secret", 15*time.Minute)
	if err != nil {
		t.Fatalf("NewHostedURLSigner: %v", err)
	}
	tokens, err := mcpclient.NewTokenExchanger(mcpclient.TokenExchangeConfig{
		TokenEndpoint: hubSrv.URL + "/oauth/token",
		Mode:          "trusted_userid",
		HTTPClient:    hubSrv.Client(),
	})
	if err != nil {
		t.Fatalf("NewTokenExchanger: %v", err)
	}
	mcpCli, err := mcpclient.NewClient(mcpclient.ClientConfig{
		HubMCPEndpoint: hubSrv.URL + "/mcp",
		Tokens:         tokens,
		HTTPClient:     hubSrv.Client(),
	})
	if err != nil {
		t.Fatalf("mcpclient.NewClient: %v", err)
	}
	fetcher := multimodal.NewWeComMediaFetcher(wecomSrv.URL, wecomClient.GetAccessToken, wecomSrv.Client())
	vision := &multimodal.HTTPVisionExtractor{Endpoint: visionSrv.URL, HTTPClient: visionSrv.Client()}
	uploader := multimodal.NewHubR2Uploader(hubSrv.URL, hubSrv.Client())
	prep := multimodal.NewPreprocessor(fetcher, nil, vision, uploader)

	bridge, err := wecomapi.NewApprovalBridge(hubSrv.URL, bridgeSecret, nil, hubSrv.Client())
	if err != nil {
		t.Fatalf("NewApprovalBridge: %v", err)
	}
	bridge.Bind(wecomapi.ApprovalBinding{
		ExternalKey:   "SP-E2E-20261227",
		ChangeID:      "chg_e2e_77",
		ApprovalToken: "tok-appr-77",
		WorkspaceID:   "ws_e2e_77",
		OwnerID:       "store_mgr_01",
	})

	orch := NewOrchestrator(Config{
		DefaultTool:      "store.open_near_expiry_draft",
		DefaultNamespace: "store-replenish",
		UploadImageToR2:  true,
	}, prep, mcpCli, tokens, wecomClient, signer, bridge)

	cbToken := "e2e-cb-token"
	cbSrv, err := callback.NewServer(callback.Config{
		Token:     cbToken,
		Workers:   2,
		QueueSize: 16,
	}, orch.HandleEvent)
	if err != nil {
		t.Fatalf("callback.NewServer: %v", err)
	}
	defer cbSrv.Shutdown(context.Background())

	postWeComXML := func(xmlBody string) time.Duration {
		ts := "1735270000"
		nonce := "n-e2e"
		sig := callback.ComputeSignature(cbToken, ts, nonce, "")
		req := httptest.NewRequest(http.MethodPost,
			fmt.Sprintf("/wecom/callback?msg_signature=%s&timestamp=%s&nonce=%s", sig, ts, nonce),
			bytes.NewBufferString(xmlBody))
		rec := httptest.NewRecorder()
		start := time.Now()
		cbSrv.ServeHTTP(rec, req)
		elapsed := time.Since(start)
		if rec.Code != http.StatusOK {
			t.Fatalf("callback expected 200, got %d: %s", rec.Code, rec.Body.String())
		}
		return elapsed
	}

	// Step A: Store manager sends a photo of near-expiry milk -> instant <100ms ACK -> async OCR + R2 AssetRef -> Hub MCP -> Template Card!
	ackLatency := postWeComXML(`<xml>
		<FromUserName><![CDATA[store_mgr_01]]></FromUserName>
		<CreateTime>1735270001</CreateTime>
		<MsgType><![CDATA[image]]></MsgType>
		<MediaId><![CDATA[wecom-media-img-77]]></MediaId>
		<MsgId>msg-e2e-img-77</MsgId>
	</xml>`)
	if ackLatency >= 100*time.Millisecond {
		t.Fatalf("callback ACK exceeded 100ms: %v", ackLatency)
	}

	select {
	case <-cardSentCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for outbound WeCom Template Card")
	}

	mu.Lock()
	if mcpClientTier != "L2_WECOM" {
		t.Fatalf("expected L2_WECOM client tier, got %q", mcpClientTier)
	}
	if mcpReceivedAssetID != "ast_e2e_001" {
		t.Fatalf("expected Hub MCP to receive durable R2 AssetRef ast_e2e_001, got %q", mcpReceivedAssetID)
	}
	if len(sentCards) != 1 || sentCards[0]["msgtype"] != "template_card" {
		t.Fatalf("expected 1 template_card sent to store_mgr_01, got %+v", sentCards)
	}
	mu.Unlock()

	// Step B: Finance manager approves native WeCom approval -> forwarded to Hub /api/v1/approvals/chg_e2e_77/confirm -> notification card pushed!
	postWeComXML(`<xml>
		<FromUserName><![CDATA[store_mgr_01]]></FromUserName>
		<CreateTime>1735270050</CreateTime>
		<MsgType><![CDATA[event]]></MsgType>
		<Event><![CDATA[sys_approval_change]]></Event>
		<ApprovalInfo>
			<SpNo><![CDATA[SP-E2E-20261227]]></SpNo>
			<SpStatus>2</SpStatus>
			<StatuChangeEvent>2</StatuChangeEvent>
			<Applyer><UserId><![CDATA[store_mgr_01]]></UserId></Applyer>
			<SpRecord>
				<SpStatus>2</SpStatus>
				<Details>
					<Approver><UserId><![CDATA[finance_mgr_01]]></UserId></Approver>
					<Speech><![CDATA[同意调价]]></Speech>
					<SpStatus>2</SpStatus>
					<SpTime>1735270049</SpTime>
				</Details>
			</SpRecord>
		</ApprovalInfo>
	</xml>`)

	select {
	case <-approvalDoneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for Hub approval confirmation forward")
	}
	select {
	case <-cardSentCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for approval status notification card")
	}

	mu.Lock()
	if !hubApprovalCalled {
		t.Fatal("expected Hub approval confirmation endpoint to be called")
	}
	mu.Unlock()
}
