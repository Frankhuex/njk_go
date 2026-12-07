package service

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"njk_go/internal/config"
)

func TestMatchCommandSupportsIP(t *testing.T) {
	svc := NewService(config.Config{}, nil, nil, nil, nil, nil)

	for _, input := range []string{".ip", " .ip "} {
		match := svc.MatchCommand(input)
		if match == nil || match.Command.Key != commandIP {
			t.Fatalf("expected %q to match commandIP, got=%v", input, match)
		}
	}
	if match := svc.MatchCommand(".ip 1"); match != nil {
		t.Fatalf("expected .ip with arg not to match, got=%v", match)
	}
}

func TestHandleIPCommandParsesResponse(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/ip" {
			t.Errorf("unexpected request path: %s", r.URL.Path)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ip":"115.213.70.25","seconds_ago":27}`))
	}))
	defer server.Close()

	svc := NewService(config.Config{IPURL: server.URL + "/api/ip"}, nil, nil, nil, nil, nil)
	action, err := svc.ExecuteCommand(context.Background(), CommandContext{GroupID: "12345"}, svc.MatchCommand(".ip"))
	if err != nil {
		t.Fatalf("ExecuteCommand returned error: %v", err)
	}
	if action == nil {
		t.Fatal("expected outbound action")
	}
	want := "IP：115.213.70.25\n上次刷新：27秒前"
	if action.Message != want {
		t.Fatalf("unexpected output:\ngot: %q\nwant: %q", action.Message, want)
	}
	if action.ShouldSave {
		t.Fatal("ip command response should not be saved")
	}
}

func TestHandleIPCommandReportsRequestFailure(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()

	svc := NewService(config.Config{IPURL: server.URL}, nil, nil, nil, nil, nil)
	action, err := svc.ExecuteCommand(context.Background(), CommandContext{GroupID: "12345"}, svc.MatchCommand(".ip"))
	if err != nil {
		t.Fatalf("ExecuteCommand returned error: %v", err)
	}
	if action == nil || !strings.Contains(action.Message, "获取IP失败") {
		t.Fatalf("unexpected failure output: %+v", action)
	}
}

func TestHandleIPCommandReportsInvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`not json`))
	}))
	defer server.Close()

	svc := NewService(config.Config{IPURL: server.URL}, nil, nil, nil, nil, nil)
	action, err := svc.ExecuteCommand(context.Background(), CommandContext{GroupID: "12345"}, svc.MatchCommand(".ip"))
	if err != nil {
		t.Fatalf("ExecuteCommand returned error: %v", err)
	}
	if action == nil || !strings.Contains(action.Message, "解析IP失败") {
		t.Fatalf("unexpected failure output: %+v", action)
	}
}
