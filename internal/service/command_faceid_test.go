package service

import (
	"context"
	"testing"

	"njk_go/internal/config"
	"njk_go/internal/dal/model"
	"njk_go/internal/napcat"
)

func TestMatchCommandFaceIDTagVariants(t *testing.T) {
	svc := NewService(config.Config{
		BotUserID:   "1558109748",
		BotNickname: "你居垦",
	}, nil, nil, nil, nil, nil)

	cases := []struct {
		input   string
		wantKey commandKey
		matched bool
	}{
		{".faceid 12", commandFaceID, true},
		{".faceid 1-5", commandFaceID, true},
		{"[CQ:reply,id=999].faceid 38", commandFaceID, true},
		{"[CQ:reply,id=999][CQ:at,qq=12345] .faceid 38-40", commandFaceID, true},
		{"[CQ:reply,id=999] .faceid 12 tag", "", false},
		{".faceid 12 tag", commandFaceIDTag, true},
		{".faceid12tag", commandFaceIDTag, true},
		{".faceid 1-5 tag", commandFaceIDTag, true},
		{".faceid 1 - 5 tag", commandFaceIDTag, true},
		{".faceid 12 add tag 开心 微笑", commandFaceIDAddTag, true},
		{".faceid12addtag 开心 微笑", commandFaceIDAddTag, true},
		{".faceid 12 add   tag   开心", commandFaceIDAddTag, true},
		{".faceid 12 add tag开心", commandFaceIDAddTag, true},
		{".faceid12addtag开心 微笑", commandFaceIDAddTag, true},
		{".faceid 12 delete tag", commandFaceIDDeleteTag, true},
		{".faceid12deletetag", commandFaceIDDeleteTag, true},
		{".faceid 12 delete   tag", commandFaceIDDeleteTag, true},
		{".searchface 开心", commandSearchFace, true},
		{".searchface开心 微笑", commandSearchFace, true},
		{".SEARCHFACE   点赞   赞同", commandSearchFace, true},
		{".searchface", "", false},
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
	}
}

func TestFormatFacesWithTagsCQ(t *testing.T) {
	tag1 := "微笑 开心"
	empty := ""
	tag3 := "惊讶"
	faces := []model.Face{
		{FaceID: "1", Tags: &tag1},
		{FaceID: "2", Tags: nil},
		{FaceID: "3", Tags: &empty},
		{FaceID: "14", Tags: &tag3},
	}

	got := formatFacesWithTagsCQ(faces)
	want := "1[CQ:face,id=1] 微笑 开心，2[CQ:face,id=2]，3[CQ:face,id=3]，14[CQ:face,id=14] 惊讶"
	if got != want {
		t.Fatalf("formatFacesWithTagsCQ:\ngot =%q\nwant=%q", got, want)
	}

	if single := formatSingleFaceWithTagCQ("1", tag1); single != "1[CQ:face,id=1] 微笑 开心" {
		t.Fatalf("unexpected single with tag: %q", single)
	}
	if single := formatSingleFaceWithTagCQ("2", ""); single != "2[CQ:face,id=2]" {
		t.Fatalf("unexpected single without tag: %q", single)
	}
}

func TestFaceIDWithReplyLikesRepliedMessage(t *testing.T) {
	svc := NewService(config.Config{
		BotUserID:   "1558109748",
		BotNickname: "你居垦",
	}, nil, nil, nil, nil, nil)

	event := &napcat.GroupMessageEvent{
		GroupID:    "10001",
		MessageID:  "20002",
		RawMessage: "[CQ:reply,id=99999][CQ:at,qq=111] .faceid 38",
		Message: napcat.MessagePayload{
			Segments: []napcat.MessageSegment{
				napcat.NewReplySegment("99999"),
				napcat.NewTextSegment(".faceid 38"),
			},
		},
	}

	match := svc.MatchCommand(event.RawMessage)
	if match == nil || match.Command.Key != commandFaceID {
		t.Fatalf("expected commandFaceID match, got %#v", match)
	}

	cmdCtx := CommandContextFromGroupMessageEvent(event)
	if cmdCtx.ReplyID != "99999" {
		t.Fatalf("expected ReplyID=99999, got %q", cmdCtx.ReplyID)
	}

	action, err := svc.ExecuteCommand(context.Background(), cmdCtx, match)
	if err != nil {
		t.Fatalf("ExecuteCommand failed: %v", err)
	}
	if action == nil {
		t.Fatal("expected non-nil action")
	}
	if action.EmojiLikeMessageID != "99999" {
		t.Fatalf("expected EmojiLikeMessageID=99999, got %q", action.EmojiLikeMessageID)
	}
	if len(action.EmojiLikeIDs) != 1 || action.EmojiLikeIDs[0] != "38" {
		t.Fatalf("unexpected EmojiLikeIDs: %#v", action.EmojiLikeIDs)
	}
	if len(action.Segments) != 1 || action.Segments[0].Type != napcat.SegmentTypeFace || action.Segments[0].Data.ID != "38" {
		t.Fatalf("expected single new face segment without reply, got %#v", action.Segments)
	}
}
