package service

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"njk_go/internal/client/ai"
	"njk_go/internal/dal/model"
)

type stubMemeAIClient struct {
	multimodalResponses []string
	multimodalErrors    []error
	multimodalCalls     int
	textCalls           int
	lastImageURLs       []string
}

func (s *stubMemeAIClient) Complete(ctx context.Context, systemPrompt string, userPrompt string, temperature *float64) (string, error) {
	s.textCalls++
	return "", nil
}

func (s *stubMemeAIClient) CompleteMessages(ctx context.Context, messages []ai.ChatMessage, temperature *float64) (string, error) {
	s.textCalls++
	return "", nil
}

func (s *stubMemeAIClient) CompleteMultimodal(ctx context.Context, systemPrompt string, text string, imageURLs []string, temperature *float64) (string, error) {
	idx := s.multimodalCalls
	s.multimodalCalls++
	s.lastImageURLs = append([]string(nil), imageURLs...)

	var err error
	if idx < len(s.multimodalErrors) {
		err = s.multimodalErrors[idx]
	}
	if err != nil {
		return "", err
	}
	if idx < len(s.multimodalResponses) {
		return s.multimodalResponses[idx], nil
	}
	return "", nil
}

func TestDetectImageMIMEAndExt(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})

	var pngBuf bytes.Buffer
	if err := png.Encode(&pngBuf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	mime, ext, err := detectImageMIMEAndExt(pngBuf.Bytes())
	if err != nil || mime != "image/png" || ext != ".png" {
		t.Fatalf("png detect = (%q, %q, %v)", mime, ext, err)
	}

	var jpgBuf bytes.Buffer
	if err := jpeg.Encode(&jpgBuf, img, nil); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	mime, ext, err = detectImageMIMEAndExt(jpgBuf.Bytes())
	if err != nil || mime != "image/jpeg" || ext != ".jpg" {
		t.Fatalf("jpeg detect = (%q, %q, %v)", mime, ext, err)
	}

	var gifBuf bytes.Buffer
	if err := gif.Encode(&gifBuf, img, nil); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	mime, ext, err = detectImageMIMEAndExt(gifBuf.Bytes())
	if err != nil || mime != "image/gif" || ext != ".gif" {
		t.Fatalf("gif detect = (%q, %q, %v)", mime, ext, err)
	}

	if _, _, err := detectImageMIMEAndExt([]byte("not an image")); err == nil {
		t.Fatal("expected error for non-image bytes")
	}
}

func TestParseMemeKeywords(t *testing.T) {
	raw := "```json\n{\n  \"ocr_words\": \"  崩溃   破防 崩溃 \",\n  \"emotion_words\": \"无语  自嘲\",\n  \"scene_words\": \"\",\n  \"visual_words\": \"熊猫头 流泪\"\n}\n```"
	got, err := parseMemeKeywords(raw)
	if err != nil {
		t.Fatalf("parseMemeKeywords() error = %v", err)
	}
	if got.OCRWords != "崩溃 破防" || got.EmotionWords != "无语 自嘲" || got.SceneWords != "" || got.VisualWords != "熊猫头 流泪" {
		t.Fatalf("unexpected keywords: %+v", got)
	}

	if _, err := parseMemeKeywords(`{"ocr_words":"hi"}`); err == nil {
		t.Fatal("expected error when required fields are missing")
	}
	if _, err := parseMemeKeywords("not json"); err == nil {
		t.Fatal("expected error for invalid json")
	}
}

