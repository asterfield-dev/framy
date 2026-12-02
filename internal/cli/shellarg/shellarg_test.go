// SPDX-License-Identifier: Apache-2.0
package shellarg

import "testing"

func TestQuote(t *testing.T) {
	for _, c := range []struct{ in, posix, ps string }{
		{"wan-3.0", "wan-3.0", "wan-3.0"},
		{"--aspect=16:9", "--aspect=16:9", "--aspect=16:9"},
		{"@123", "@123", "'@123'"},
		{"a,b", "a,b", "'a,b'"},
		{"", "''", "''"},
		{"a red fox", "'a red fox'", "'a red fox'"},
		{"it's", `'it'\''s'`, "'it''s'"},
		{"it\u2019s", "'it\u2019s'", "'it\u2019\u2019s'"},
		{"$HOME `x` \"q\"", "'$HOME `x` \"q\"'", "'$HOME `x` \"q\"'"},
		{"-1 degrees", "'-1 degrees'", "'-1 degrees'"},
		{"--", "--", "'--'"},
		{"--model", "--model", "--model"},
		{"C:\\Users\\a b", "'C:\\Users\\a b'", "'C:\\Users\\a b'"},
	} {
		if got := Quote("linux", c.in); got != c.posix {
			t.Errorf("posix %q: %s, want %s", c.in, got, c.posix)
		}
		if got := Quote("windows", c.in); got != c.ps {
			t.Errorf("powershell %q: %s, want %s", c.in, got, c.ps)
		}
	}
	if got := Join("darwin", []string{"quote", "a fox", "--model", "wan-3.0"}); got != "quote 'a fox' --model wan-3.0" {
		t.Errorf("join %s", got)
	}
	// The end of the flags before a prompt that starts with -.
	args := []string{"quote", "--model", "wan-3.0", "--", "-1 degrees"}
	if got := Join("windows", args); got != "quote --model wan-3.0 '--' '-1 degrees'" {
		t.Errorf("powershell join %s", got)
	}
	if got := Join("linux", args); got != "quote --model wan-3.0 -- '-1 degrees'" {
		t.Errorf("posix join %s", got)
	}
}
