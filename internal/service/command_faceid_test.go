package service

import (
	"testing"

	"njk_go/internal/config"
	"njk_go/internal/dal/model"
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
