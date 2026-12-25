package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"nhooyr.io/websocket"
)

const (
	defaultReadLimit = 50 * 1024 * 1024
	// Everything that waits for the browser has a limit, because a page can stop answering at any time.
	defaultOpenWait   = 30 * time.Second
	defaultLoadWait   = 30 * time.Second
	defaultAnswerWait = 2 * time.Minute
	loadPollInterval  = 100 * time.Millisecond
)

type Options struct {
	Endpoint       string
	HomeURL        string
	AllowedOrigins []string
	HTTPClient     *http.Client
}

type Session struct {
	conn           *websocket.Conn
	allowedOrigins []string
	nextID         int
	loadWait       time.Duration
	answerWait     time.Duration
}

type Response struct {
	Status int
	URL    string
	Body   []byte
}

type FetchOptions struct {
	BearerTokenFromAuthSession bool
}

type targetInfo struct {
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

type command struct {
	ID     int    `json:"id"`
	Method string `json:"method"`
	Params any    `json:"params,omitempty"`
}

type commandError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type runtimeEvaluateResponse struct {
	ID     int           `json:"id"`
	Result evalResult    `json:"result"`
	Error  *commandError `json:"error,omitempty"`
}

type evalResult struct {
	Result           remoteObject    `json:"result"`
	ExceptionDetails json.RawMessage `json:"exceptionDetails,omitempty"`
}

type remoteObject struct {
	Type  string          `json:"type"`
	Value json.RawMessage `json:"value,omitempty"`
}

type fetchValue struct {
	Elsewhere bool   `json:"elsewhere"` // the page is not at the site of the request, so nothing was fetched
	NoToken   bool   `json:"noToken"`   // the browser session has no access token, so nothing was fetched
	Status    int    `json:"status"`
	URL       string `json:"url"`
	Text      string `json:"text"`
}

func Open(ctx context.Context, opts Options) (*Session, error) {
	return open(ctx, opts, defaultOpenWait)
}

func open(ctx context.Context, opts Options, wait time.Duration) (*Session, error) {
	if strings.TrimSpace(opts.Endpoint) == "" {
		return nil, fmt.Errorf("CDP endpoint is required")
	}
	if len(opts.AllowedOrigins) == 0 {
		return nil, fmt.Errorf("at least one allowed origin is required")
	}
	httpClient := opts.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	wsURL, err := resolveWebSocketURL(ctx, httpClient, opts)
	if err != nil {
		return nil, err
	}
	conn, _, err := websocket.Dial(ctx, wsURL, &websocket.DialOptions{HTTPClient: httpClient})
	if err != nil {
		return nil, fmt.Errorf("connect CDP websocket: %w", withoutURL(err))
	}
	conn.SetReadLimit(defaultReadLimit)
	return &Session{conn: conn, allowedOrigins: normalizedOrigins(opts.AllowedOrigins), loadWait: defaultLoadWait, answerWait: defaultAnswerWait}, nil
}

func (s *Session) Close(status websocket.StatusCode, reason string) error {
	if s == nil || s.conn == nil {
		return nil
	}
	return s.conn.Close(status, reason)
}

func (s *Session) Fetch(ctx context.Context, requestURL string) (Response, error) {
	return s.FetchWithOptions(ctx, requestURL, FetchOptions{})
}

func (s *Session) FetchWithOptions(ctx context.Context, requestURL string, opts FetchOptions) (Response, error) {
	if s == nil || s.conn == nil {
		return Response{}, fmt.Errorf("CDP session is not open")
	}
	if !originAllowed(requestURL, s.allowedOrigins) {
		return Response{}, fmt.Errorf("refusing CDP fetch for origin outside provider allowlist")
	}
	urlLiteral, err := json.Marshal(requestURL)
	if err != nil {
		return Response{}, fmt.Errorf("encode fetch URL: %w", err)
	}
	authSessionLiteral, err := json.Marshal(opts.BearerTokenFromAuthSession)
	if err != nil {
		return Response{}, fmt.Errorf("encode fetch auth option: %w", err)
	}
	// A new tab is blank until the provider page has loaded, and a fetch from a blank page fails.
	expression := fmt.Sprintf(`(async () => {
  const requestURL = %s;
  if (location.origin !== new URL(requestURL).origin) {
    return {elsewhere: true};
  }
  const headers = {"accept": "application/json"};
  if (%s) {
    const authResponse = await fetch("/api/auth/session", {
      credentials: "include",
      headers: {"accept": "application/json"}
    });
    const auth = authResponse.ok ? await authResponse.json() : null;
    const token = auth && (auth.accessToken || auth.sessionToken);
    if (!token) {
      return {noToken: true, status: authResponse.status};
    }
    headers.Authorization = "Bearer " + token;
  }
  const response = await fetch(%s, {
    credentials: "include",
    headers
  });
  const text = await response.text();
  return {status: response.status, url: response.url, text};
})()`, string(urlLiteral), string(authSessionLiteral), string(urlLiteral))
	for deadline := time.Now().Add(s.loadWait); ; {
		value, err := s.evaluate(ctx, expression)
		if err != nil {
			return Response{}, err
		}
		if value.NoToken {
			// Without a token the provider answers with an empty list or 404, as if nothing was there.
			if value.Status < 200 || value.Status > 299 {
				return Response{}, fmt.Errorf("the request for the access token returned HTTP status %d", value.Status)
			}
			return Response{}, fmt.Errorf("the browser session has no access token; log in to the provider page and run sync again")
		}
		if !value.Elsewhere {
			return Response{Status: value.Status, URL: value.URL, Body: []byte(value.Text)}, nil
		}
		if time.Now().After(deadline) {
			return Response{}, fmt.Errorf("the provider page did not load within %s; check the browser, you may have to log in", s.loadWait)
		}
		select {
		case <-ctx.Done():
			return Response{}, ctx.Err()
		case <-time.After(loadPollInterval):
		}
	}
}

// evaluate runs an expression in the page and waits for its value.
func (s *Session) evaluate(ctx context.Context, expression string) (fetchValue, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, s.answerWait, fmt.Errorf("the provider page did not answer within %s", s.answerWait))
	defer cancel()
	s.nextID++
	id := s.nextID
	req := command{
		ID:     id,
		Method: "Runtime.evaluate",
		Params: map[string]any{
			"expression":    expression,
			"awaitPromise":  true,
			"returnByValue": true,
		},
	}
	data, err := json.Marshal(req)
	if err != nil {
		return fetchValue{}, fmt.Errorf("encode CDP command: %w", err)
	}
	if err := s.conn.Write(ctx, websocket.MessageText, data); err != nil {
		return fetchValue{}, fmt.Errorf("write CDP command: %w", err)
	}
	for {
		messageType, data, err := s.conn.Read(ctx)
		if err != nil {
			if ctx.Err() != nil {
				err = context.Cause(ctx)
			}
			return fetchValue{}, fmt.Errorf("read CDP response: %w", err)
		}
		if messageType != websocket.MessageText {
			continue
		}
		var resp runtimeEvaluateResponse
		if err := json.Unmarshal(data, &resp); err != nil {
			return fetchValue{}, fmt.Errorf("decode CDP response: %w", err)
		}
		if resp.ID != id {
			continue
		}
		if resp.Error != nil {
			return fetchValue{}, fmt.Errorf("CDP Runtime.evaluate failed: %s", resp.Error.Message)
		}
		if len(resp.Result.ExceptionDetails) > 0 {
			return fetchValue{}, fmt.Errorf("CDP Runtime.evaluate raised a page exception")
		}
		var value fetchValue
		if len(resp.Result.Result.Value) == 0 {
			return fetchValue{}, fmt.Errorf("CDP fetch returned no value")
		}
		if err := json.Unmarshal(resp.Result.Result.Value, &value); err != nil {
			return fetchValue{}, fmt.Errorf("decode CDP fetch value: %w", err)
		}
		return value, nil
	}
}

