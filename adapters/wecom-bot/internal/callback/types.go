package callback

import (
	"encoding/xml"
	"fmt"
	"sync"
	"time"
)

// EncryptedEnvelope matches WeCom's encrypted XML callback wrapper.
type EncryptedEnvelope struct {
	XMLName    xml.Name `xml:"xml"`
	ToUserName string   `xml:"ToUserName"`
	Encrypt    string   `xml:"Encrypt"`
	AgentID    string   `xml:"AgentID"`
}

// CallbackEvent represents a normalized WeCom Self-Built App inbound message or event.
type CallbackEvent struct {
	XMLName      xml.Name      `xml:"xml" json:"-"`
	ToUserName   string        `xml:"ToUserName" json:"to_user_name"`
	FromUserName string        `xml:"FromUserName" json:"from_user_name"`
	CreateTime   int64         `xml:"CreateTime" json:"create_time"`
	MsgType      string        `xml:"MsgType" json:"msg_type"` // text, voice, image, event
	MsgId        string        `xml:"MsgId" json:"msg_id"`
	AgentID      int64         `xml:"AgentID" json:"agent_id"`
	Content      string        `xml:"Content" json:"content,omitempty"`
	MediaId      string        `xml:"MediaId" json:"media_id,omitempty"`
	Format       string        `xml:"Format" json:"format,omitempty"`
	PicUrl       string        `xml:"PicUrl" json:"pic_url,omitempty"`
	Event        string        `xml:"Event" json:"event,omitempty"` // template_card_event, sys_approval_change, click
	EventKey     string        `xml:"EventKey" json:"event_key,omitempty"`
	TaskId       string        `xml:"TaskId" json:"task_id,omitempty"`
	ResponseCode string        `xml:"ResponseCode" json:"response_code,omitempty"`
	ApprovalInfo *ApprovalInfo `xml:"ApprovalInfo" json:"approval_info,omitempty"`

	// Metadata populated by the callback server upon receipt.
	TraceID    string    `xml:"-" json:"trace_id"`
	ReceivedAt time.Time `xml:"-" json:"received_at"`
}

// ApprovalInfo models WeCom's native sys_approval_change event payload.
type ApprovalInfo struct {
	SpNo       string          `xml:"SpNo" json:"sp_no"`
	SpName     string          `xml:"SpName" json:"sp_name"`
	SpStatus   int             `xml:"SpStatus" json:"sp_status"` // 1:pending, 2:approved, 3:rejected, 4:cancelled
	TemplateId string          `xml:"TemplateId" json:"template_id"`
	ApplyTime  int64           `xml:"ApplyTime" json:"apply_time"`
	Applyer    ApprovalUser    `xml:"Applyer" json:"applyer"`
	SpRecords  []ApprovalStep  `xml:"SpRecord" json:"sp_records,omitempty"`
	StatuChgEv int             `xml:"StatuChangeEvent" json:"status_change_event"`
}

// ApprovalUser identifies a WeCom user inside ApprovalInfo.
type ApprovalUser struct {
	UserId string `xml:"UserId" json:"user_id"`
	Party  string `xml:"Party" json:"party,omitempty"`
}

// ApprovalStep captures one approval node inside a WeCom approval flow.
type ApprovalStep struct {
	SpStatus int              `xml:"SpStatus" json:"sp_status"`
	Details  []ApprovalDetail `xml:"Details" json:"details,omitempty"`
}

// ApprovalDetail captures one approver's decision and comment.
type ApprovalDetail struct {
	Approver ApprovalUser `xml:"Approver" json:"approver"`
	Speech   string       `xml:"Speech" json:"speech,omitempty"`
	SpStatus int          `xml:"SpStatus" json:"sp_status"`
	SpTime   int64        `xml:"SpTime" json:"sp_time"`
}

// DedupKey returns the canonical deduplication key for a CallbackEvent.
// Primary key is MsgId (for all chat messages); for events without MsgId
// (such as sys_approval_change or template_card_event), a deterministic composite key is built.
func (e *CallbackEvent) DedupKey() string {
	if e.MsgId != "" {
		return "msgid:" + e.MsgId
	}
	if e.ApprovalInfo != nil && e.ApprovalInfo.SpNo != "" {
		return fmt.Sprintf("approval:%s:%d:%d:%d",
			e.ApprovalInfo.SpNo, e.ApprovalInfo.SpStatus, e.ApprovalInfo.StatuChgEv, e.CreateTime)
	}
	if e.TaskId != "" || e.EventKey != "" {
		return fmt.Sprintf("event:%s:%s:%s:%s:%d",
			e.FromUserName, e.Event, e.TaskId, e.EventKey, e.CreateTime)
	}
	return fmt.Sprintf("raw:%s:%s:%d", e.FromUserName, e.MsgType, e.CreateTime)
}

// DedupCache is a bounded, thread-safe TTL cache for WeCom event deduplication.
type DedupCache struct {
	mu      sync.Mutex
	ttl     time.Duration
	maxSize int
	entries map[string]time.Time
	nowFunc func() time.Time
}

// NewDedupCache creates a new TTL deduplication cache.
func NewDedupCache(ttl time.Duration, maxSize int) *DedupCache {
	if ttl <= 0 {
		ttl = 10 * time.Minute
	}
	if maxSize <= 0 {
		maxSize = 10000
	}
	return &DedupCache{
		ttl:     ttl,
		maxSize: maxSize,
		entries: make(map[string]time.Time),
		nowFunc: time.Now,
	}
}

// SeenOrAdd checks whether key is already active in the cache.
// Returns true if duplicate (already seen within TTL); otherwise records key and returns false.
func (c *DedupCache) SeenOrAdd(key string) bool {
	if key == "" {
		return false
	}
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFunc()
	if exp, ok := c.entries[key]; ok && now.Before(exp) {
		return true
	}

	if len(c.entries) >= c.maxSize {
		c.evictExpiredLocked(now)
		// If still full after pruning expired entries, drop oldest entry to stay bounded.
		if len(c.entries) >= c.maxSize {
			var oldestKey string
			var oldestTime time.Time
			for k, exp := range c.entries {
				if oldestKey == "" || exp.Before(oldestTime) {
					oldestKey = k
					oldestTime = exp
				}
			}
			if oldestKey != "" {
				delete(c.entries, oldestKey)
			}
		}
	}

	c.entries[key] = now.Add(c.ttl)
	return false
}

func (c *DedupCache) evictExpiredLocked(now time.Time) {
	for k, exp := range c.entries {
		if !now.Before(exp) {
			delete(c.entries, k)
		}
	}
}

// Stats exposes runtime counters for observability and health checks.
type Stats struct {
	Received     int64 `json:"received"`
	Enqueued     int64 `json:"enqueued"`
	Deduplicated int64 `json:"deduplicated"`
	Dropped      int64 `json:"dropped"`
	Processed    int64 `json:"processed"`
	Failed       int64 `json:"failed"`
	QueueDepth   int   `json:"queue_depth"`
	QueueCap     int   `json:"queue_cap"`
}
