package service

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"njk_go/internal/client/pgstore"
	"njk_go/internal/config"
	"njk_go/internal/dal/model"
	"njk_go/internal/napcat"
)

func pendingTestService(t *testing.T) (*Service, *[]model.Message) {
	t.Helper()
	db, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=localhost user=test dbname=test", PreferSimpleProtocol: true}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
	if err != nil {
		t.Fatal(err)
	}
	saved := new([]model.Message)
	if err := db.Callback().Create().After("gorm:create").Register("test:record_message", func(tx *gorm.DB) {
		if m, ok := tx.Statement.Dest.(*model.Message); ok {
			*saved = append(*saved, *m)
		}
	}); err != nil {
		t.Fatal(err)
	}
	return NewService(config.Config{BotUserID: "bot", BotNickname: "Bot"}, pgstore.NewStore(db), nil, nil, nil, nil), saved
}

func response(echo, status string, retcode int, data string) *napcat.ActionEnvelope {
	encoded, _ := json.Marshal(echo)
	return &napcat.ActionEnvelope{Echo: encoded, Status: status, Retcode: retcode, Data: json.RawMessage(data)}
}

func TestPendingResponsesMatchEchoAndConnection(t *testing.T) {
	s, saved := pendingTestService(t)
	ctx, cancel := context.WithCancel(WithConnectionID(context.Background(), "first"))
	defer cancel()
	other := WithConnectionID(context.Background(), "second")
	first := s.RegisterPending(ctx, "g1", "first", time.Now(), true)
	second := s.RegisterPending(ctx, "g2", "second", time.Now(), true)
	if first == second {
		t.Fatal("echo reused")
	}
	if err := s.CompleteActionResult(other, response(first, "ok", 0, `{"message_id":99}`)); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ echo, id string }{{second, "2"}, {first, "1"}, {first, "1"}, {"unknown", "3"}} {
		if err := s.CompleteActionResult(ctx, response(tc.echo, "ok", 0, `{"message_id":"`+tc.id+`"}`)); err != nil {
			t.Fatal(err)
		}
	}
	if len(*saved) != 2 || (*saved)[0].MessageID != "2" || *(*saved)[0].Text != "second" || *(*saved)[0].GroupID != "g2" || (*saved)[1].MessageID != "1" || *(*saved)[1].Text != "first" {
		t.Fatalf("incorrect saved messages: %+v", *saved)
	}
	if len(s.pending.items) != 0 {
		t.Fatal("pending entries remain")
	}
}

func TestFailedAndMalformedResponsesConsumeOnlyMatchingRequest(t *testing.T) {
	for _, tc := range []struct {
		name, status, data string
		code               int
	}{{"failed", "failed", "null", 1404}, {"missing ID", "ok", "{}", 0}, {"bad data", "ok", "[]", 0}} {
		t.Run(tc.name, func(t *testing.T) {
			s, saved := pendingTestService(t)
			ctx := WithConnectionID(context.Background(), "one")
			bad := s.RegisterPending(ctx, "g", "bad", time.Now(), true)
			good := s.RegisterPending(ctx, "g", "good", time.Now(), true)
			if err := s.CompleteActionResult(ctx, response(bad, tc.status, tc.code, tc.data)); err == nil {
				t.Fatal("expected error")
			}
			if err := s.CompleteActionResult(ctx, response(good, "ok", 0, `{"message_id":7}`)); err != nil {
				t.Fatal(err)
			}
			if len(*saved) != 1 || *(*saved)[0].Text != "good" || len(s.pending.items) != 0 {
				t.Fatal("response affected another request")
			}
		})
	}
}

func TestPendingCleanupAndIgnoredEcho(t *testing.T) {
	s, saved := pendingTestService(t)
	ctx, cancel := context.WithCancel(WithConnectionID(context.Background(), "one"))
	echo := s.RegisterPending(ctx, "g", "body", time.Now(), true)
	for _, raw := range []string{`null`, `123`, `{}`, `"unknown"`} {
		if err := s.CompleteActionResult(ctx, &napcat.ActionEnvelope{Echo: json.RawMessage(raw), Status: "ok", Data: json.RawMessage(`{"message_id":1}`)}); err != nil {
			t.Fatal(err)
		}
	}
	if len(s.pending.items) != 1 {
		t.Fatal("unrelated echo consumed request")
	}
	cancel()
	deadline := time.Now().Add(time.Second)
	for {
		s.pending.mu.Lock()
		n := len(s.pending.items)
		s.pending.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("disconnect did not clear request")
		}
		time.Sleep(time.Millisecond)
	}
	if err := s.CompleteActionResult(ctx, response(echo, "ok", 0, `{"message_id":1}`)); err != nil {
		t.Fatal(err)
	}
	plain := context.Background()
	echo = s.RegisterPending(plain, "g", "timeout", time.Now(), true)
	s.pending.items[echo].timer.Reset(time.Millisecond)
	deadline = time.Now().Add(time.Second)
	for {
		s.pending.mu.Lock()
		n := len(s.pending.items)
		s.pending.mu.Unlock()
		if n == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("timeout did not clear request")
		}
		time.Sleep(time.Millisecond)
	}
	echo = s.RegisterPending(plain, "g", "cancel", time.Now(), true)
	s.CancelPending(plain, echo)
	s.RegisterPending(plain, "g", "unsaved", time.Now(), false)
	s.RegisterPending(ctx, "g", "closed connection", time.Now(), true)
	if len(*saved) != 0 || len(s.pending.items) != 0 {
		t.Fatal("cleanup or unsaved request changed persistence")
	}
}
