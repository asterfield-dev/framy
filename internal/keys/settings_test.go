// SPDX-License-Identifier: Apache-2.0
package keys

import "testing"

func TestSettingsURLOpensTheSettingsAtTheKey(t *testing.T) {
	for _, c := range []struct{ site, provider, want string }{
		{"https://framy.asterfield.dev", "openrouter", "https://framy.asterfield.dev/?settings=openrouter"},
		{"https://framy.asterfield.dev/", "gemini", "https://framy.asterfield.dev/?settings=gemini"},
		{"https://framy.asterfield.dev/?lang=uk", "openai", "https://framy.asterfield.dev/?lang=uk&settings=openai"},
		{"https://framy.asterfield.dev", "someone", "https://framy.asterfield.dev/?settings="},
		{"", "openrouter", ""},
	} {
		if got := SettingsURL(c.site, c.provider); got != c.want {
			t.Errorf("SettingsURL(%q, %q) = %q, want %q", c.site, c.provider, got, c.want)
		}
	}
}