// withoutURL returns the cause of a failed request. A browser URL can hold a password or a token.
func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

func resolveWebSocketURL(ctx context.Context, httpClient *http.Client, opts Options) (string, error) {
	parsed, err := url.Parse(opts.Endpoint)
	if err != nil {
		return "", fmt.Errorf("CDP endpoint is not a valid URL")
	}
	switch parsed.Scheme {
	case "ws", "wss":
		return parsed.String(), nil
	case "http", "https":
	default:
		return "", fmt.Errorf("CDP endpoint must use http, https, ws, or wss")
	}
	targets, err := listTargets(ctx, httpClient, parsed)
	if err != nil {
		return "", err
	}
	origins := normalizedOrigins(opts.AllowedOrigins)
	for _, target := range targets {
		if target.Type == "page" && target.WebSocketDebuggerURL != "" && originAllowed(target.URL, origins) {
			return target.WebSocketDebuggerURL, nil
		}
	}
	if strings.TrimSpace(opts.HomeURL) == "" {
		return "", fmt.Errorf("no provider page target found in CDP browser")
	}
	opened, err := openTarget(ctx, httpClient, parsed, opts.HomeURL)
	if err != nil {
		return "", err
	}
	if opened.URL != "" && !originAllowed(opened.URL, origins) {
		return "", fmt.Errorf("refusing CDP target for origin outside provider allowlist")
	}
	if opened.WebSocketDebuggerURL != "" {
		return opened.WebSocketDebuggerURL, nil
	}
	targets, err = listTargets(ctx, httpClient, parsed)
	if err != nil {
		return "", err
	}
	for _, target := range targets {
		if target.Type == "page" && target.WebSocketDebuggerURL != "" && originAllowed(target.URL, origins) {
			return target.WebSocketDebuggerURL, nil
		}
	}
	return "", fmt.Errorf("no attachable provider page target found in CDP browser")
}

