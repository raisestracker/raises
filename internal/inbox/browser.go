package inbox

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

// Browser keys let a web page report its own uncaught errors. Unlike an
// ingestion token a browser key is public (it ships in page HTML), so it is
// deliberately weak: it can only submit browser errors for one project, only
// from that project's listed origins, and it authenticates nothing else.
const (
	MaxActiveBrowserKeys     = 5
	MaxBrowserKeyOrigins     = 10
	BrowserEnv               = "browser"
	BrowserGroupCap          = 100
	maxBrowserMessageRunes   = 1000
	maxBrowserStackLines     = 50
	maxBrowserStackLineRunes = 500
	maxBrowserPathRunes      = 300
	maxBrowserReleaseRunes   = 64
	maxBrowserUserAgentRunes = 256
	maxBrowserClassRunes     = 100
	browserKeyPrefix         = "raises_browser_"
)

var ErrInvalidOrigin = errors.New("invalid origin")

type BrowserKey struct {
	ID         string     `json:"id"`
	ProjectID  string     `json:"project_id"`
	Key        string     `json:"key,omitempty"`
	Prefix     string     `json:"prefix"`
	Origins    []string   `json:"origins"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

func (s *Store) initializeBrowserKeys(ctx context.Context) error {
	statements := []string{
		`CREATE TABLE IF NOT EXISTS browser_keys (
			id TEXT PRIMARY KEY,
			project_id TEXT NOT NULL,
			prefix TEXT NOT NULL,
			key_hash TEXT NOT NULL UNIQUE,
			origins_json TEXT NOT NULL DEFAULT '[]',
			created_at_unix INTEGER NOT NULL,
			last_used_at_unix INTEGER,
			revoked_at_unix INTEGER
		)`,
		`CREATE INDEX IF NOT EXISTS idx_browser_keys_project ON browser_keys(project_id, created_at_unix DESC)`,
	}
	for _, statement := range statements {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("initialize browser keys: %w", err)
		}
	}
	return nil
}

// NormalizeOrigin returns the canonical scheme://host[:port] form of a site
// origin, or ErrInvalidOrigin. Only http(s) origins without a path, query,
// fragment or credentials are accepted; plain http is allowed only for
// localhost so a key can be tried in local development.
func NormalizeOrigin(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Path != "" && u.Path != "/") {
		return "", fmt.Errorf("%w: %q must look like https://example.com", ErrInvalidOrigin, raw)
	}
	scheme := strings.ToLower(u.Scheme)
	host := strings.ToLower(u.Host)
	hostname := strings.ToLower(u.Hostname())
	local := hostname == "localhost" || hostname == "127.0.0.1" || hostname == "::1"
	if scheme != "https" && !(scheme == "http" && local) {
		return "", fmt.Errorf("%w: %q must use https", ErrInvalidOrigin, raw)
	}
	if strings.ContainsAny(host, "*") {
		return "", fmt.Errorf("%w: %q wildcards are not allowed", ErrInvalidOrigin, raw)
	}
	if port := u.Port(); (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		host = hostname
		if strings.Contains(hostname, ":") {
			host = "[" + hostname + "]"
		}
	}
	return scheme + "://" + host, nil
}

func normalizeOrigins(raw []string) ([]string, error) {
	if len(raw) == 0 {
		return nil, fmt.Errorf("%w: at least one origin is required", ErrInvalidOrigin)
	}
	if len(raw) > MaxBrowserKeyOrigins {
		return nil, fmt.Errorf("%w: at most %d origins are allowed", ErrInvalidOrigin, MaxBrowserKeyOrigins)
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(raw))
	for _, origin := range raw {
		normalized, err := NormalizeOrigin(origin)
		if err != nil {
			return nil, err
		}
		if !seen[normalized] {
			seen[normalized] = true
			out = append(out, normalized)
		}
	}
	return out, nil
}

func (s *Store) CreateBrowserKey(ctx context.Context, userID int64, projectID string, origins []string) (BrowserKey, error) {
	normalized, err := normalizeOrigins(origins)
	if err != nil {
		return BrowserKey{}, err
	}
	project, err := s.GetProject(ctx, userID, projectID)
	if err != nil {
		return BrowserKey{}, err
	}
	if project.ArchivedAt != nil {
		return BrowserKey{}, fmt.Errorf("project is archived")
	}
	s.quotaMu.Lock()
	defer s.quotaMu.Unlock()
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM browser_keys WHERE project_id=? AND revoked_at_unix IS NULL`, project.ID).Scan(&count); err != nil {
		return BrowserKey{}, err
	}
	if count >= MaxActiveBrowserKeys {
		return BrowserKey{}, fmt.Errorf("browser key limit reached")
	}
	secret, err := randomID("", 24)
	if err != nil {
		return BrowserKey{}, err
	}
	id, err := randomID("bk_", 12)
	if err != nil {
		return BrowserKey{}, err
	}
	prefix := secret[:8]
	key := browserKeyPrefix + secret
	originsJSON, err := json.Marshal(normalized)
	if err != nil {
		return BrowserKey{}, err
	}
	now := s.now().UTC()
	if _, err := s.db.ExecContext(ctx, `INSERT INTO browser_keys(id,project_id,prefix,key_hash,origins_json,created_at_unix) VALUES(?,?,?,?,?,?)`,
		id, project.ID, prefix, HashToken(key), string(originsJSON), now.Unix()); err != nil {
		return BrowserKey{}, err
	}
	return BrowserKey{ID: id, ProjectID: project.ID, Key: key, Prefix: prefix, Origins: normalized, CreatedAt: now}, nil
}