func TestGenerateMemeKeywordsRetryAndNoFallback(t *testing.T) {
	stub := &stubMemeAIClient{
		multimodalResponses: []string{
			"invalid json 1",
			`{"ocr_words":"哈哈","emotion_words":"开心","scene_words":"回复","visual_words":"猫"}`,
		},
	}
	svc := &Service{aiClient: stub}

	got, err := svc.generateMemeKeywords(context.Background(), []byte("GIF89a"), "image/gif")
	if err != nil {
		t.Fatalf("generateMemeKeywords() error = %v", err)
	}
	if stub.multimodalCalls != 2 {
		t.Fatalf("expected 2 attempts, got %d", stub.multimodalCalls)
	}
	if stub.textCalls != 0 {
		t.Fatalf("expected 0 text fallback calls, got %d", stub.textCalls)
	}
	if len(stub.lastImageURLs) != 1 || !strings.HasPrefix(stub.lastImageURLs[0], "data:image/gif;base64,") {
		t.Fatalf("unexpected image data url: %v", stub.lastImageURLs)
	}
	if got.OCRWords != "哈哈" || got.VisualWords != "猫" {
		t.Fatalf("unexpected keywords: %+v", got)
	}
}

func TestGenerateMemeKeywordsMaxAttemptsExhausted(t *testing.T) {
	stub := &stubMemeAIClient{
		multimodalResponses: []string{"bad1", "bad2", "bad3"},
	}
	svc := &Service{aiClient: stub}

	if _, err := svc.generateMemeKeywords(context.Background(), []byte("GIF89a"), "image/gif"); err == nil {
		t.Fatal("expected error after max attempts")
	}
	if stub.multimodalCalls != memeTagMaxAttempts {
		t.Fatalf("expected %d attempts, got %d", memeTagMaxAttempts, stub.multimodalCalls)
	}
	if stub.textCalls != 0 {
		t.Fatalf("expected no text fallback, got %d calls", stub.textCalls)
	}
}

func TestGenerateMemeKeywordsStopsOnHighRisk(t *testing.T) {
	stub := &stubMemeAIClient{
		multimodalErrors: []error{ai.ErrHighRiskRejection},
	}
	svc := &Service{aiClient: stub}

	_, err := svc.generateMemeKeywords(context.Background(), []byte("GIF89a"), "image/gif")
	if !errors.Is(err, ai.ErrHighRiskRejection) {
		t.Fatalf("expected ErrHighRiskRejection, got %v", err)
	}
	if stub.multimodalCalls != 1 {
		t.Fatalf("expected 1 attempt on high risk rejection, got %d", stub.multimodalCalls)
	}
}

func TestAcquireMemeSlot(t *testing.T) {
	svc := &Service{}
	release, ok := svc.acquireMemeSlot("abc")
	if !ok {
		t.Fatal("expected first acquire to succeed")
	}
	if _, ok2 := svc.acquireMemeSlot("abc"); ok2 {
		t.Fatal("expected concurrent acquire for same sha256 to be skipped")
	}
	release()
	release2, ok3 := svc.acquireMemeSlot("abc")
	if !ok3 {
		t.Fatal("expected acquire after release to succeed")
	}
	release2()
}

func TestIsMemeUntagged(t *testing.T) {
	empty := ""
	word := "开心"

	if !isMemeUntagged(model.Meme{ID: 1}) {
		t.Fatal("expected all-nil meme to be untagged")
	}
	if isMemeUntagged(model.Meme{ID: 2, OcrWords: &empty}) {
		t.Fatal("expected meme with empty string ocr_words to be tagged")
	}
	if isMemeUntagged(model.Meme{ID: 3, EmotionWords: &word}) {
		t.Fatal("expected meme with emotion_words to be tagged")
	}
}

func TestAcquireMemeTagSlot(t *testing.T) {
	svc := &Service{}
	release, ok := svc.acquireMemeTagSlot(1033)
	if !ok {
		t.Fatal("expected first tag slot acquire to succeed")
	}
	if _, ok2 := svc.acquireMemeTagSlot(1033); ok2 {
		t.Fatal("expected concurrent acquire for same memeID to be skipped")
	}
	release()
	release2, ok3 := svc.acquireMemeTagSlot(1033)
	if !ok3 {
		t.Fatal("expected acquire after release to succeed")
	}
	release2()
}
