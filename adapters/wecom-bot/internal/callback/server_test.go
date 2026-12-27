package callback

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/xml"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testEncodingAESKey(t *testing.T) string {
	t.Helper()
	raw := bytes.Repeat([]byte("A"), 32)
	b64 := base64.StdEncoding.EncodeToString(raw)
	// Strip trailing '=' to get the 43-char WeCom EncodingAESKey format.
	return b64[:43]
}

func TestCryptor_EncryptDecryptRoundTrip(t *testing.T) {
	key := testEncodingAESKey(t)
	corpID := "ww-test-corp-001"
	c, err := NewCryptor("tok-1", key, corpID)
	if err != nil {
		t.Fatalf("NewCryptor failed: %v", err)
	}

	plain := []byte("<xml><MsgType><![CDATA[text]]></MsgType><Content><![CDATA[补货10箱]]></Content></xml>")
	enc, err := c.Encrypt(plain)
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}

	dec, err := c.Decrypt(enc)
	if err != nil {
		t.Fatalf("Decrypt failed: %v", err)
	}
	if !bytes.Equal(dec, plain) {
		t.Fatalf("decrypted mismatch: got %q want %q", dec, plain)
	}

	// Wrong CorpID must fail verification.
	other, err := NewCryptor("tok-1", key, "ww-other-corp")
	if err != nil {
		t.Fatalf("NewCryptor failed: %v", err)
	}
	if _, err := other.Decrypt(enc); err != ErrReceiveIDMismatch {
		t.Fatalf("expected ErrReceiveIDMismatch, got %v", err)
	}
}

func TestServer_VerifyURL_EncryptedAndPlaintext(t *testing.T) {
	token := "verify-token"
	corpID := "ww-corp-echo"
	aesKey := testEncodingAESKey(t)

	srv, err := NewServer(Config{
		Token:          token,
		EncodingAESKey: aesKey,
		CorpID:         corpID,
	}, func(ctx context.Context, ev CallbackEvent) error { return nil })
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	defer srv.Shutdown(context.Background())

	cryptor, _ := NewCryptor(token, aesKey, corpID)
	encryptedEcho, err := cryptor.Encrypt([]byte("echo-challenge-12345"))
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	ts := "1735260000"
	nonce := "nonce-abc"
	sig := ComputeSignature(token, ts, nonce, encryptedEcho)

	q := url.Values{}
	q.Set("msg_signature", sig)
	q.Set("timestamp", ts)
	q.Set("nonce", nonce)
	q.Set("echostr", encryptedEcho)

	req := httptest.NewRequest(http.MethodGet, "/wecom/callback?"+q.Encode(), nil)
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "echo-challenge-12345" {
		t.Fatalf("expected decrypted echostr, got %q", rec.Body.String())
	}

	// Tampered signature must return 403.
	q.Set("msg_signature", "deadbeef")
	reqBad := httptest.NewRequest(http.MethodGet, "/wecom/callback?"+q.Encode(), nil)
	recBad := httptest.NewRecorder()
	srv.ServeHTTP(recBad, reqBad)
	if recBad.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for bad signature, got %d", recBad.Code)
	}
}

