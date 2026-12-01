package napcathandler

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"njk_go/internal/client/pgstore"
	"njk_go/internal/config"
	"njk_go/internal/dal/model"
	"njk_go/internal/napcat"
	"njk_go/internal/service"
)

type actionWriter struct{ write func([]byte) error }

func (w actionWriter) WriteText(data []byte) error { return w.write(data) }

func TestSendRegistersBeforeWriteAndCancelsFailedWrite(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "immediate response", true: "write failure"}[fail], func(t *testing.T) {
			db, err := gorm.Open(postgres.New(postgres.Config{DSN: "host=localhost user=test dbname=test"}), &gorm.Config{DryRun: true, DisableAutomaticPing: true, SkipDefaultTransaction: true})
			if err != nil {
				t.Fatal(err)
			}
			var saved []model.Message
			if err := db.Callback().Create().After("gorm:create").Register("test:capture", func(tx *gorm.DB) {
				if m, ok := tx.Statement.Dest.(*model.Message); ok {
					saved = append(saved, *m)
				}
			}); err != nil {
				t.Fatal(err)
			}
			svc := service.NewService(config.Config{BotUserID: "bot"}, pgstore.NewStore(db), nil, nil, nil, nil)
			h := NewHandler(svc)
			ctx, cancel := context.WithCancel(service.WithConnectionID(context.Background(), "connection"))
			defer cancel()
			var echo json.RawMessage
			reply := func() {
				h.HandleActionResponse(ctx, &napcat.ActionEnvelope{Echo: echo, Status: "ok", Data: json.RawMessage(`{"message_id":123}`)})
			}
			writer := actionWriter{write: func(data []byte) error {
				var req struct {
					Echo json.RawMessage `json:"echo"`
				}
				if err := json.Unmarshal(data, &req); err != nil {
					t.Fatal(err)
				}
				echo = req.Echo
				if len(echo) == 0 {
					t.Fatal("request has no echo")
				}
				if fail {
					return errors.New("write failed")
				}
				reply()
				return nil
			}}
			err = h.sendGroupText(ctx, writer, service.OutboundAction{GroupID: "g", Message: "hello", ShouldSave: true})
			if fail {
				if err == nil {
					t.Fatal("expected write failure")
				}
				reply()
				if len(saved) != 0 {
					t.Fatal("failed write retained pending message")
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				reply()
				if len(saved) != 1 || saved[0].MessageID != "123" || *saved[0].Text != "hello" {
					t.Fatalf("wrong persisted message: %+v", saved)
				}
			}
		})
	}
}
