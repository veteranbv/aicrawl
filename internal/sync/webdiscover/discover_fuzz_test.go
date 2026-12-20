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
	f.Add("chatgpt", `[{"request":{"method":"GET","url":"https://user:pass@chatgpt.com/backend-api/conversation/conv-secret-123?access_token=secret-token#frag"}}]`, "chatgpt", "conversation")
	f.Add("claude", `[{"request":{"method":"GET","url":"https://claude.ai/api/organizations/org-secret/chat_conversations?limit=20&token=secret-token#top"}}]`, "claude", "chat_conversations")
	f.Add("claude", `[{"request":{"method":"GET","url":"https://claude.ai/api/organizations/org-secret/chat_conversations/conv-secret-123?foo=bar"}}]`, "organizations", "conv-secret-123")
	f.Add("chatgpt", `{}`, "tok", "cid")
	f.Add("claude", `[{"url":"https://example.invalid/chat_conversations/123"}]`, "tok", "123")

	f.Fuzz(func(t *testing.T, provider, rawJSON, secretToken, secretID string) {
		if len(rawJSON) > 32*1024 || len(secretToken) > 1024 || len(secretID) > 1024 {
			return
		}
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

		// Construct a structured capture embedding distinct markers (prefixed so
		// they cannot collide with fixed provider hosts or route segments) in
		// query, fragment, userinfo, headers, and path ID segments.
		cleanSecret := sanitizeTokenFragment(secretToken, "tok99")
		cleanID := sanitizeTokenFragment(secretID, "cid88")
		secretMarker := "sec9x_" + cleanSecret
		idMarker := "id9x_" + cleanID

		var listURL, detailURL, wantListURL, wantDetailURL string
		if provider == "chatgpt" {
			listURL = "https://user:" + secretMarker + "@chatgpt.com/backend-api/conversations?token=" + secretMarker + "#" + secretMarker
			detailURL = "https://user:" + secretMarker + "@chatgpt.com/backend-api/conversation/" + idMarker + "?token=" + secretMarker + "#" + secretMarker
			wantListURL = "https://chatgpt.com/backend-api/conversations"
			wantDetailURL = "https://chatgpt.com/backend-api/conversation/:id"
		} else {
			listURL = "https://user:" + secretMarker + "@claude.ai/api/organizations/" + idMarker + "/chat_conversations?token=" + secretMarker + "#" + secretMarker
			detailURL = "https://user:" + secretMarker + "@claude.ai/api/organizations/" + idMarker + "/chat_conversations/" + idMarker + "?token=" + secretMarker + "#" + secretMarker
			wantListURL = "https://claude.ai/api/organizations/:organization_id/chat_conversations"
			wantDetailURL = "https://claude.ai/api/organizations/:organization_id/chat_conversations/:id"
		}
		captureBytes, err := json.Marshal([]map[string]any{
			{"request": map[string]any{"method": "GET", "url": listURL, "headers": map[string]string{"authorization": "Bearer " + secretMarker}}, "response": map[string]any{"status": 200}},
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
		if len(report.ListEndpoints) != 1 || report.ListEndpoints[0].URL != wantListURL {
			t.Fatalf("list endpoints = %+v, want single sanitized URL %q", report.ListEndpoints, wantListURL)
		}
		if len(report.DetailEndpoints) != 1 || report.DetailEndpoints[0].URL != wantDetailURL {
			t.Fatalf("detail endpoints = %+v, want single sanitized URL %q", report.DetailEndpoints, wantDetailURL)
		}
		for _, ep := range append(append([]Endpoint(nil), report.ListEndpoints...), report.DetailEndpoints...) {
			if strings.Contains(ep.URL, secretMarker) {
				t.Fatalf("sanitized endpoint URL leaked query/userinfo/fragment secret %q: %q", secretMarker, ep.URL)
			}
			if strings.Contains(ep.URL, idMarker) {
				t.Fatalf("sanitized endpoint URL leaked conversation/org ID %q: %q", idMarker, ep.URL)
			}
		}
	})
}

func sanitizeTokenFragment(raw, fallback string) string {
	cleaned := strings.Map(func(r rune) rune {
		if ('a' <= r && r <= 'z') || ('A' <= r && r <= 'Z') || ('0' <= r && r <= '9') || r == '-' || r == '_' {
			return r
		}
		return -1
	}, raw)
	if len(cleaned) > 64 {
		cleaned = cleaned[:64]
	}
	if cleaned == "" {
		return fallback
	}
	return cleaned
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
