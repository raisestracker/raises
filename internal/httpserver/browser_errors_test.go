package httpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/raisestracker/raises/internal/inbox"
)

type browserFixture struct {
	s       *Server
	store   *inbox.Store
	agent   string
	project string
	key     inbox.BrowserKey
	userID  int64
}

func newBrowserFixture(t *testing.T) browserFixture {
	t.Helper()
	ctx := context.Background()
	store, err := inbox.Open(filepath.Join(t.TempDir(), "raises.db"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	user, err := store.UpsertGitHubUser(ctx, 7, "owner", "", "")
	if err != nil {
		t.Fatal(err)
	}
	agent, _, err := store.CreateAgentKey(ctx, user.ID, "agent")
	if err != nil {
		t.Fatal(err)
	}
	project, _, _, err := store.CreateProjectWithToken(ctx, user.ID, "FloraWord", "floraword")
	if err != nil {
		t.Fatal(err)
	}
	s := NewWithConfig(store, slog.New(slog.NewTextHandler(io.Discard, nil)), 1<<20, Config{})
	f := browserFixture{s: s, store: store, agent: agent, project: project.ID, userID: user.ID}
	rec := f.do(t, http.MethodPost, "/v1/projects/"+project.ID+"/browser-keys", `{"origins":["https://floraword.com"]}`, map[string]string{"Authorization": "Bearer " + agent})
	if rec.Code != http.StatusCreated {
		t.Fatalf("create key = %d %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &f.key); err != nil || f.key.Key == "" {
		t.Fatalf("key response %s: %v", rec.Body, err)
	}
	return f
}

func (f browserFixture) do(t *testing.T, method, target, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	req.RemoteAddr = "203.0.113.9:1234"
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(rec, req)
	return rec
}

func (f browserFixture) report(t *testing.T, origin, remote, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/v1/browser/errors?key="+f.key.Key, strings.NewReader(body))
	req.RemoteAddr = remote
	req.Header.Set("Content-Type", "text/plain;charset=UTF-8")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	f.s.Handler().ServeHTTP(rec, req)
	return rec
}

const sampleBrowserReport = `{"kind":"unhandledrejection","name":"TypeError","message":"soundEngine.playInvalidWord is not a function","stack":"TypeError: soundEngine.playInvalidWord is not a function\n    at submit (https://floraword.com/app.js?v=abc:1:2345)","path":"/play?code=INVITE123","release":"v1","ua":"Mozilla/5.0","cookies":"session=leak","url":"https://floraword.com/play?code=INVITE123"}`

func TestBrowserErrorStoredGroupedAndScrubbed(t *testing.T) {
	f := newBrowserFixture(t)
	rec := f.report(t, "https://floraword.com", "203.0.113.9:1", sampleBrowserReport)
	if rec.Code != http.StatusAccepted || rec.Header().Get("Access-Control-Allow-Origin") != "https://floraword.com" {
		t.Fatalf("report = %d acao=%q %s", rec.Code, rec.Header().Get("Access-Control-Allow-Origin"), rec.Body)
	}
	// Next release: new ?v= and new column, same bug.
	next := strings.ReplaceAll(strings.ReplaceAll(sampleBrowserReport, "v=abc:1:2345", "v=def:1:9999"), `"release":"v1"`, `"release":"v2"`)
	if rec := f.report(t, "https://floraword.com", "203.0.113.10:1", next); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), "grouped") {
		t.Fatalf("second report = %d %s", rec.Code, rec.Body)
	}
	groups, err := f.store.ListForUser(context.Background(), f.userID, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(groups) != 1 || groups[0].Count != 2 || groups[0].Env != inbox.BrowserEnv || groups[0].LastRevision != "v2" {
		t.Fatalf("groups = %+v", groups)
	}
	notices, err := f.store.NoticesForUser(context.Background(), f.userID, groups[0].ID, 5)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(notices)
	for _, leak := range []string{"INVITE123", "session=leak", "v=abc", "v=def", "?code"} {
		if strings.Contains(string(raw), leak) {
			t.Fatalf("stored notice contains %q: %s", leak, raw)
		}
	}
	if !strings.Contains(string(raw), `"path":"/play"`) {
		t.Fatalf("path missing: %s", raw)
	}
}

func TestBrowserErrorWrongOriginRejected(t *testing.T) {
	f := newBrowserFixture(t)
	for _, origin := range []string{"", "https://evil.example", "http://floraword.com", "https://floraword.com.evil.example", "null"} {
		rec := f.report(t, origin, "203.0.113.9:1", sampleBrowserReport)
		if rec.Code != http.StatusForbidden || rec.Header().Get("Access-Control-Allow-Origin") != "" {
			t.Fatalf("origin %q = %d acao=%q", origin, rec.Code, rec.Header().Get("Access-Control-Allow-Origin"))
		}
	}
	pre := f.do(t, http.MethodOptions, "/v1/browser/errors?key="+f.key.Key, "", map[string]string{"Origin": "https://evil.example", "Access-Control-Request-Method": "POST"})
	if pre.Code != http.StatusForbidden || pre.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatalf("evil preflight = %d", pre.Code)
	}
	pre = f.do(t, http.MethodOptions, "/v1/browser/errors?key="+f.key.Key, "", map[string]string{"Origin": "https://floraword.com", "Access-Control-Request-Method": "POST"})
	if pre.Code != http.StatusNoContent || pre.Header().Get("Access-Control-Allow-Origin") != "https://floraword.com" {
		t.Fatalf("good preflight = %d %v", pre.Code, pre.Header())
	}
}

func TestBrowserErrorRevokedAndUnknownKeys(t *testing.T) {
	f := newBrowserFixture(t)
	rec := f.do(t, http.MethodPost, "/v1/projects/"+f.project+"/browser-keys/"+f.key.ID+"/revoke", "", map[string]string{"Authorization": "Bearer " + f.agent})
	if rec.Code != http.StatusNoContent {
		t.Fatalf("revoke = %d %s", rec.Code, rec.Body)
	}
	if rec := f.report(t, "https://floraword.com", "203.0.113.9:1", sampleBrowserReport); rec.Code != http.StatusUnauthorized {
		t.Fatalf("revoked key = %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/browser/errors?key=raises_browser_nope", strings.NewReader(sampleBrowserReport))
	req.Header.Set("Origin", "https://floraword.com")
	rec = httptest.NewRecorder()
	f.s.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("unknown key = %d", rec.Code)
	}
}

func TestBrowserKeyCannotReadOrIngestServerNotices(t *testing.T) {
	f := newBrowserFixture(t)
	auth := map[string]string{"Authorization": "Bearer " + f.key.Key}
	for _, target := range []string{"/v1/errors", "/v1/projects", "/v1/projects/" + f.project + "/browser-keys", "/v1/events"} {
		if rec := f.do(t, http.MethodGet, target, "", auth); rec.Code != http.StatusUnauthorized {
			t.Fatalf("GET %s with browser key = %d", target, rec.Code)
		}
	}
	if rec := f.do(t, http.MethodPost, "/v1/notices", `{"error":{"class":"X","message":"y"}}`, auth); rec.Code != http.StatusUnauthorized {
		t.Fatalf("POST /v1/notices with browser key = %d", rec.Code)
	}
	// The browser response never returns group data.
	rec := f.report(t, "https://floraword.com", "203.0.113.9:1", sampleBrowserReport)
	if strings.Contains(rec.Body.String(), "id") || strings.Contains(rec.Body.String(), "url") {
		t.Fatalf("browser response leaks group data: %s", rec.Body)
	}
}

func TestBrowserErrorRateLimits(t *testing.T) {
	f := newBrowserFixture(t)
	// Per IP: browserPerIPLimit reports a minute from one address.
	for i := 0; i < browserPerIPLimit; i++ {
		if rec := f.report(t, "https://floraword.com", "198.51.100.1:1", sampleBrowserReport); rec.Code != http.StatusAccepted {
			t.Fatalf("report %d = %d", i, rec.Code)
		}
	}
	if rec := f.report(t, "https://floraword.com", "198.51.100.1:1", sampleBrowserReport); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("over per-IP limit = %d", rec.Code)
	}
	// Per key: many IPs together stop at browserPerKeyLimit.
	accepted := browserPerIPLimit
	for i := 0; accepted < browserPerKeyLimit+5; i++ {
		rec := f.report(t, "https://floraword.com", fmt.Sprintf("198.51.100.%d:1", 2+i/browserPerIPLimit), sampleBrowserReport)
		if rec.Code == http.StatusTooManyRequests {
			break
		}
		if rec.Code != http.StatusAccepted {
			t.Fatalf("report = %d", rec.Code)
		}
		accepted++
	}
	if accepted != browserPerKeyLimit {
		t.Fatalf("accepted %d, want per-key cap %d", accepted, browserPerKeyLimit)
	}
	// Server ingest is untouched by browser limits.
	token, _, err := f.store.CreateProjectToken(context.Background(), f.userID, f.project)
	if err != nil {
		t.Fatal(err)
	}
	if rec := f.do(t, http.MethodPost, "/v1/notices", `{"error":{"class":"X","message":"server"}}`, map[string]string{"Authorization": "Bearer " + token}); rec.Code != http.StatusCreated {
		t.Fatalf("server ingest after browser limit = %d %s", rec.Code, rec.Body)
	}
}

