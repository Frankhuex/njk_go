package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"
)

type roundTripFunc func(req *http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestCompleteMessagesSendsMultiTurnPayload(t *testing.T) {
	var captured struct {
		Model    string `json:"model"`
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}

	client := NewClient("https://example.com/v1", "test-key", "test-model")
	client.httpClient = &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			body, err := io.ReadAll(req.Body)
			if err != nil {
				return nil, err
			}
			if err := json.Unmarshal(body, &captured); err != nil {
				return nil, err
			}
			respJSON := `{"choices":[{"message":{"content":"第二轮回答"}}]}`
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": []string{"application/json"}},
				Body:       io.NopCloser(bytes.NewBufferString(respJSON)),
			}, nil
		}),
	}

	got, err := client.CompleteMessages(context.Background(), []ChatMessage{
		{Role: "system", Content: "   "},
		{Role: "system", Content: "门控系统提示"},
		{Role: "user", Content: "第一轮聊天记录"},
		{Role: "assistant", Content: `{"action":"memory"}`},
		{Role: "user", Content: "召回的历史原文"},
	}, nil)
	if err != nil {
		t.Fatalf("CompleteMessages failed: %v", err)
	}
	if got != "第二轮回答" {
		t.Fatalf("unexpected response: %q", got)
	}
	if captured.Model != "test-model" {
		t.Fatalf("unexpected model: %q", captured.Model)
	}
	if len(captured.Messages) != 4 {
		t.Fatalf("expected 4 messages after omitting blank system message, got=%d", len(captured.Messages))
	}
	if captured.Messages[0].Role != "system" || captured.Messages[1].Role != "user" ||
		captured.Messages[2].Role != "assistant" || captured.Messages[3].Role != "user" {
		t.Fatalf("unexpected roles: %+v", captured.Messages)
	}
}

func TestCompleteMessagesRejectsEmpty(t *testing.T) {
	client := NewClient("https://example.com/v1", "test-key", "test-model")
	if _, err := client.CompleteMessages(context.Background(), nil, nil); err == nil {
		t.Fatal("expected error for empty chat messages")
	}
}
