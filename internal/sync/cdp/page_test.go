package cdp

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"nhooyr.io/websocket"
)

// openFakePage opens a session with a page that answers command n, counted from 1, with
// answer(n, expression), and does not answer if that is nil.
func openFakePage(t *testing.T, answer func(n int, expression string) any) *Session {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/json/list" {
			_ = json.NewEncoder(w).Encode([]map[string]any{{"type": "page", "url": "https://claude.ai/", "webSocketDebuggerUrl": "ws://" + r.Host + "/page"}})
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept websocket: %v", err)
			return
		}
		defer conn.Close(websocket.StatusNormalClosure, "")
		for n := 1; ; n++ {
			_, data, err := conn.Read(context.Background())
			if err != nil {
				return
			}
			var cmd struct {
				ID     int
				Params struct{ Expression string }
			}
			if err := json.Unmarshal(data, &cmd); err != nil {
				t.Errorf("decode command: %v", err)
				return
			}
			value := answer(n, cmd.Params.Expression)
			if value == nil {
				continue
			}
			data, _ = json.Marshal(map[string]any{"id": cmd.ID, "result": map[string]any{"result": map[string]any{"type": "object", "value": value}}})
			if err := conn.Write(context.Background(), websocket.MessageText, data); err != nil {
				return
			}
		}
	}))
	t.Cleanup(server.Close)
	session, err := Open(context.Background(), Options{Endpoint: server.URL, AllowedOrigins: []string{"https://claude.ai"}})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = session.conn.CloseNow() })
	return session
}

func TestSessionFetchWaitsUntilThePageHasLoaded(t *testing.T) {
	asked := 0
	session := openFakePage(t, func(n int, expression string) any {
		asked = n
		check := strings.Index(expression, "location.origin !== new URL(requestURL).origin")
		if check < 0 || check > strings.Index(expression, "await fetch(") {
			t.Errorf("the page does not check where it is before it fetches: %s", expression)
		}
		if n < 3 {
			return map[string]any{"elsewhere": true}
		}
		return map[string]any{"status": 200, "text": "[]"}
	})
	resp, err := session.Fetch(context.Background(), "https://claude.ai/api/organizations")
	if err != nil || resp.Status != 200 || asked != 3 {
		t.Fatalf("response %+v, err %v after %d questions, want the answer to the third", resp, err, asked)
	}
}

func TestSessionFetchGivesUp(t *testing.T) {
	for name, page := range map[string]struct {
		answer any
		want   string
	}{
		"the page never loads":   {map[string]any{"elsewhere": true}, "log in"},
		"the page never answers": {nil, "did not answer"},
	} {
		t.Run(name, func(t *testing.T) {
			session := openFakePage(t, func(int, string) any { return page.answer })
			session.loadWait, session.answerWait = 300*time.Millisecond, 600*time.Millisecond
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			_, err := session.Fetch(ctx, "https://claude.ai/api/organizations")
			if err == nil || ctx.Err() != nil || !strings.Contains(err.Error(), page.want) {
				t.Fatalf("err = %v, want one that says %q", err, page.want)
			}
		})
	}
}

func TestOpenGivesUpOnABrowserThatDoesNotAnswer(t *testing.T) {
	stop := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { <-stop }))
	defer server.Close()
	defer close(stop)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	_, err := open(ctx, Options{Endpoint: server.URL, AllowedOrigins: []string{"https://claude.ai"}}, 200*time.Millisecond)
	if err == nil || ctx.Err() != nil {
		t.Fatalf("err = %v, want an error soon", err)
	}
}

func TestSessionFetchNeedsTheAccessToken(t *testing.T) {
	for name, page := range map[string]struct {
		status int
		want   string
	}{
		"logged out":              {200, "log in"},
		"the token request fails": {429, "HTTP status 429"},
	} {
		t.Run(name, func(t *testing.T) {
			session := openFakePage(t, func(_ int, expression string) any {
				check := strings.Index(expression, "if (!token) {\n      return {noToken: true, status: authResponse.status};")
				if check < 0 || check > strings.Index(expression, "await fetch(\"https://") {
					t.Errorf("the page does not stop without a token: %s", expression)
				}
				return map[string]any{"noToken": true, "status": page.status}
			})
			_, err := session.FetchWithOptions(context.Background(), "https://claude.ai/api/organizations", FetchOptions{BearerTokenFromAuthSession: true})
			if err == nil || !strings.Contains(err.Error(), page.want) {
				t.Fatalf("err = %v, want one that says %q", err, page.want)
			}
		})
	}
}
