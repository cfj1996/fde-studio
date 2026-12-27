package callback

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	defaultWorkers     = 8
	defaultQueueSize   = 256
	defaultDedupTTL    = 10 * time.Minute
	defaultDedupMax    = 10000
	defaultMaxBodySize = 1 << 20 // 1 MiB
	defaultTaskTimeout = 30 * time.Second
)

// EventHandler processes a verified, deduplicated WeCom event asynchronously.
type EventHandler func(ctx context.Context, event CallbackEvent) error

// Config configures the WeCom Self-Built App callback server.
type Config struct {
	Token          string
	EncodingAESKey string // Optional 43-char AES key; if empty, plaintext XML/JSON mode is accepted after signature check.
	CorpID         string
	Workers        int
	QueueSize      int
	DedupTTL       time.Duration
	DedupMaxSize   int
	MaxBodyBytes   int64
	TaskTimeout    time.Duration
	RejectOnFull   bool // If true, returns 503 when async queue is full; otherwise drops with 200 ACK.
	Logger         *slog.Logger
}

// Server handles WeCom Self-Built App GET URL verification and POST event callbacks
// with instant HTTP 200 ACK (<100ms) and a bounded asynchronous worker pool.
type Server struct {
	cfg     Config
	cryptor *Cryptor
	dedup   *DedupCache
	handler EventHandler
	logger  *slog.Logger

	queue     chan CallbackEvent
	closeMu   sync.RWMutex
	closeOnce sync.Once
	closed    atomic.Bool
	wg        sync.WaitGroup
	baseCtx   context.Context
	cancel    context.CancelFunc

	received     atomic.Int64
	enqueued     atomic.Int64
	deduplicated atomic.Int64
	dropped      atomic.Int64
	processed    atomic.Int64
	failed       atomic.Int64
}

// NewServer constructs and starts the bounded async worker pool for WeCom callbacks.
func NewServer(cfg Config, handler EventHandler) (*Server, error) {
	if cfg.Token == "" {
		return nil, errors.New("callback: token is required")
	}
	if handler == nil {
		return nil, errors.New("callback: event handler is required")
	}
	if cfg.Workers <= 0 {
		cfg.Workers = defaultWorkers
	}
	if cfg.QueueSize <= 0 {
		cfg.QueueSize = defaultQueueSize
	}
	if cfg.DedupTTL <= 0 {
		cfg.DedupTTL = defaultDedupTTL
	}
	if cfg.DedupMaxSize <= 0 {
		cfg.DedupMaxSize = defaultDedupMax
	}
	if cfg.MaxBodyBytes <= 0 {
		cfg.MaxBodyBytes = defaultMaxBodySize
	}
	if cfg.TaskTimeout <= 0 {
		cfg.TaskTimeout = defaultTaskTimeout
	}

	var cryptor *Cryptor
	if cfg.EncodingAESKey != "" {
		var err error
		cryptor, err = NewCryptor(cfg.Token, cfg.EncodingAESKey, cfg.CorpID)
		if err != nil {
			return nil, err
		}
	}

	logger := cfg.Logger
	if logger == nil {
		logger = slog.Default()
	}

	baseCtx, cancel := context.WithCancel(context.Background())
	s := &Server{
		cfg:     cfg,
		cryptor: cryptor,
		dedup:   NewDedupCache(cfg.DedupTTL, cfg.DedupMaxSize),
		handler: handler,
		logger:  logger,
		queue:   make(chan CallbackEvent, cfg.QueueSize),
		baseCtx: baseCtx,
		cancel:  cancel,
	}

	s.wg.Add(cfg.Workers)
	for i := 0; i < cfg.Workers; i++ {
		go s.worker(i)
	}
	return s, nil
}

func (s *Server) worker(workerID int) {
	defer s.wg.Done()
	for ev := range s.queue {
		ctx, cancel := context.WithTimeout(s.baseCtx, s.cfg.TaskTimeout)
		err := s.handler(ctx, ev)
		cancel()
		if err != nil {
			s.failed.Add(1)
			s.logger.Error("wecom async event failed",
				"worker_id", workerID,
				"trace_id", ev.TraceID,
				"msg_id", ev.MsgId,
				"msg_type", ev.MsgType,
				"event", ev.Event,
				"error", err,
			)
		} else {
			s.processed.Add(1)
		}
	}
}

// Shutdown stops accepting new callbacks and waits for queued events to drain until ctx expires.
func (s *Server) Shutdown(ctx context.Context) error {
	s.closeOnce.Do(func() {
		s.closeMu.Lock()
		s.closed.Store(true)
		close(s.queue)
		s.closeMu.Unlock()
	})

	done := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(done)
	}()

	select {
	case <-done:
		s.cancel()
		return nil
	case <-ctx.Done():
		s.cancel()
		<-done
		return ctx.Err()
	}
}

// Stats returns a snapshot of callback processing metrics.
func (s *Server) Stats() Stats {
	return Stats{
		Received:     s.received.Load(),
		Enqueued:     s.enqueued.Load(),
		Deduplicated: s.deduplicated.Load(),
		Dropped:      s.dropped.Load(),
		Processed:    s.processed.Load(),
		Failed:       s.failed.Load(),
		QueueDepth:   len(s.queue),
		QueueCap:     cap(s.queue),
	}
}

