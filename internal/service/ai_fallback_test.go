package service

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"njk_go/internal/client/imagestore"
	"njk_go/internal/config"
)

func TestResolveMultimodalImageURL(t *testing.T) {
	tmpDir := t.TempDir()
	store := imagestore.NewClient(tmpDir, "https://bot.example.com")

	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	if err := store.SavePNG(img, "meme_test"); err != nil {
		t.Fatalf("SavePNG failed: %v", err)
	}

	svc := &Service{
		cfg:        config.Config{MyURL: "https://bot.example.com/"},
		imageStore: store,
	}

	resolved, ok := svc.resolveMultimodalImageURL("https://bot.example.com/images/meme_test.png")
	if !ok {
		t.Fatal("expected local MY_URL image to resolve")
	}
	if !strings.HasPrefix(resolved, "data:image/png;base64,") {
		t.Fatalf("expected data URL, got=%q", resolved)
	}

	external, ok := svc.resolveMultimodalImageURL("https://other.example.com/pic.jpg")
	if !ok || external != "https://other.example.com/pic.jpg" {
		t.Fatalf("expected external URL passthrough, got=%q ok=%v", external, ok)
	}

	if _, ok := svc.resolveMultimodalImageURL("https://bot.example.com/images/missing.png"); ok {
		t.Fatal("expected missing local image to be skipped")
	}
}
