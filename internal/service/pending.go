package service

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"log"
	"sync"
	"time"

	"njk_go/internal/napcat"
)

const pendingRequestTimeout = 60 * time.Second

type connectionIDKey struct{}

// WithConnectionID scopes pending requests to one WebSocket connection lifetime.
func WithConnectionID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, connectionIDKey{}, id)
}

func connectionID(ctx context.Context) string {
	id, _ := ctx.Value(connectionIDKey{}).(string)
	return id
}

func NewActionEcho() string { return "njk:" + rand.Text() }

type pendingMessage struct {
	GroupID    string
	Message    string
	Images     []PendingImage
	SentAt     time.Time
	ShouldSave bool
}

type pendingRequest struct {
	message      pendingMessage
	connectionID string
	expiresAt    time.Time
	timer        *time.Timer
	stopCancel   func() bool
}

type pendingRequests struct {
	mu    sync.Mutex
	items map[string]*pendingRequest
}

// RegisterPending runs before writing to the socket so fast responses can match.
// Requests that do not require persistence receive an echo without a pending entry.
func (s *Service) RegisterPending(ctx context.Context, groupID, message string, sentAt time.Time, shouldSave bool) string {
	return s.RegisterPendingWithImages(ctx, groupID, message, nil, sentAt, shouldSave)
}

func (s *Service) RegisterPendingWithImages(ctx context.Context, groupID, message string, images []PendingImage, sentAt time.Time, shouldSave bool) string {
	echo := NewActionEcho()
	if !shouldSave || ctx.Err() != nil {
		return echo
	}
	p := s.pending
	p.mu.Lock()
	defer p.mu.Unlock()
	copiedImages := make([]PendingImage, len(images))
	copy(copiedImages, images)
	request := &pendingRequest{
		message:      pendingMessage{groupID, message, copiedImages, sentAt, true},
		connectionID: connectionID(ctx),
		expiresAt:    time.Now().Add(pendingRequestTimeout),
	}
	p.items[echo] = request
	request.timer = time.AfterFunc(pendingRequestTimeout, func() {
		if s.takePending(ctx, echo) != nil {
			log.Printf("【发送回执超时】echo=%s group=%s", echo, groupID)
		}
	})
	request.stopCancel = context.AfterFunc(ctx, func() { s.CancelPending(ctx, echo) })
	return echo
}

func (s *Service) takePending(ctx context.Context, echo string) *pendingRequest {
	p := s.pending
	p.mu.Lock()
	defer p.mu.Unlock()
	request := p.items[echo]
	if request == nil || request.connectionID != connectionID(ctx) {
		return nil
	}
	delete(p.items, echo)
	request.timer.Stop()
	request.stopCancel()
	return request
}

func (s *Service) CancelPending(ctx context.Context, echo string) { s.takePending(ctx, echo) }

// CompleteActionResult consumes a matching request even when the API failed.
func (s *Service) CompleteActionResult(ctx context.Context, action *napcat.ActionEnvelope) error {
	if action == nil {
		return nil
	}
	var echo string
	if err := json.Unmarshal(action.Echo, &echo); err != nil || echo == "" {
		return nil
	}
	request := s.takePending(ctx, echo)
	if request == nil {
		return nil
	}
	if ctx.Err() != nil || !time.Now().Before(request.expiresAt) {
		return nil
	}
	if !action.IsSuccess() {
		return fmt.Errorf("action failed: echo=%s status=%s retcode=%d wording=%s", echo, action.Status, action.Retcode, action.Wording)
	}
	var data napcat.SendMsgResponseData
	if err := json.Unmarshal(action.Data, &data); err != nil {
		return fmt.Errorf("decode send response: echo=%s: %w", echo, err)
	}
	if data.MessageID == "" {
		return fmt.Errorf("send response missing message_id: echo=%s", echo)
	}
	if err := s.saveSelfMessage(ctx, &request.message, data.MessageID.String()); err != nil {
		return fmt.Errorf("save sent message: echo=%s message_id=%s: %w", echo, data.MessageID, err)
	}
	log.Printf("【回执入库完成】echo=%s group=%s message_id=%s", echo, request.message.GroupID, data.MessageID)
	return nil
}
