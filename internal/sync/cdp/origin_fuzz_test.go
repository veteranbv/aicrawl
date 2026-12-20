package cdp

import (
	"net/url"
	"testing"
)

func FuzzOriginAllowed(f *testing.F) {
	f.Add("https://chatgpt.com/backend-api/conversations")
	f.Add("https://chat.openai.com/backend-api/conversations")
	f.Add("https://attacker@chatgpt.com/backend-api/conversations")
	f.Add("https://user:pass@chatgpt.com/backend-api/conversations")
	f.Add("https://chatgpt.com.evil.example/backend-api/conversations")
	f.Add("http://chatgpt.com/backend-api/conversations")
	f.Add("javascript://chatgpt.com/%0aalert(1)")
	f.Add("file://chatgpt.com/etc/passwd")
	f.Add("ws://chatgpt.com/devtools")
	f.Add("https://chatgpt.com:443/backend-api/conversations")
	f.Add("https://chatgpt.com@evil.example/api")
	f.Add("")

	allowed := normalizedOrigins([]string{"https://chatgpt.com", "https://chat.openai.com"})

	f.Fuzz(func(t *testing.T, rawURL string) {
		if len(rawURL) > 4096 {
			return
		}
		ok := originAllowed(rawURL, allowed)
		if !ok {
			return
		}
		parsed, err := url.Parse(rawURL)
		if err != nil {
			t.Fatalf("originAllowed accepted unparseable URL %q: %v", rawURL, err)
		}
		if parsed.Scheme != "https" {
			t.Fatalf("originAllowed accepted non-https scheme %q in %q", parsed.Scheme, rawURL)
		}
		if parsed.User != nil {
			t.Fatalf("originAllowed accepted URL with embedded userinfo %q", rawURL)
		}
		if parsed.Opaque != "" || parsed.OmitHost || parsed.Host == "" {
			t.Fatalf("originAllowed accepted opaque or hostless URL %q", rawURL)
		}
		if parsed.Host != "chatgpt.com" && parsed.Host != "chat.openai.com" {
			t.Fatalf("originAllowed accepted host %q outside allowlist in %q", parsed.Host, rawURL)
		}

		// Monotonicity: injecting userinfo into an allowed URL must always be rejected.
		withUser := parsed.Scheme + "://evil@" + parsed.Host + parsed.RequestURI()
		if originAllowed(withUser, allowed) {
			t.Fatalf("originAllowed accepted userinfo-wrapped URL %q", withUser)
		}
		// Lookalike suffix host must always be rejected.
		withSuffix := parsed.Scheme + "://" + parsed.Host + ".evil.example" + parsed.RequestURI()
		if originAllowed(withSuffix, allowed) {
			t.Fatalf("originAllowed accepted suffix-spoofed host URL %q", withSuffix)
		}
	})
}