func TestServer_InstantACKUnder100msAndAsyncExecution(t *testing.T) {
	token := "ack-token"
	corpID := "ww-corp-ack"
	aesKey := testEncodingAESKey(t)

	var handled atomic.Int32
	doneCh := make(chan CallbackEvent, 1)

	srv, err := NewServer(Config{
		Token:          token,
		EncodingAESKey: aesKey,
		CorpID:         corpID,
		Workers:        2,
		QueueSize:      16,
	}, func(ctx context.Context, ev CallbackEvent) error {
		// Simulate slow downstream ASR + MCP work (250ms >> 100ms ACK budget).
		time.Sleep(250 * time.Millisecond)
		handled.Add(1)
		doneCh <- ev
		return nil
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}
	defer srv.Shutdown(context.Background())

	cryptor, _ := NewCryptor(token, aesKey, corpID)
	innerXML := `<xml>
		<ToUserName><![CDATA[ww-corp-ack]]></ToUserName>
		<FromUserName><![CDATA[zhangsan]]></FromUserName>
		<CreateTime>1735260010</CreateTime>
		<MsgType><![CDATA[voice]]></MsgType>
		<MediaId><![CDATA[media-voice-001]]></MediaId>
		<Format><![CDATA[amr]]></Format>
		<MsgId>998877665544</MsgId>
		<AgentID>1000002</AgentID>
	</xml>`
	enc, err := cryptor.Encrypt([]byte(innerXML))
	if err != nil {
		t.Fatalf("Encrypt failed: %v", err)
	}
	envBytes, _ := xml.Marshal(EncryptedEnvelope{
		ToUserName: corpID,
		Encrypt:    enc,
		AgentID:    "1000002",
	})

	ts := "1735260011"
	nonce := "n-100"
	sig := ComputeSignature(token, ts, nonce, enc)
	q := url.Values{
		"msg_signature": {sig},
		"timestamp":     {ts},
		"nonce":         {nonce},
	}

	req := httptest.NewRequest(http.MethodPost, "/wecom/callback?"+q.Encode(), bytes.NewReader(envBytes))
	rec := httptest.NewRecorder()

	start := time.Now()
	srv.ServeHTTP(rec, req)
	elapsed := time.Since(start)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 ACK, got %d: %s", rec.Code, rec.Body.String())
	}
	if rec.Body.String() != "success" {
		t.Fatalf("expected body 'success', got %q", rec.Body.String())
	}
	if elapsed >= 100*time.Millisecond {
		t.Fatalf("callback ACK took %v, exceeding <100ms budget", elapsed)
	}
	if rec.Header().Get("X-Hub-Trace-Id") == "" {
		t.Fatalf("expected X-Hub-Trace-Id header on ACK response")
	}

	// Handler should still be running asynchronously right after ACK.
	select {
	case ev := <-doneCh:
		if ev.MsgId != "998877665544" || ev.MediaId != "media-voice-001" || ev.FromUserName != "zhangsan" {
			t.Fatalf("unexpected decoded event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for async handler")
	}
	if handled.Load() != 1 {
		t.Fatalf("expected handled=1, got %d", handled.Load())
	}
}

func TestServer_DeduplicationByMsgId_Concurrent(t *testing.T) {
	token := "dedup-token"
	var handled atomic.Int32

	srv, err := NewServer(Config{
		Token:     token,
		Workers:   4,
		QueueSize: 32,
		DedupTTL:  time.Minute,
	}, func(ctx context.Context, ev CallbackEvent) error {
		handled.Add(1)
		return nil
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}

	xmlBody := `<xml>
		<ToUserName><![CDATA[corp1]]></ToUserName>
		<FromUserName><![CDATA[store_mgr_1]]></FromUserName>
		<CreateTime>1735260100</CreateTime>
		<MsgType><![CDATA[text]]></MsgType>
		<Content><![CDATA[查询门店库存]]></Content>
		<MsgId>dup-msg-42</MsgId>
		<AgentID>1000001</AgentID>
	</xml>`

	ts := "1735260100"
	nonce := "nonce-dup"
	sig := ComputeSignature(token, ts, nonce, "")
	target := fmt.Sprintf("/wecom/callback?msg_signature=%s&timestamp=%s&nonce=%s", sig, ts, nonce)

	var wg sync.WaitGroup
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			req := httptest.NewRequest(http.MethodPost, target, bytes.NewBufferString(xmlBody))
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, req)
			if rec.Code != http.StatusOK {
				t.Errorf("expected 200, got %d", rec.Code)
			}
		}()
	}
	wg.Wait()

	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown error: %v", err)
	}

	if handled.Load() != 1 {
		t.Fatalf("expected duplicate MsgId to be handled exactly once, got %d", handled.Load())
	}
	stats := srv.Stats()
	if stats.Deduplicated != 9 || stats.Enqueued != 1 || stats.Processed != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}

func TestServer_BoundedWorkerPoolAndBackpressure(t *testing.T) {
	token := "bp-token"
	release := make(chan struct{})
	started := make(chan struct{}, 2)

	srv, err := NewServer(Config{
		Token:        token,
		Workers:      1,
		QueueSize:    1,
		RejectOnFull: true,
	}, func(ctx context.Context, ev CallbackEvent) error {
		select {
		case started <- struct{}{}:
		default:
		}
		<-release
		return nil
	})
	if err != nil {
		t.Fatalf("NewServer failed: %v", err)
	}

	ts := "1735260200"
	nonce := "nonce-bp"
	sig := ComputeSignature(token, ts, nonce, "")
	target := fmt.Sprintf("/wecom/callback?msg_signature=%s&timestamp=%s&nonce=%s", sig, ts, nonce)

	send := func(msgID string) int {
		body := fmt.Sprintf(`<xml><FromUserName>u1</FromUserName><MsgType>text</MsgType><Content>hi</Content><MsgId>%s</MsgId></xml>`, msgID)
		req := httptest.NewRequest(http.MethodPost, target, bytes.NewBufferString(body))
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, req)
		return rec.Code
	}

	// 1st message enters worker.
	if code := send("bp-1"); code != http.StatusOK {
		t.Fatalf("msg 1 expected 200, got %d", code)
	}
	<-started

	// 2nd message fills bounded queue (cap=1).
	if code := send("bp-2"); code != http.StatusOK {
		t.Fatalf("msg 2 expected 200, got %d", code)
	}

	// 3rd message hits full queue -> 503 with RejectOnFull=true.
	if code := send("bp-3"); code != http.StatusServiceUnavailable {
		t.Fatalf("msg 3 expected 503 when queue full, got %d", code)
	}

	close(release)
	if err := srv.Shutdown(context.Background()); err != nil {
		t.Fatalf("Shutdown error: %v", err)
	}

	stats := srv.Stats()
	if stats.Processed != 2 || stats.Dropped != 1 {
		t.Fatalf("unexpected stats: %+v", stats)
	}
}
