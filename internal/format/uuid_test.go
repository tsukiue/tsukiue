package format

import "testing"

func TestShortUUID(t *testing.T) {
	tests := []struct {
		name string
		in   string
		want string
	}{
		{name: "standard uuid", in: "550e8400-e29b-41d4-a716-446655440000", want: "550e8400-e"},
		{name: "exact 10 chars", in: "0123456789", want: "0123456789"},
		{name: "shorter than 10 chars", in: "ab", want: "ab"},
		{name: "empty", in: "", want: ""},
		{name: "multibyte runes", in: "一二三四五六七八九十甲", want: "一二三四五六七八九十"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ShortUUID(tt.in); got != tt.want {
				t.Errorf("ShortUUID(%q) = %q, want %q", tt.in, got, tt.want)
			}
		})
	}
}
