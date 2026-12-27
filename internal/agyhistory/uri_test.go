package agyhistory

import "testing"

func TestFirstFileURIWalksNestedMessages(t *testing.T) {
	// str is a field-1 string; msg wraps payload in a field-2 message.
	str := func(s string) []byte { return append([]byte{0x0a, byte(len(s))}, s...) }
	msg := func(payload []byte) []byte { return append([]byte{0x12, byte(len(payload))}, payload...) }
	join := func(parts ...[]byte) []byte {
		var b []byte
		for _, part := range parts {
			b = append(b, part...)
		}
		return b
	}

	deep := str("file:///work/deep")
	for level := 0; level < 8; level++ {
		deep = msg(deep)
	}
	cases := []struct {
		name string
		blob []byte
		want string
	}{
		{"top-level string", str("file:///work/app"), "/work/app"},
		{"nested message", msg(str("file:///work/deep")), "/work/deep"},
		{"after another scheme", join(str("https://example.com/x"), str("file:///work/b")), "/work/b"},
		{"after unrelated text", join(str("a note"), str("file:///work/c")), "/work/c"},
		{"after other wire types", join([]byte{0x08, 0x96, 0x01}, // varint
			[]byte{0x11, 1, 2, 3, 4, 5, 6, 7, 8}, // 64-bit
			[]byte{0x15, 1, 2, 3, 4},             // 32-bit
			str("file:///work/d")), "/work/d"},
		{"eight levels deep", deep, "/work/deep"},
		{"too deep", msg(deep), ""},
		{"truncated tag", []byte{0x0a}, ""},
		{"truncated payload", []byte{0x0a, 0x05, 'f', 'i'}, ""},
		{"field zero", []byte{0x00}, ""},
		{"unterminated group", []byte{0x0b}, ""},
		{"overlong varint", []byte{0x08, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x80, 0x01}, ""},
		{"empty", nil, ""},
	}
	for _, c := range cases {
		if got := firstFileURI(c.blob, 8); got != c.want {
			t.Errorf("%s: firstFileURI = %q, want %q", c.name, got, c.want)
		}
	}
}