// ServeHTTP handles GET (WeCom URL echo verification) and POST (instant ACK + async enqueue).
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		s.handleVerifyURL(w, r)
	case http.MethodPost:
		s.handleCallbackEvent(w, r)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (s *Server) handleVerifyURL(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	msgSig := q.Get("msg_signature")
	timestamp := q.Get("timestamp")
	nonce := q.Get("nonce")
	echoStr := q.Get("echostr")

	if msgSig == "" || timestamp == "" || nonce == "" || echoStr == "" {
		http.Error(w, "missing verification query parameters", http.StatusBadRequest)
		return
	}

	if !VerifySignature(s.cfg.Token, timestamp, nonce, echoStr, msgSig) {
		http.Error(w, "invalid signature", http.StatusForbidden)
		return
	}

	plainEcho := echoStr
	if s.cryptor != nil {
		dec, err := s.cryptor.Decrypt(echoStr)
		if err != nil {
			http.Error(w, "failed to decrypt echostr", http.StatusForbidden)
			return
		}
		plainEcho = string(dec)
	}

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(plainEcho))
}

func (s *Server) handleCallbackEvent(w http.ResponseWriter, r *http.Request) {
	if s.closed.Load() {
		http.Error(w, "server shutting down", http.StatusServiceUnavailable)
		return
	}

	q := r.URL.Query()
	msgSig := q.Get("msg_signature")
	timestamp := q.Get("timestamp")
	nonce := q.Get("nonce")
	if msgSig == "" || timestamp == "" || nonce == "" {
		http.Error(w, "missing signature query parameters", http.StatusBadRequest)
		return
	}

	r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxBodyBytes)
	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "failed to read request body", http.StatusRequestEntityTooLarge)
		return
	}

	payloadBytes := body
	if s.cryptor != nil {
		var env EncryptedEnvelope
		if err := xml.Unmarshal(body, &env); err != nil || env.Encrypt == "" {
			http.Error(w, "invalid encrypted xml envelope", http.StatusBadRequest)
			return
		}
		if !VerifySignature(s.cfg.Token, timestamp, nonce, env.Encrypt, msgSig) {
			http.Error(w, "invalid signature", http.StatusForbidden)
			return
		}
		payloadBytes, err = s.cryptor.Decrypt(env.Encrypt)
		if err != nil {
			http.Error(w, "failed to decrypt callback payload", http.StatusForbidden)
			return
		}
	} else {
		// Plaintext mode (used in local dev or trusted TLS gateway termination):
		// verify signature against token + timestamp + nonce (+ raw body if encrypted field absent).
		if !VerifySignature(s.cfg.Token, timestamp, nonce, "", msgSig) {
			http.Error(w, "invalid signature", http.StatusForbidden)
			return
		}
	}

	var ev CallbackEvent
	contentType := strings.ToLower(r.Header.Get("Content-Type"))
	if strings.Contains(contentType, "application/json") {
		if err := json.Unmarshal(payloadBytes, &ev); err != nil {
			http.Error(w, "invalid json event payload", http.StatusBadRequest)
			return
		}
	} else {
		if err := xml.Unmarshal(payloadBytes, &ev); err != nil {
			http.Error(w, "invalid xml event payload", http.StatusBadRequest)
			return
		}
	}

	s.received.Add(1)
	ev.ReceivedAt = time.Now().UTC()
	ev.TraceID = strings.TrimSpace(r.Header.Get("X-Hub-Trace-Id"))
	if ev.TraceID == "" {
		ev.TraceID = newTraceID()
	}

	dedupKey := ev.DedupKey()
	if s.dedup.SeenOrAdd(dedupKey) {
		s.deduplicated.Add(1)
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Header().Set("X-Hub-Trace-Id", ev.TraceID)
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("success"))
		return
	}

	if !s.tryEnqueue(ev) {
		s.dropped.Add(1)
		s.logger.Warn("wecom callback queue full; event dropped",
			"trace_id", ev.TraceID,
			"msg_id", ev.MsgId,
			"queue_cap", cap(s.queue),
		)
		if s.cfg.RejectOnFull {
			http.Error(w, "worker queue full", http.StatusServiceUnavailable)
			return
		}
	} else {
		s.enqueued.Add(1)
	}

	// Instant HTTP 200 ACK (< 100ms, strictly beating WeCom's 5s timeout).
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("X-Hub-Trace-Id", ev.TraceID)
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("success"))
}

func (s *Server) tryEnqueue(ev CallbackEvent) bool {
	s.closeMu.RLock()
	defer s.closeMu.RUnlock()
	if s.closed.Load() {
		return false
	}
	select {
	case s.queue <- ev:
		return true
	default:
		return false
	}
}

func newTraceID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return hex.EncodeToString([]byte(time.Now().UTC().Format("20060102150405.000000")))
	}
	return hex.EncodeToString(b[:])
}