func TestBrowserErrorBodyCapAndNoise(t *testing.T) {
	f := newBrowserFixture(t)
	big := `{"message":"` + strings.Repeat("a", browserBodyLimit) + `"}`
	if rec := f.report(t, "https://floraword.com", "203.0.113.9:1", big); rec.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("big body = %d", rec.Code)
	}
	for _, body := range []string{`{"message":"Script error."}`, `{"message":"x","stack":"at a (chrome-extension://abc/c.js:1:1)"}`} {
		if rec := f.report(t, "https://floraword.com", "203.0.113.9:1", body); rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), "ignored") {
			t.Fatalf("noise %s = %d %s", body, rec.Code, rec.Body)
		}
	}
	groups, _ := f.store.ListForUser(context.Background(), f.userID, "", false)
	if len(groups) != 0 {
		t.Fatalf("noise stored: %+v", groups)
	}
}

func TestBrowserKeyManagementValidation(t *testing.T) {
	f := newBrowserFixture(t)
	auth := map[string]string{"Authorization": "Bearer " + f.agent}
	if rec := f.do(t, http.MethodPost, "/v1/projects/"+f.project+"/browser-keys", `{"origins":["http://floraword.com"]}`, auth); rec.Code != http.StatusBadRequest {
		t.Fatalf("http origin = %d %s", rec.Code, rec.Body)
	}
	rec := f.do(t, http.MethodGet, "/v1/projects/"+f.project+"/browser-keys", "", auth)
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), f.key.Key) {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
}

