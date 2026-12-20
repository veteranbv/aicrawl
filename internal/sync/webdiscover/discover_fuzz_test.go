package webdiscover

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/openclaw/aicrawl/internal/sync/browser"
)

func FuzzDiscoverRedaction(f *testing.F) {
	f.Add("chatgpt", `[{"request":{"method":"GET","url":"https://chatgpt.com/backend-api/conversations?"}}]`, "secret-token", "conv-secret-123")
	f.Add("chatgpt", `[{"request":{"method":"GET","url":"https://user:pass@chatgpt.com/backend-api/conversation/conv-secret-123?access_token=secret-token#frag"}}]`, "secret-token", "conv-secret-123")
	f.Add("claude", `[{"request":{"method":"GET","url":"https://claude.ai/api/organizations/org-secret/chat_conversations?limit=20&token=secret-token#top"}}]`, "secret-token", "org-secret")
	f.Add("claude", `[{"request":{"method":"GET","url":"https://claude.ai/api/organizations/org-secret/chat_conversations/conv-secret-123?foo=bar"}}]`, "bar", "conv-secret-123")
	f.Add("chatgpt", `{}`, "tok", "cid")
	f.Add("claude", `[{"url":"https://example.invalid/chat_conversations/123"}]`, "tok", "123")

	f.Fuzz(func(t *testing.T, provider, rawJSON, secretToken, secretID string) {
		if provider != "chatgpt" && provider != "claude" {
			if len(provider)%2 == 0 {
				provider = "chatgpt"
			} else {
				provider = "claude"
			}
		}
		spec, err := browser.Provider(provider)
		if err != nil {
			t.Fatalf("browser.Provider(%q): %v", provider, err)
		}

		// Exercise arbitrary JSON input for crash-freedom and URL/state invariants.
		if report, err := Discover(provider, strings.NewReader(rawJSON)); err == nil {
			assertDiscoverReportInvariants(t, spec, report)
		}

		// Also construct a structured capture embedding fuzzed secrets in query,
		// fragment, userinfo, headers, and path ID segments to prove redaction holds.
		cleanSecret := strings.Map(func(r rune) rune {
			if ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || ('0' <= r && r <= '9') || r == '-' || r == '_' {
				return r
			}
			return -1
		}, secretToken)
		cleanID := strings.Map(func(r rune) rune {
			if ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || ('0' <= r && r <= '9') || r == '-' || r == '_' {
				return r
			}
			return -1
		}, secretID)
		if len(cleanSecret) < 6 {
			cleanSecret = "tokensecret99"
		}
		if len(cleanID) < 6 {
			cleanID = "convidsecret88"
		}

		var listURL, detailURL string
		if provider == "chatgpt" {
			listURL = "https://user:" + cleanSecret + "@chatgpt.com/backend-api/conversations?token=" + cleanSecret + "#" + cleanSecret
			detailURL = "https://user:" + cleanSecret + "@chatgpt.com/backend-api/conversation/" + cleanID + "?token=" + cleanSecret + "#" + cleanSecret
		} else {
			listURL = "https://user:" + cleanSecret + "@claude.ai/api/organizations/" + cleanID + "/chat_conversations?token=" + cleanSecret + "#" + cleanSecret
			detailURL = "https://user:" + cleanSecret + "@claude.ai/api/organizations/" + cleanID + "/chat_conversations/" + cleanID + "?token=" + cleanSecret + "#" + cleanSecret
		}
		captureBytes, err := json.Marshal([]map[string]any{
			{"request": map[string]any{"method": "GET", "url": listURL, "headers": map[string]string{"authorization": "Bearer " + cleanSecret}}, "response": map[string]any{"status": 200}},
			{"request": map[string]any{"method": "GET", "url": detailURL}, "response": map[string]any{"status": 200}},
		})
		if err != nil {
			t.Fatalf("marshal capture: %v", err)
		}
		report, err := Discover(provider, strings.NewReader(string(captureBytes)))
		if err != nil {
			t.Fatalf("Discover structured capture: %v", err)
		}
		assertDiscoverReportInvariants(t, spec, report)
		if report.State != "matched" {
			t.Fatalf("structured capture state = %q, want matched", report.State)
		}
		for _, ep := range append(append([]Endpoint(nil), report.ListEndpoints...), report.DetailEndpoints...) {
			if strings.Contains(ep.URL, cleanSecret) {
				t.Fatalf("sanitized endpoint URL leaked query/userinfo/fragment secret %q: %q", cleanSecret, ep.URL)
			}
			if ep.Kind == "detail" && strings.Contains(ep.URL, cleanID) {
				t.Fatalf("sanitized detail endpoint URL leaked conversation/org ID %q: %q", cleanID, ep.URL)
			}
			if provider == "claude" && strings.Contains(ep.URL, cleanID) {
				t.Fatalf("sanitized Claude endpoint URL leaked org ID %q: %q", cleanID, ep.URL)
			}
		}
	})
}

func assertDiscoverReportInvariants(t *testing.T, spec browser.ProviderSpec, report Report) {
	t.Helper()
	switch {
	case report.RequestsScanned == 0:
		if report.State != "empty" {
			t.Fatalf("state = %q for 0 requests, want empty", report.State)
		}
	case len(report.ListEndpoints) > 0 && len(report.DetailEndpoints) > 0:
		if report.State != "matched" {
			t.Fatalf("state = %q with list & detail endpoints, want matched", report.State)
		}
	case len(report.ListEndpoints) > 0 || len(report.DetailEndpoints) > 0:
		if report.State != "partial" {
			t.Fatalf("state = %q with partial endpoints, want partial", report.State)
		}
	case report.ProviderRequests > 0:
		if report.State != "stale" {
			t.Fatalf("state = %q with provider requests only, want stale", report.State)
		}
	default:
		if report.State != "missing" {
			t.Fatalf("state = %q with no provider requests, want missing", report.State)
		}
	}

	allEndpoints := append(append([]Endpoint(nil), report.ListEndpoints...), report.DetailEndpoints...)
	for _, ep := range allEndpoints {
		if strings.ContainsAny(ep.URL, "?#@") {
			t.Fatalf("sanitized endpoint URL %q retained query, fragment, or userinfo delimiter", ep.URL)
		}
		parsed, err := url.Parse(ep.URL)
		if err != nil {
			t.Fatalf("sanitized endpoint URL %q failed url.Parse: %v", ep.URL, err)
		}
		if parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.RawFragment != "" || parsed.User != nil {
			t.Fatalf("sanitized endpoint URL %q retained query/fragment/user fields: %+v", ep.URL, parsed)
		}
		origin := parsed.Scheme + "://" + parsed.Host
		matchedOrigin := false
		for _, allowed := range spec.Origins {
			if origin == allowed {
				matchedOrigin = true
				break
			}
		}
		if !matchedOrigin {
			t.Fatalf("sanitized endpoint URL %q is outside allowed origins %v", ep.URL, spec.Origins)
		}
	}
}
