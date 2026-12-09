package service

import (
	"strings"
	"testing"

	"njk_go/internal/config"
)

func TestMatchCommandContextAndUpdateContext(t *testing.T) {
	svc := NewService(config.Config{
		BotUserID:   "1558109748",
		BotNickname: "你居垦",
	}, nil, nil, nil, nil, nil)

	match := svc.MatchCommand(".context")
	if match == nil || match.Command.Key != commandContext {
		t.Fatalf("expected .context to match commandContext, got=%v", match)
	}

	match = svc.MatchCommand(".updatecontext 30")
	if match == nil || match.Command.Key != commandUpdateContext {
		t.Fatalf("expected .updatecontext 30 to match commandUpdateContext, got=%v", match)
	}
	if len(match.Groups) < 2 || match.Groups[1] != "30" {
		t.Fatalf("unexpected updatecontext groups: %#v", match.Groups)
	}

	match = svc.MatchCommand(".updatecontext15")
	if match == nil || match.Command.Key != commandUpdateContext {
		t.Fatalf("expected .updatecontext15 to match commandUpdateContext, got=%v", match)
	}
	if len(match.Groups) < 2 || match.Groups[1] != "15" {
		t.Fatalf("unexpected updatecontext15 groups: %#v", match.Groups)
	}

	match = svc.MatchCommand(".记一下 20")
	if match == nil || match.Command.Key != commandUpdateContext {
		t.Fatalf("expected .记一下 20 to match commandUpdateContext, got=%v", match)
	}
	if len(match.Groups) < 2 || match.Groups[1] != "20" {
		t.Fatalf("unexpected .记一下 20 groups: %#v", match.Groups)
	}

	match = svc.MatchCommand(".记一下5")
	if match == nil || match.Command.Key != commandUpdateContext {
		t.Fatalf("expected .记一下5 to match commandUpdateContext, got=%v", match)
	}
	if len(match.Groups) < 2 || match.Groups[1] != "5" {
		t.Fatalf("unexpected .记一下5 groups: %#v", match.Groups)
	}
}

func TestBuildNJKSystemPromptWithMemory(t *testing.T) {
	if got := buildNJKSystemPromptWithMemory("base", "   "); got != "base" {
		t.Fatalf("expected unchanged base prompt for empty memory, got=%q", got)
	}
	if got := buildNJKSystemPromptWithMemory("", "群友喜欢打游戏"); got != "以下是你目前记住的部分群聊背景（并非全部记忆）：\n群友喜欢打游戏" {
		t.Fatalf("unexpected prompt when base is empty: %q", got)
	}
	got := buildNJKSystemPromptWithMemory("基础人设", "群友喜欢打游戏")
	want := "基础人设\n\n以下是你目前记住的部分群聊背景（并非全部记忆）：\n群友喜欢打游戏"
	if got != want {
		t.Fatalf("unexpected merged prompt:\ngot:  %q\nwant: %q", got, want)
	}
}

func TestBuildGroupContextUpdatePrompt(t *testing.T) {
	gotEmpty := buildGroupContextUpdatePrompt("", []string{"甲: 你好"})
	if !strings.Contains(gotEmpty, "【当前群聊记忆】\n（无）") || !strings.Contains(gotEmpty, "甲: 你好") {
		t.Fatalf("unexpected prompt for empty current context: %q", gotEmpty)
	}

	gotExisting := buildGroupContextUpdatePrompt("旧记忆", []string{"甲: 晚上吃啥", "乙: 火锅"})
	if !strings.Contains(gotExisting, "【当前群聊记忆】\n旧记忆") || !strings.Contains(gotExisting, "乙: 火锅") {
		t.Fatalf("unexpected prompt for existing context: %q", gotExisting)
	}
}

func TestShouldRandomReplyRespectsTestMode(t *testing.T) {
	svc := NewService(config.Config{
		BotUserID:   "1558109748",
		BotNickname: "你居垦",
		TestMode:    true,
	}, nil, nil, nil, nil, nil)

	for i := 0; i < 200; i++ {
		if svc.ShouldRandomReply("123456") {
			t.Fatal("expected ShouldRandomReply to be false when TestMode is true")
		}
	}
}

func TestShouldRandomReplyRespectsProbabilityZeroGroupIDs(t *testing.T) {
	svc := NewService(config.Config{
		BotUserID:               "1558109748",
		BotNickname:             "你居垦",
		ProbabilityZeroGroupIDs: map[string]struct{}{"123456": {}},
	}, nil, nil, nil, nil, nil)

	for i := 0; i < 2000; i++ {
		if svc.ShouldRandomReply("123456") {
			t.Fatal("expected ShouldRandomReply to be false for probability zero group")
		}
	}
}
