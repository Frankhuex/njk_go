package service

import (
	"context"
	"strings"
	"testing"

	"njk_go/internal/config"
	"njk_go/internal/dal/model"
	"njk_go/internal/napcat"
)

func TestMatchCommandTagVariants(t *testing.T) {
	svc := NewService(config.Config{
		BotUserID:   "1558109748",
		BotNickname: "你居垦",
	}, nil, nil, nil, nil, nil)

	cases := []struct {
		input     string
		wantKey   commandKey
		wantCount string
		matched   bool
	}{
		{".tag", commandTag, "", true},
		{"  .tag  ", commandTag, "", true},
		{".tag 5", commandTag, "5", true},
		{".tag5", commandTag, "5", true},
		{" .tag  12 ", commandTag, "12", true},
		{"[CQ:reply,id=999].tag", commandTag, "", true},
		{"[CQ:reply,id=999] .tag", commandTag, "", true},
		{"[CQ:reply,id=999] .tag 3", commandTag, "3", true},
		{"[CQ:reply,id=999][CQ:at,qq=12345] .tag", commandTag, "", true},
		{"[CQ:reply,id=999] [CQ:at,qq=12345]  .tag ", commandTag, "", true},
		{"[CQ:at,qq=12345][CQ:reply,id=999] .tag", commandTag, "", true},
		{".Tag", "", "", false},
		{".TAG", "", "", false},
		{".TAG 5", "", "", false},
		{"[CQ:reply,id=999] .TAG", "", "", false},
		{".tag extra", "", "", false},
		{".meme", commandMeme, "", true},
		{".meme 开心", commandMeme, "", true},
	}

	for _, tc := range cases {
		match := svc.MatchCommand(tc.input)
		if !tc.matched {
			if match != nil {
				t.Fatalf("input=%q expected no match, got key=%s", tc.input, match.Command.Key)
			}
			continue
		}
		if match == nil {
			t.Fatalf("input=%q expected match key=%s, got nil", tc.input, tc.wantKey)
		}
		if match.Command.Key != tc.wantKey {
			t.Fatalf("input=%q got key=%s want=%s", tc.input, match.Command.Key, tc.wantKey)
		}
		if tc.wantKey == commandTag {
			gotCount := ""
			if len(match.Groups) > 1 {
				gotCount = match.Groups[1]
			}
			if gotCount != tc.wantCount {
				t.Fatalf("input=%q got count=%q want=%q", tc.input, gotCount, tc.wantCount)
			}
		}
	}
}

func TestTagCommandRequiresReply(t *testing.T) {
	svc := NewService(config.Config{
		BotUserID:   "1558109748",
		BotNickname: "你居垦",
	}, nil, nil, nil, nil, nil)

	match := svc.MatchCommand(".tag")
	if match == nil || match.Command.Key != commandTag {
		t.Fatalf("expected commandTag match, got %#v", match)
	}

	action, err := svc.ExecuteCommand(context.Background(), CommandContext{
		GroupID:    "10001",
		MessageID:  "20002",
		RawMessage: ".tag",
	}, match)
	if err != nil {
		t.Fatalf("ExecuteCommand failed: %v", err)
	}
	if action == nil {
		t.Fatal("expected non-nil action")
	}
	if action.Message != "需要引用表情包消息" {
		t.Fatalf("unexpected message: got=%q want=%q", action.Message, "需要引用表情包消息")
	}
	if action.ShouldSave {
		t.Fatal("expected ShouldSave=false")
	}
}

func TestTagCommandCountValidation(t *testing.T) {
	svc := NewService(config.Config{
		BotUserID:   "1558109748",
		BotNickname: "你居垦",
	}, nil, nil, nil, nil, nil)

	match := svc.MatchCommand(".tag 0")
	if match == nil || match.Command.Key != commandTag {
		t.Fatalf("expected commandTag match, got %#v", match)
	}

	action, err := svc.ExecuteCommand(context.Background(), CommandContext{
		GroupID:    "10001",
		MessageID:  "20002",
		RawMessage: ".tag 0",
	}, match)
	if err != nil {
		t.Fatalf("ExecuteCommand failed: %v", err)
	}
	if action == nil || action.Message != "参数错误" {
		t.Fatalf("expected 参数错误, got %#v", action)
	}
	if action.ShouldSave {
		t.Fatal("expected ShouldSave=false")
	}
}

func TestFormatMemeTagJSON(t *testing.T) {
	ocr1 := "真棒"
	emotion1 := "开心 赞同"
	scene1 := ""
	visual1 := "猫咪 点赞"

	got, err := formatMemeTagJSON([]model.Meme{
		{
			ID:           12,
			Sha256:       "deadbeef",
			Phash:        "0123456789abcdef",
			FileName:     "meme_001.gif",
			OcrWords:     &ocr1,
			EmotionWords: &emotion1,
			SceneWords:   &scene1,
			VisualWords:  &visual1,
		},
		{
			ID:       34,
			Sha256:   "cafebabe",
			Phash:    "fedcba9876543210",
			FileName: "meme_002.png",
		},
	})
	if err != nil {
		t.Fatalf("formatMemeTagJSON failed: %v", err)
	}

	want := strings.Join([]string{
		`{
    "id": 12,
    "file_name": "meme_001.gif",
    "ocr_words": "真棒",
    "emotion_words": "开心 赞同",
    "scene_words": "",
    "visual_words": "猫咪 点赞"
}`,
		`{
    "id": 34,
    "file_name": "meme_002.png",
    "ocr_words": null,
    "emotion_words": null,
    "scene_words": null,
    "visual_words": null
}`,
	}, "\n")

	if got != want {
		t.Fatalf("formatMemeTagJSON mismatch:\ngot:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "sha256") || strings.Contains(got, "phash") {
		t.Fatalf("output should not contain sha256 or phash:\n%s", got)
	}
}

func TestSavedImageOutbound(t *testing.T) {
	action := savedImageOutbound("10001", []string{"https://example.com/images/meme_1.gif"}, []string{"0123456789abcdef"})
	if !action.ShouldSave {
		t.Fatal("expected ShouldSave=true")
	}
	if action.ImageSegmentType != napcat.SegmentTypeImage {
		t.Fatalf("unexpected ImageSegmentType: %s", action.ImageSegmentType)
	}
	if len(action.ImageURLs) != 1 || action.ImageURLs[0] != "https://example.com/images/meme_1.gif" {
		t.Fatalf("unexpected ImageURLs: %#v", action.ImageURLs)
	}
	if len(action.ImagePHashes) != 1 || action.ImagePHashes[0] != "0123456789abcdef" {
		t.Fatalf("unexpected ImagePHashes: %#v", action.ImagePHashes)
	}
}