func (s *Store) ListBrowserKeys(ctx context.Context, userID int64, projectID string) ([]BrowserKey, error) {
	project, err := s.GetProject(ctx, userID, projectID)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id, project_id, prefix, origins_json, created_at_unix, last_used_at_unix, revoked_at_unix
		FROM browser_keys WHERE project_id=? ORDER BY created_at_unix DESC, id`, project.ID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	keys := []BrowserKey{}
	for rows.Next() {
		var (
			k                 BrowserKey
			originsJSON       string
			created           int64
			lastUsed, revoked sql.NullInt64
		)
		if err := rows.Scan(&k.ID, &k.ProjectID, &k.Prefix, &originsJSON, &created, &lastUsed, &revoked); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(originsJSON), &k.Origins)
		k.CreatedAt = time.Unix(created, 0).UTC()
		if lastUsed.Valid {
			t := time.Unix(lastUsed.Int64, 0).UTC()
			k.LastUsedAt = &t
		}
		if revoked.Valid {
			t := time.Unix(revoked.Int64, 0).UTC()
			k.RevokedAt = &t
		}
		keys = append(keys, k)
	}
	return keys, rows.Err()
}

func (s *Store) RevokeBrowserKey(ctx context.Context, userID int64, projectID, keyID string) error {
	project, err := s.GetProject(ctx, userID, projectID)
	if err != nil {
		return err
	}
	res, err := s.db.ExecContext(ctx, `UPDATE browser_keys SET revoked_at_unix=? WHERE id=? AND project_id=? AND revoked_at_unix IS NULL`, s.now().UTC().Unix(), keyID, project.ID)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// AppByBrowserKey resolves an active browser key to its project and the
// origins it may be used from. Revoked keys and archived projects return
// ErrUnauthorized.
func (s *Store) AppByBrowserKey(ctx context.Context, key string) (App, string, []string, error) {
	if !strings.HasPrefix(key, browserKeyPrefix) || len(key) > 128 {
		return App{}, "", nil, ErrUnauthorized
	}
	var (
		app         App
		keyID       string
		originsJSON string
		lastUsed    sql.NullInt64
	)
	keyHash := HashToken(key)
	err := s.db.QueryRowContext(ctx, `
		SELECT a.project_id, a.slug, a.display_name, a.github_repo, a.owner_user_id,
		       a.github_installation_id, a.github_repository_id,
		       bk.id, bk.origins_json, bk.last_used_at_unix
		FROM browser_keys bk
		JOIN apps a ON a.project_id = bk.project_id
		WHERE bk.key_hash = ? AND bk.revoked_at_unix IS NULL AND a.archived_at_unix IS NULL
		LIMIT 1`, keyHash).Scan(
		&app.ID, &app.Name, &app.DisplayName, &app.GitHubRepo, &app.OwnerUserID,
		&app.GitHubInstallationID, &app.GitHubRepositoryID,
		&keyID, &originsJSON, &lastUsed,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return App{}, "", nil, ErrUnauthorized
	}
	if err != nil {
		return App{}, "", nil, err
	}
	var origins []string
	_ = json.Unmarshal([]byte(originsJSON), &origins)
	now := s.now().UTC().Unix()
	if !lastUsed.Valid || now-lastUsed.Int64 >= lastUsedDebounceSeconds {
		_, _ = s.db.ExecContext(ctx, `UPDATE browser_keys SET last_used_at_unix=? WHERE id=?`, now, keyID)
	}
	return app, keyID, origins, nil
}

// IngestBrowserForApp stores a sanitized browser notice under the browser
// env, refusing new groups once the project holds BrowserGroupCap unresolved
// browser groups.
func (s *Store) IngestBrowserForApp(ctx context.Context, app App, notice Notice) (IngestResult, error) {
	notice.Env = BrowserEnv
	return s.ingestForApp(ctx, app, notice, BrowserGroupCap)
}

// BrowserReport is the only shape the browser endpoint accepts. Anything
// else a page sends is dropped before storage.
type BrowserReport struct {
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	Message   string `json:"message"`
	Stack     string `json:"stack"`
	Path      string `json:"path"`
	Release   string `json:"release"`
	UserAgent string `json:"ua"`
}

var (
	// The :line:col (and closing paren) that ends a stack frame token.
	frameLineSuffix    = regexp.MustCompile(`(?::\d+){1,2}\)?$`)
	browserExtension   = regexp.MustCompile(`(?i)\b(chrome|moz|safari|safari-web|ms-browser)-extension://|\bwebkit-masked-url://`)
	browserScriptError = regexp.MustCompile(`(?i)^\s*(uncaught\s+)?script error\.?\s*$`)
	browserFrameURL    = regexp.MustCompile(`(?i)(?:https?|file)://[^\s()]+?\.(?:m?js|cjs|jsx|tsx?|html?)\b|(?:https?)://[^\s():]+`)
	// A build hash in a bundle file name: app-3f2a9c1b.js, main.4c1d2e3f.js,
	// index-BX4k2s9a.js. The token must hold a digit so ordinary words such
	// as app-component.js stay intact.
	browserFileHash = regexp.MustCompile(`[.-]([A-Za-z0-9_]*[0-9][A-Za-z0-9_]*)$`)
	messageQuoted   = regexp.MustCompile(`'[^']*'|"[^"]*"|` + "`[^`]*`")
	messageNumber   = regexp.MustCompile(`\b0x[0-9a-fA-F]+\b|\b\d+(\.\d+)?\b`)
	messageHex      = regexp.MustCompile(`\b[0-9a-fA-F]{8,}\b`)
)