func listTargets(ctx context.Context, httpClient *http.Client, endpoint *url.URL) ([]targetInfo, error) {
	listURL := *endpoint
	listURL.Path = "/json/list"
	listURL.RawQuery = ""
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, listURL.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("list CDP targets: %w", withoutURL(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("list CDP targets returned HTTP status %d", resp.StatusCode)
	}
	var targets []targetInfo
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return nil, fmt.Errorf("decode CDP targets: %w", err)
	}
	return targets, nil
}

func openTarget(ctx context.Context, httpClient *http.Client, endpoint *url.URL, homeURL string) (targetInfo, error) {
	openURL := *endpoint
	openURL.Path = "/json/new"
	openURL.RawQuery = url.QueryEscape(homeURL)
	for _, method := range []string{http.MethodPut, http.MethodGet} {
		req, err := http.NewRequestWithContext(ctx, method, openURL.String(), nil)
		if err != nil {
			return targetInfo{}, err
		}
		resp, err := httpClient.Do(req)
		if err != nil {
			return targetInfo{}, fmt.Errorf("open CDP target: %w", withoutURL(err))
		}
		if resp.StatusCode == http.StatusMethodNotAllowed && method == http.MethodPut {
			_ = resp.Body.Close()
			continue
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			_ = resp.Body.Close()
			return targetInfo{}, fmt.Errorf("open CDP target returned HTTP status %d", resp.StatusCode)
		}
		var target targetInfo
		decodeErr := json.NewDecoder(resp.Body).Decode(&target)
		_ = resp.Body.Close()
		if decodeErr != nil {
			return targetInfo{}, fmt.Errorf("decode opened CDP target: %w", decodeErr)
		}
		return target, nil
	}
	return targetInfo{}, fmt.Errorf("open CDP target failed")
}

func normalizedOrigins(origins []string) []string {
	out := make([]string, 0, len(origins))
	for _, raw := range origins {
		origin := originOf(raw)
		if origin != "" {
			out = append(out, origin)
		}
	}
	return out
}

func originAllowed(raw string, origins []string) bool {
	origin := originOf(raw)
	if origin == "" {
		return false
	}
	for _, allowed := range origins {
		if origin == allowed {
			return true
		}
	}
	return false
}

func originOf(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.OmitHost || parsed.Opaque != "" || parsed.User != nil {
		return ""
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return ""
	}
	return parsed.Scheme + "://" + parsed.Host
}
