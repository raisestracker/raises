package inbox

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestStripURLQuery(t *testing.T) {
	cases := map[string]string{
		"at play (https://floraword.com/app.js?v=abc123:1:2345)": "at play (https://floraword.com/app.js:1:2345)",
		"play@https://x.com/a.js?v=9#frag:4:5":                   "play@https://x.com/a.js:4:5",
		"/join?code=SECRET":                                      "/join",
		"/play#invite=abc":                                       "/play",
		"Are you sure? Yes.":                                     "Are you sure? Yes.",
		"Failed to load https://api.x.com/v1?token=abc now":      "Failed to load https://api.x.com/v1 now",
		"at https://x.com/app.js?v=1":                            "at https://x.com/app.js",
		"fetch('/api/join?code=SECRET') failed":                  "fetch('/api/join') failed",
		`"./invite?code=SECRET",`:                                `"./invite",`,
		"bad ?code=SECRET&x=1":                                   "bad ",
		"see #12 and sure?":                                      "see #12 and sure?",
		"[/play#token=abc]":                                      "[/play]",
	}
	for in, want := range cases {
		if got := StripURLQuery(in); got != want {
			t.Errorf("StripURLQuery(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeOrigin(t *testing.T) {
	good := map[string]string{
		"https://FloraWord.com":     "https://floraword.com",
		"https://floraword.com/":    "https://floraword.com",
		"https://floraword.com:443": "https://floraword.com",
		"https://x.com:8443":        "https://x.com:8443",
		"http://localhost:5173":     "http://localhost:5173",
	}
	for in, want := range good {
		got, err := NormalizeOrigin(in)
		if err != nil || got != want {
			t.Errorf("NormalizeOrigin(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, bad := range []string{"", "null", "http://floraword.com", "https://x.com/path", "https://x.com?q=1", "https://*.x.com", "https://u:p@x.com", "ftp://x.com", "floraword.com"} {
		if _, err := NormalizeOrigin(bad); !errors.Is(err, ErrInvalidOrigin) {
			t.Errorf("NormalizeOrigin(%q) err = %v, want ErrInvalidOrigin", bad, err)
		}
	}
}

func TestBrowserNoticeKeepsOnlyAllowedFields(t *testing.T) {
	n := BrowserNotice(BrowserReport{
		Kind:      "unhandledrejection",
		Name:      "TypeError",
		Message:   "soundEngine.playInvalidWord is not a function",
		Stack:     "TypeError: soundEngine.playInvalidWord is not a function\n    at submit (https://floraword.com/app.js?v=abc:1:2345)\n    at https://floraword.com/play?code=INVITE123:9:1",
		Path:      "/play?code=INVITE123#x",
		Release:   "v42",
		UserAgent: "Mozilla/5.0",
	})
	if n.Env != BrowserEnv || n.Class != "TypeError" || n.Revision != "v42" {
		t.Fatalf("notice = %+v", n)
	}
	want := []string{"at submit (https://floraword.com/app.js:1:2345)", "at https://floraword.com/play:9:1"}
	if !reflect.DeepEqual(n.Backtrace, want) {
		t.Fatalf("backtrace = %q, want %q", n.Backtrace, want)
	}
	if n.Request["path"] != "/play" {
		t.Fatalf("path = %v, want /play", n.Request["path"])
	}
	if n.Context["kind"] != "unhandledrejection" || n.Context["source"] != "browser" {
		t.Fatalf("context = %v", n.Context)
	}
	all := strings.Join(append(append([]string{}, n.Backtrace...), n.Message, n.Request["path"].(string)), " ")
	if strings.Contains(all, "INVITE123") || strings.Contains(all, "v=abc") {
		t.Fatalf("query string leaked: %s", all)
	}
	if err := ValidateFingerprintParts(n.Fingerprint); err != nil {
		t.Fatal(err)
	}
}

func TestBrowserFingerprintStableAcrossReleases(t *testing.T) {
	a := BrowserNotice(BrowserReport{Name: "TypeError", Message: "x.y is not a function", Stack: "at f (https://s.com/assets/index-BX4k2s9a.js:1:2345)", Release: "1"})
	b := BrowserNotice(BrowserReport{Name: "TypeError", Message: "x.y is not a function", Stack: "at g (https://s.com/assets/index-C9z0qq1L.js:1:9876)", Release: "2"})
	c := BrowserNotice(BrowserReport{Name: "TypeError", Message: "x.y is not a function", Stack: "f@https://s.com/app.js?v=77:1:1"})
	d := BrowserNotice(BrowserReport{Name: "TypeError", Message: "x.y is not a function", Stack: "f@https://s.com/app.js?v=78:1:500"})
	if !reflect.DeepEqual(a.Fingerprint, b.Fingerprint) {
		t.Fatalf("hashed bundles split: %q vs %q", a.Fingerprint, b.Fingerprint)
	}
	if !reflect.DeepEqual(c.Fingerprint, d.Fingerprint) {
		t.Fatalf("?v= releases split: %q vs %q", c.Fingerprint, d.Fingerprint)
	}
	e := BrowserNotice(BrowserReport{Name: "Error", Message: "Item 12 'abc' failed", Stack: "at f (https://s.com/app.js:1:1)"})
	f := BrowserNotice(BrowserReport{Name: "Error", Message: "Item 99 'zzz' failed", Stack: "at f (https://s.com/app.js:1:1)"})
	if !reflect.DeepEqual(e.Fingerprint, f.Fingerprint) {
		t.Fatalf("volatile message values split: %q vs %q", e.Fingerprint, f.Fingerprint)
	}
	g := BrowserNotice(BrowserReport{Name: "TypeError", Message: "other is not a function", Stack: "at f (https://s.com/app.js:1:1)"})
	if reflect.DeepEqual(c.Fingerprint, g.Fingerprint) {
		t.Fatal("different bugs share a fingerprint")
	}
	if frameFileName("at f (https://s.com/js/app-component.js:1:1)") != "app-component.js" {
		t.Fatal("plain file name lost a word")
	}
}

func TestIsBrowserNoise(t *testing.T) {
	noise := []BrowserReport{
		{Message: "Script error."},
		{Message: "Uncaught Script error"},
		{Message: "boom", Stack: "at x (chrome-extension://abcdef/content.js:1:1)"},
		{Message: "boom", Stack: "x@moz-extension://abc/a.js:1:1"},
		{Message: "boom", Stack: "x@safari-web-extension://abc/a.js:1:1"},
	}
	for _, r := range noise {
		if !IsBrowserNoise(r) {
			t.Errorf("not noise: %+v", r)
		}
	}
	if IsBrowserNoise(BrowserReport{Message: "Script error.", Stack: "at f (https://s.com/app.js:1:1)"}) {
		t.Error("script error with a real stack dropped")
	}
	if IsBrowserNoise(BrowserReport{Message: "x is not a function", Stack: "at f (https://s.com/app.js:1:1)"}) {
		t.Error("real error dropped")
	}
}

func TestBrowserKeyLifecycle(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "raises.db"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	user, err := store.UpsertGitHubUser(ctx, 99, "owner", "", "")
	if err != nil {
		t.Fatal(err)
	}
	other, err := store.UpsertGitHubUser(ctx, 100, "other", "", "")
	if err != nil {
		t.Fatal(err)
	}
	project, _, _, err := store.CreateProjectWithToken(ctx, user.ID, "FloraWord", "floraword")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateBrowserKey(ctx, other.ID, project.ID, []string{"https://floraword.com"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user created key: %v", err)
	}
	if _, err := store.CreateBrowserKey(ctx, user.ID, project.ID, nil); !errors.Is(err, ErrInvalidOrigin) {
		t.Fatalf("empty origins: %v", err)
	}
	key, err := store.CreateBrowserKey(ctx, user.ID, project.ID, []string{"https://FloraWord.com/", "https://floraword.com"})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(key.Key, browserKeyPrefix) || !reflect.DeepEqual(key.Origins, []string{"https://floraword.com"}) {
		t.Fatalf("key = %+v", key)
	}
	app, _, origins, err := store.AppByBrowserKey(ctx, key.Key)
	if err != nil || app.ID != project.ID || len(origins) != 1 {
		t.Fatalf("lookup = %+v %v %v", app, origins, err)
	}
	// A browser key is not an ingestion token or an agent key.
	if _, err := store.AppByToken(ctx, key.Key); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("browser key accepted as ingestion token: %v", err)
	}
	if _, err := store.AuthenticateAgent(ctx, key.Key); err == nil {
		t.Fatal("browser key accepted as agent key")
	}
	keys, err := store.ListBrowserKeys(ctx, user.ID, project.ID)
	if err != nil || len(keys) != 1 || keys[0].Key != "" {
		t.Fatalf("list = %+v %v (must not return the key)", keys, err)
	}
	if err := store.RevokeBrowserKey(ctx, other.ID, project.ID, key.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("other user revoked: %v", err)
	}
	if err := store.RevokeBrowserKey(ctx, user.ID, project.ID, key.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := store.AppByBrowserKey(ctx, key.Key); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("revoked key still works: %v", err)
	}
}

func TestBrowserGroupCapLeavesServerIngestAlone(t *testing.T) {
	ctx := context.Background()
	store, err := Open(filepath.Join(t.TempDir(), "raises.db"), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	if err := store.UpsertApp(ctx, "widget", "tok", ""); err != nil {
		t.Fatal(err)
	}
	app, err := store.AppByToken(ctx, "tok")
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < BrowserGroupCap; i++ {
		n := BrowserNotice(BrowserReport{Name: "Error", Message: "boom", Stack: "at f (https://s.com/f" + string(rune('a'+i/26)) + string(rune('a'+i%26)) + ".js:1:1)"})
		if _, err := store.IngestBrowserForApp(ctx, app, n); err != nil {
			t.Fatalf("group %d: %v", i, err)
		}
	}
	n := BrowserNotice(BrowserReport{Name: "Error", Message: "boom", Stack: "at f (https://s.com/new.js:1:1)"})
	if _, err := store.IngestBrowserForApp(ctx, app, n); !errors.Is(err, ErrLimit) {
		t.Fatalf("over cap: %v", err)
	}
	// Existing browser groups still count new occurrences.
	again := BrowserNotice(BrowserReport{Name: "Error", Message: "boom", Stack: "at f (https://s.com/faa.js:1:1)"})
	if res, err := store.IngestBrowserForApp(ctx, app, again); err != nil || res.Created {
		t.Fatalf("existing group: %+v %v", res, err)
	}
	if _, err := store.IngestForApp(ctx, app, Notice{Class: "RuntimeError", Message: "server", Backtrace: []string{"app/x.rb:1"}}); err != nil {
		t.Fatalf("server ingest blocked by browser cap: %v", err)
	}
}