// StripURLQuery removes ?query and #fragment parts from every URL-ish token
// in s while keeping a trailing :line:col so stack frames stay readable.
// Invite links and session codes live in query strings, so nothing after ?
// or # is ever stored.
func StripURLQuery(s string) string {
	if !strings.ContainsAny(s, "?#") {
		return s
	}
	var b strings.Builder
	start := 0
	for i := 0; i <= len(s); i++ {
		if i < len(s) && s[i] != ' ' && s[i] != '\t' && s[i] != '\n' {
			continue
		}
		b.WriteString(stripTokenQuery(s[start:i]))
		if i < len(s) {
			b.WriteByte(s[i])
		}
		start = i + 1
	}
	return b.String()
}

// stripTokenQuery strips the query and fragment from one whitespace-free
// token when it looks like a URL or path (a "/" before the ? or #, whatever
// quotes or punctuation surround it) or like a bare query (name=value after
// the ?). Plain prose such as "sure?" or "#12" is left alone.
func stripTokenQuery(token string) string {
	cut := strings.IndexAny(token, "?#")
	if cut < 0 {
		return token
	}
	head, rest := token[:cut], token[cut:]
	if !strings.Contains(head, "/") && !strings.Contains(rest, "=") {
		return token
	}
	suffix := frameLineSuffix.FindString(rest)
	if suffix == "" {
		// Keep closing quotes and punctuation, never query characters.
		suffix = rest[len(strings.TrimRight(rest, "'\"`),;]")):]
	}
	return head + suffix
}