func TestBrowserScriptServed(t *testing.T) {
	f := newBrowserFixture(t)
	rec := f.do(t, http.MethodGet, "/browser.js", "", nil)
	if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "application/javascript") || !strings.Contains(rec.Body.String(), "unhandledrejection") {
		t.Fatalf("browser.js = %d %s", rec.Code, rec.Header())
	}
}

// Rotating client IPs must not evict the per-key window and reset it.
func TestBrowserPerKeyLimitSurvivesIPChurn(t *testing.T) {
	f := newBrowserFixture(t)
	for i := 0; i < browserPerKeyLimit; i++ {
		if rec := f.report(t, "https://floraword.com", fmt.Sprintf("198.51.%d.%d:1", i/200, i%200), sampleBrowserReport); rec.Code != http.StatusAccepted {
			t.Fatalf("report %d = %d", i, rec.Code)
		}
	}
	// Fill the per-IP limiter far past its entry cap with fresh addresses.
	for i := 0; i < browserLimiterMaxEntries+10; i++ {
		f.s.browserPerIP.allow(fmt.Sprintf("churn:%d", i), browserPerIPLimit)
	}
	if rec := f.report(t, "https://floraword.com", "192.0.2.77:1", sampleBrowserReport); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("per-key limit reset by IP churn: %d", rec.Code)
	}
}

// Bad browser keys spend only the browser failure budget, never the one
// server ingestion shares.
func TestBrowserAuthFailuresDoNotTouchServerBudget(t *testing.T) {
	f := newBrowserFixture(t)
	for i := 0; i < browserAuthFailPerIP+5; i++ {
		req := httptest.NewRequest(http.MethodPost, "/v1/browser/errors?key=raises_browser_nope", strings.NewReader(sampleBrowserReport))
		req.RemoteAddr = "203.0.113.50:1"
		req.Header.Set("Origin", "https://floraword.com")
		f.s.Handler().ServeHTTP(httptest.NewRecorder(), req)
	}
	if f.s.preAuthLimited(httptest.NewRequest(http.MethodPost, "/v1/notices", nil)) {
		t.Fatal("browser key failures charged the shared auth-failure budget")
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/notices", nil)
	req.RemoteAddr = "203.0.113.50:1"
	if f.s.preAuthLimited(req) {
		t.Fatal("browser key failures charged the shared per-IP budget")
	}
	if rec := f.report(t, "https://floraword.com", "203.0.113.50:1", sampleBrowserReport); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("browser failure budget not enforced: %d", rec.Code)
	}
}

// Wrong-origin requests with a copied key still spend the per-IP window.
func TestBrowserWrongOriginIsRateLimited(t *testing.T) {
	f := newBrowserFixture(t)
	for i := 0; i < browserPerIPLimit; i++ {
		if rec := f.report(t, "https://evil.example", "198.51.100.200:1", sampleBrowserReport); rec.Code != http.StatusForbidden {
			t.Fatalf("wrong origin %d = %d", i, rec.Code)
		}
	}
	if rec := f.report(t, "https://evil.example", "198.51.100.200:1", sampleBrowserReport); rec.Code != http.StatusTooManyRequests {
		t.Fatalf("wrong origin not rate limited: %d", rec.Code)
	}
}
