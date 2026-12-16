package service

import "testing"

func TestParseAIHistoryCount(t *testing.T) {
	for _, tc := range []struct {
		value  string
		want   int
		wantOK bool
	}{
		{"0", 0, true},
		{"100", 100, true},
		{"500", 500, true},
		{"501", 0, false},
		{"999999999999999999999999999999999999", 0, false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			got, ok := parseAIHistoryCount(tc.value)
			if got != tc.want || ok != tc.wantOK {
				t.Fatalf("parseAIHistoryCount(%q) = (%d, %v), want (%d, %v)", tc.value, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}