func truncateRunes(s string, n int) string {
	s = strings.ToValidUTF8(s, "")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n])
}

// IsBrowserNoise reports reports a page should not keep: errors raised by
// browser extensions and bare cross-origin "Script error." reports, which
// carry no message or stack to act on.
func IsBrowserNoise(r BrowserReport) bool {
	if browserExtension.MatchString(r.Stack) || browserExtension.MatchString(r.Message) {
		return true
	}
	return strings.TrimSpace(r.Stack) == "" && browserScriptError.MatchString(r.Message)
}

// BrowserNotice turns an untrusted page report into a stored notice: only the
// message, stack, query-free path, release and user agent survive, each
// bounded, and the group fingerprint ignores line/column and bundle hashes
// so one bug stays one error across releases.
func BrowserNotice(r BrowserReport) Notice {
	class := strings.TrimSpace(truncateRunes(r.Name, maxBrowserClassRunes))
	if class == "" || strings.ContainsAny(class, "\n\r") {
		class = "Error"
	}
	kind := "error"
	if r.Kind == "unhandledrejection" {
		kind = "unhandledrejection"
	}
	message := truncateRunes(StripURLQuery(strings.TrimSpace(r.Message)), maxBrowserMessageRunes)
	var backtrace []string
	for _, line := range strings.Split(r.Stack, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		// Chrome repeats "TypeError: message" as the first stack line.
		if len(backtrace) == 0 && message != "" && strings.Contains(line, message) && !browserFrameURL.MatchString(line) {
			continue
		}
		backtrace = append(backtrace, truncateRunes(StripURLQuery(line), maxBrowserStackLineRunes))
		if len(backtrace) >= maxBrowserStackLines {
			break
		}
	}
	pagePath := StripURLQuery(strings.TrimSpace(r.Path))
	if u, err := url.Parse(pagePath); err == nil && u.Path != "" {
		pagePath = u.Path
	}
	if !strings.HasPrefix(pagePath, "/") {
		pagePath = "/"
	}
	pagePath = truncateRunes(pagePath, maxBrowserPathRunes)
	release := strings.TrimSpace(truncateRunes(r.Release, maxBrowserReleaseRunes))
	if strings.ContainsAny(release, "\n\r") {
		release = ""
	}
	notice := Notice{
		Env:       BrowserEnv,
		Revision:  release,
		Class:     class,
		Message:   message,
		Backtrace: backtrace,
		Context: map[string]any{
			"source":     "browser",
			"kind":       kind,
			"user_agent": truncateRunes(r.UserAgent, maxBrowserUserAgentRunes),
		},
		Request: map[string]any{"path": pagePath},
	}
	notice.Fingerprint = browserFingerprint(class, message, backtrace)
	return notice
}

// browserFingerprint groups on the error class, the message with volatile
// values blanked, and the first frame's bundle file name without its build
// hash. Line and column numbers are left out: in minified bundles they shift
// with every release.
func browserFingerprint(class, message string, backtrace []string) []string {
	normalized := messageQuoted.ReplaceAllString(message, "?")
	normalized = messageHex.ReplaceAllString(normalized, "x")
	normalized = messageNumber.ReplaceAllString(normalized, "0")
	normalized = strings.Join(strings.Fields(normalized), " ")
	if normalized == "" {
		normalized = "(no message)"
	}
	file := "(no stack)"
	for _, frame := range backtrace {
		if name := frameFileName(frame); name != "" {
			file = name
			break
		}
	}
	parts := []string{"browser", truncateRunes(class, 60), truncateRunes(normalized, 120), truncateRunes(file, 60)}
	return parts
}

func frameFileName(frame string) string {
	match := browserFrameURL.FindString(frame)
	if match == "" {
		return ""
	}
	u, err := url.Parse(match)
	if err != nil {
		return ""
	}
	base := path.Base(u.Path)
	if base == "." || base == "/" || base == "" {
		return "(page)"
	}
	ext := path.Ext(base)
	stem := strings.TrimSuffix(base, ext)
	stem = browserFileHash.ReplaceAllString(stem, "")
	if stem == "" {
		stem = "bundle"
	}
	return stem + ext
}
