package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"sync"

	"github.com/cfj1996/fde-studio/hub/internal/control"
	"github.com/cfj1996/fde-studio/hub/internal/notify"
	"github.com/redis/go-redis/v9"
)

const maxNotifyBodyBytes, maxRecordedCardsCap = 1 << 20, 512

// hubPackTriggerLookup resolves proactive triggers from dynamic registrations or active pack metadata.
type hubPackTriggerLookup struct {
	mu       sync.RWMutex
	triggers map[string]*notify.TriggerSpec
	bizRt    *hubBizRuntime
}

// RegisterTrigger registers or updates a TriggerSpec for runtime evaluation.
func (l *hubPackTriggerLookup) RegisterTrigger(spec notify.TriggerSpec) {
	packID, trigID := strings.TrimSpace(spec.PackID), strings.TrimSpace(spec.ID)
	if packID == "" || trigID == "" {
		return
	}
	cp := spec
	cp.PackID, cp.ID = packID, trigID
	cp.Recipients = append([]string(nil), spec.Recipients...)
	l.mu.Lock()
	l.triggers[packID+":"+trigID] = &cp
	l.mu.Unlock()
}

// GetTrigger returns the TriggerSpec for (packID, triggerID) or notify.ErrTriggerNotFound.
func (l *hubPackTriggerLookup) GetTrigger(_ context.Context, packID, triggerID string) (*notify.TriggerSpec, error) {
	l.mu.RLock()
	spec := l.triggers[strings.TrimSpace(packID)+":"+strings.TrimSpace(triggerID)]
	l.mu.RUnlock()
	if spec == nil {
		return nil, notify.ErrTriggerNotFound
	}
	cp := *spec
	cp.Recipients = append([]string(nil), spec.Recipients...)
	return &cp, nil
}

// hubNotifyDispatcher logs cards via slog, records them in memory, and optionally posts to a webhook sink.
type hubNotifyDispatcher struct {
	logger     *slog.Logger
	webhookURL string
	httpClient *http.Client
	mu         sync.Mutex
	cards      []notify.NotificationCard
}

// SendCard records the NotificationCard, emits structured slog output, and forwards to an optional webhook sink.
func (d *hubNotifyDispatcher) SendCard(ctx context.Context, msg notify.NotificationCard) error {
	if d.logger != nil {
		d.logger.Info("proactive notification card dispatched",
			"pack_id", msg.PackID, "trigger_id", msg.TriggerID, "time_slot", msg.TimeSlot,
			"channel", msg.Channel, "title", msg.Title, "recipients", len(msg.Recipients))
	}
	if d.webhookURL != "" && d.httpClient != nil {
		if err := d.postWebhook(ctx, msg); err != nil {
			return err
		}
	}
	d.mu.Lock()
	if len(d.cards) >= maxRecordedCardsCap {
		d.cards = d.cards[1:]
	}
	d.cards = append(d.cards, msg)
	d.mu.Unlock()
	return nil
}

func (d *hubNotifyDispatcher) postWebhook(ctx context.Context, msg notify.NotificationCard) error {
	body, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.webhookURL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := d.httpClient.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	_ = resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("notify webhook returned status %d", resp.StatusCode)
	}
	return nil
}

// Cards returns a snapshot copy of recorded NotificationCards.
func (d *hubNotifyDispatcher) Cards() []notify.NotificationCard {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]notify.NotificationCard(nil), d.cards...)
}

func initHubNotifyScheduler(
	cfg AppConfig, logger *slog.Logger, redisClient redis.UniversalClient, httpClient *http.Client, bizRt *hubBizRuntime,
) (*notify.Scheduler, *hubPackTriggerLookup, *hubNotifyDispatcher, error) {
	var lockStore notify.CronLockStore = notify.NewInMemoryCronLockStore()
	if redisClient != nil {
		lockStore = notify.NewRedisCronLockStore(redisClient, "hub")
	}
	triggers := &hubPackTriggerLookup{triggers: make(map[string]*notify.TriggerSpec), bizRt: bizRt}
	dispatcher := &hubNotifyDispatcher{
		logger: logger, webhookURL: strings.TrimSpace(os.Getenv("HUB_NOTIFY_WEBHOOK_URL")), httpClient: httpClient,
	}
	sched, err := notify.NewScheduler(notify.SchedulerConfig{
		Triggers: triggers, Dispatcher: dispatcher, LockStore: lockStore, Now: cfg.Now,
	})
	if err != nil {
		return nil, nil, nil, fmt.Errorf("hub: init notify scheduler: %w", err)
	}
	return sched, triggers, dispatcher, nil
}

func (a *App) handleEvaluateNotifyTrigger(w http.ResponseWriter, r *http.Request) {
	var principal *control.AdminPrincipal
	if a.adminAuth != nil {
		principal, _ = a.adminAuth.Authenticate(r)
	}
	if principal == nil {
		writeAppJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]string{"code": "unauthorized", "message": "authentication required"}})
		return
	}
	if principal.Role != control.RolePlatformAdmin && principal.Role != control.RoleOperator {
		writeAppJSON(w, http.StatusForbidden, map[string]any{"error": map[string]string{"code": "forbidden", "message": "admin or operator role required"}})
		return
	}
	var req struct {
		TimeSlot string         `json:"time_slot"`
		Payload  map[string]any `json:"payload"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, maxNotifyBodyBytes))
	dec.UseNumber()
	if err := dec.Decode(&req); err != nil {
		writeAppJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]string{"code": "invalid_json", "message": "invalid JSON request body"}})
		return
	}
	packID, triggerID := strings.TrimSpace(r.PathValue("packId")), strings.TrimSpace(r.PathValue("triggerId"))
	payload, _ := normalizeJSONValue(req.Payload).(map[string]any)
	triggered, err := a.NotifyScheduler.EvaluateTrigger(r.Context(), packID, triggerID, req.TimeSlot, payload)
	if err != nil {
		status, code := http.StatusInternalServerError, "evaluate_failed"
		if errors.Is(err, notify.ErrMissingTimeSlot) {
			status, code = http.StatusBadRequest, "missing_time_slot"
		} else if errors.Is(err, notify.ErrTriggerNotFound) {
			status, code = http.StatusNotFound, "trigger_not_found"
		}
		writeAppJSON(w, status, map[string]any{"error": map[string]string{"code": code, "message": err.Error()}})
		return
	}
	writeAppJSON(w, http.StatusOK, map[string]any{
		"triggered": triggered, "time_slot": strings.TrimSpace(req.TimeSlot), "pack_id": packID, "trigger_id": triggerID,
	})
}

func normalizeJSONValue(v any) any {
	switch val := v.(type) {
	case json.Number:
		if i, err := val.Int64(); err == nil {
			return i
		}
		f, _ := val.Float64()
		return f
	case map[string]any:
		for k, elem := range val {
			val[k] = normalizeJSONValue(elem)
		}
		return val
	case []any:
		for i, elem := range val {
			val[i] = normalizeJSONValue(elem)
		}
		return val
	default:
		return v
	}
}
