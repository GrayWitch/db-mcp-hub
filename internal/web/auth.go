package web

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/bcrypt"

	"db-mcp-hub/internal/config"
)

const (
	sessionCookieName  = "db_mcp_hub_session"
	sessionTTL         = 12 * time.Hour
	maxPasswordBytes   = 72
	maxUsernameLen     = 64
	loginFailureLimit  = 10
	loginFailureWindow = 5 * time.Minute
	setupFailureLimit  = 5
	setupFailureWindow = 10 * time.Minute
)

var (
	errAlreadySetup    = errors.New("管理员账号已初始化")
	errPasswordChanged = errors.New("管理员密码已发生变化")

	dummyHashOnce  sync.Once
	dummyHashBytes []byte
)

type sessionEntry struct {
	username    string
	passwordTag string
	expiresAt   time.Time
}

type authState struct {
	mu       sync.Mutex
	sessions map[string]sessionEntry
	login    *attemptLimiter
	setup    *attemptLimiter
}

func newAuthState() *authState {
	return &authState{
		sessions: make(map[string]sessionEntry),
		login:    newAttemptLimiter(loginFailureLimit, loginFailureWindow),
		setup:    newAttemptLimiter(setupFailureLimit, setupFailureWindow),
	}
}

func (h *Handler) ensureAuthState() {
	h.authOnce.Do(func() {
		h.auth = newAuthState()
	})
}

func (a *authState) createSession(username, passwordHash string) (string, error) {
	id, err := randomString(32)
	if err != nil {
		return "", err
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sessions == nil {
		a.sessions = make(map[string]sessionEntry)
	}
	a.pruneLocked(now)
	a.sessions[id] = sessionEntry{
		username:    username,
		passwordTag: sha256Hex(passwordHash),
		expiresAt:   now.Add(sessionTTL),
	}
	return id, nil
}

func (a *authState) lookupSession(id string) (string, string, bool) {
	if id == "" {
		return "", "", false
	}
	now := time.Now()
	a.mu.Lock()
	defer a.mu.Unlock()
	entry, ok := a.sessions[id]
	if !ok {
		return "", "", false
	}
	if !now.Before(entry.expiresAt) {
		delete(a.sessions, id)
		return "", "", false
	}
	return entry.username, entry.passwordTag, true
}

func (a *authState) deleteSession(id string) {
	if id == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.sessions, id)
}

func (a *authState) clearSessions() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sessions = make(map[string]sessionEntry)
}

func (a *authState) pruneLocked(now time.Time) {
	for id, entry := range a.sessions {
		if !now.Before(entry.expiresAt) {
			delete(a.sessions, id)
		}
	}
}

func randomString(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

func getSessionID(r *http.Request) string {
	c, err := r.Cookie(sessionCookieName)
	if err != nil {
		return ""
	}
	return c.Value
}

func setSessionCookie(w http.ResponseWriter, r *http.Request, sid string) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    sid,
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil,
		MaxAge:   int(sessionTTL / time.Second),
		Expires:  time.Now().Add(sessionTTL),
	})
}

func clearSessionCookie(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		SameSite: http.SameSiteStrictMode,
		Secure:   r.TLS != nil,
		MaxAge:   -1,
		Expires:  time.Unix(1, 0),
	})
}

func (h *Handler) authenticatedUsername(r *http.Request) (string, bool) {
	h.ensureAuthState()
	sid := getSessionID(r)
	if sid == "" {
		return "", false
	}
	username, tag, ok := h.auth.lookupSession(sid)
	if !ok {
		return "", false
	}
	cfg := h.Store.GetConfig()
	if cfg.Server.AdminUsername == "" || cfg.Server.AdminUsername != username {
		h.auth.deleteSession(sid)
		return "", false
	}
	if cfg.Server.AdminPasswordHash == "" || tag != sha256Hex(cfg.Server.AdminPasswordHash) {
		h.auth.deleteSession(sid)
		return "", false
	}
	return username, true
}

func (h *Handler) protected(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if _, ok := h.authenticatedUsername(r); !ok {
			writeError(w, http.StatusUnauthorized, "未登录或登录已过期")
			return
		}
		next(w, r)
	}
}

func (h *Handler) protectedMutation(next http.HandlerFunc) http.HandlerFunc {
	return h.protected(h.sameOrigin(next))
}

func (h *Handler) sameOrigin(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !isSafeMethod(r.Method) && !validSameOrigin(r) {
			writeError(w, http.StatusForbidden, "跨站请求被拒绝")
			return
		}
		next(w, r)
	}
}

func isSafeMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

func validSameOrigin(r *http.Request) bool {
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("Sec-Fetch-Site")), "cross-site") {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}

	if origin := strings.TrimSpace(r.Header.Get("Origin")); origin != "" {
		if strings.EqualFold(origin, "null") {
			return false
		}
		u, err := url.Parse(origin)
		if err != nil || u.Host == "" {
			return false
		}
		if !strings.EqualFold(u.Scheme, scheme) {
			return false
		}
		return sameRequestHost(u.Host, r.Host, scheme)
	}

	if referer := strings.TrimSpace(r.Header.Get("Referer")); referer != "" {
		u, err := url.Parse(referer)
		if err != nil || u.Host == "" {
			return false
		}
		if u.Scheme != "" && !strings.EqualFold(u.Scheme, scheme) {
			return false
		}
		return sameRequestHost(u.Host, r.Host, scheme)
	}

	return true
}

func sameRequestHost(originHost, reqHost, scheme string) bool {
	if originHost == "" || reqHost == "" {
		return false
	}
	if strings.EqualFold(originHost, reqHost) {
		return true
	}
	return strings.EqualFold(normalizeRequestHost(originHost, scheme), normalizeRequestHost(reqHost, scheme))
}

func normalizeRequestHost(raw, scheme string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	host := raw
	port := ""
	if parsedHost, parsedPort, err := net.SplitHostPort(raw); err == nil {
		host, port = parsedHost, parsedPort
	} else {
		host = strings.Trim(raw, "[]")
	}
	host = strings.ToLower(strings.Trim(host, "[]"))
	defaultPort := ""
	switch strings.ToLower(scheme) {
	case "http":
		defaultPort = "80"
	case "https":
		defaultPort = "443"
	}
	if port != "" && port == defaultPort {
		port = ""
	}
	if port != "" {
		return net.JoinHostPort(host, port)
	}
	return host
}

func isLoopbackRemote(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	host = strings.Trim(host, "[]")
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func isLoopbackHost(reqHost string) bool {
	reqHost = strings.TrimSpace(reqHost)
	if reqHost == "" {
		return false
	}
	host := reqHost
	if h, _, err := net.SplitHostPort(reqHost); err == nil {
		host = h
	} else {
		host = strings.Trim(reqHost, "[]")
	}
	host = strings.Trim(host, "[]")
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func clientIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	host = strings.TrimSpace(host)
	if host == "" {
		return "unknown"
	}
	return host
}

func validateCredentials(username, password string) error {
	if username == "" {
		return errors.New("用户名不能为空")
	}
	if len([]byte(username)) > maxUsernameLen {
		return errors.New("用户名过长")
	}
	if password == "" {
		return errors.New("密码不能为空")
	}
	if len([]byte(password)) > maxPasswordBytes {
		return errors.New("密码过长")
	}
	return nil
}

func (h *Handler) handleAuthStatus(w http.ResponseWriter, r *http.Request) {
	cfg := h.Store.GetConfig()
	setupRequired := cfg.Server.AdminUsername == "" || cfg.Server.AdminPasswordHash == ""
	authenticated := false
	if !setupRequired {
		_, authenticated = h.authenticatedUsername(r)
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"setupRequired": setupRequired,
		"authenticated": authenticated,
		"app":           "db-mcp-hub",
		"instance":      h.Instance,
	})
}

func (h *Handler) handleAuthSetup(w http.ResponseWriter, r *http.Request) {
	h.ensureAuthState()
	if !isLoopbackRemote(r.RemoteAddr) {
		writeError(w, http.StatusForbidden, "首次初始化仅允许从本机回环地址完成；若当前监听局域网地址，请先使用 --host 127.0.0.1 启动并完成初始化")
		return
	}
	if !isLoopbackHost(r.Host) {
		writeError(w, http.StatusForbidden, "首次初始化仅允许通过本机回环地址或 localhost 访问")
		return
	}

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSONBody(w, r, 4096, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	username := strings.TrimSpace(req.Username)
	if err := validateCredentials(username, req.Password); err != nil {
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}

	key := "setup:" + clientIP(r)
	if !h.auth.setup.Allow(key) {
		w.Header().Set("Retry-After", "600")
		writeError(w, http.StatusTooManyRequests, "尝试次数过多，请稍后重试")
		return
	}

	cfg := h.Store.GetConfig()
	if cfg.Server.AdminUsername != "" && cfg.Server.AdminPasswordHash != "" {
		writeError(w, http.StatusConflict, "管理员账号已初始化")
		return
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(req.Password), bcrypt.DefaultCost)
	if err != nil {
		h.auth.setup.RecordFailure(key)
		writeError(w, http.StatusBadRequest, "密码无效")
		return
	}

	err = h.Store.ModifyServer(func(cur *config.ServerConfig) error {
		if cur.AdminUsername != "" && cur.AdminPasswordHash != "" {
			return errAlreadySetup
		}
		cur.AdminUsername = username
		cur.AdminPasswordHash = string(hash)
		return nil
	})
	if err != nil {
		h.auth.setup.RecordFailure(key)
		if errors.Is(err, errAlreadySetup) {
			writeError(w, http.StatusConflict, "管理员账号已初始化")
			return
		}
		writeError(w, http.StatusInternalServerError, "保存管理员账号失败: "+err.Error())
		return
	}

	h.auth.setup.Reset(key)
	h.auth.clearSessions()
	sid, err := h.auth.createSession(username, string(hash))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	setSessionCookie(w, r, sid)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      username,
	})
}

func (h *Handler) handleAuthLogin(w http.ResponseWriter, r *http.Request) {
	h.ensureAuthState()

	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSONBody(w, r, 4096, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	username := strings.TrimSpace(req.Username)
	if username == "" || req.Password == "" {
		writeError(w, http.StatusBadRequest, "用户名和密码不能为空")
		return
	}

	key := "login:" + clientIP(r)
	if !h.auth.login.Allow(key) {
		w.Header().Set("Retry-After", "300")
		writeError(w, http.StatusTooManyRequests, "尝试次数过多，请稍后重试")
		return
	}

	cfg := h.Store.GetConfig()
	if cfg.Server.AdminUsername == "" || cfg.Server.AdminPasswordHash == "" {
		writeError(w, http.StatusBadRequest, "管理员账号尚未初始化")
		return
	}

	authed := false
	if username == cfg.Server.AdminUsername && cfg.Server.AdminPasswordHash != "" {
		if bcrypt.CompareHashAndPassword([]byte(cfg.Server.AdminPasswordHash), []byte(req.Password)) == nil {
			authed = true
		}
	} else {
		_ = bcrypt.CompareHashAndPassword(dummyBcryptHash(), []byte(req.Password))
	}

	if !authed {
		h.auth.login.RecordFailure(key)
		writeError(w, http.StatusUnauthorized, "用户名或密码错误")
		return
	}

	h.auth.login.Reset(key)
	sid, err := h.auth.createSession(username, cfg.Server.AdminPasswordHash)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "创建会话失败")
		return
	}
	setSessionCookie(w, r, sid)
	writeJSON(w, http.StatusOK, map[string]any{
		"authenticated": true,
		"username":      username,
	})
}

func (h *Handler) handleAuthLogout(w http.ResponseWriter, r *http.Request) {
	h.ensureAuthState()
	if sid := getSessionID(r); sid != "" {
		h.auth.deleteSession(sid)
	}
	clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{"authenticated": false})
}

func (h *Handler) handleAuthPassword(w http.ResponseWriter, r *http.Request) {
	h.ensureAuthState()

	var req struct {
		OldPassword string `json:"oldPassword"`
		NewPassword string `json:"newPassword"`
	}
	if err := decodeJSONBody(w, r, 8192, &req); err != nil {
		writeDecodeError(w, err)
		return
	}
	if req.OldPassword == "" || req.NewPassword == "" {
		writeError(w, http.StatusBadRequest, "原密码和新密码不能为空")
		return
	}
	if len([]byte(req.NewPassword)) > maxPasswordBytes {
		writeError(w, http.StatusBadRequest, "密码过长")
		return
	}

	cfg := h.Store.GetConfig()
	if cfg.Server.AdminPasswordHash == "" {
		writeError(w, http.StatusBadRequest, "管理员账号尚未初始化")
		return
	}
	if bcrypt.CompareHashAndPassword([]byte(cfg.Server.AdminPasswordHash), []byte(req.OldPassword)) != nil {
		writeError(w, http.StatusBadRequest, "原密码错误")
		return
	}

	newHash, err := bcrypt.GenerateFromPassword([]byte(req.NewPassword), bcrypt.DefaultCost)
	if err != nil {
		writeError(w, http.StatusBadRequest, "新密码无效")
		return
	}

	oldHash := cfg.Server.AdminPasswordHash
	err = h.Store.ModifyServer(func(cur *config.ServerConfig) error {
		if cur.AdminPasswordHash != oldHash {
			return errPasswordChanged
		}
		cur.AdminPasswordHash = string(newHash)
		return nil
	})
	if err != nil {
		if errors.Is(err, errPasswordChanged) {
			writeError(w, http.StatusBadRequest, "密码已发生变化，请重新登录")
			return
		}
		writeError(w, http.StatusInternalServerError, "更新密码失败: "+err.Error())
		return
	}

	h.auth.clearSessions()
	clearSessionCookie(w, r)
	writeJSON(w, http.StatusOK, map[string]any{
		"changed":       true,
		"authenticated": false,
	})
}

func dummyBcryptHash() []byte {
	dummyHashOnce.Do(func() {
		h, _ := bcrypt.GenerateFromPassword([]byte("db-mcp-hub-dummy-password"), bcrypt.DefaultCost)
		dummyHashBytes = h
	})
	return dummyHashBytes
}

type attemptEntry struct {
	count int
	reset time.Time
}

type attemptLimiter struct {
	mu      sync.Mutex
	entries map[string]*attemptEntry
	max     int
	window  time.Duration
}

func newAttemptLimiter(max int, window time.Duration) *attemptLimiter {
	return &attemptLimiter{
		entries: make(map[string]*attemptEntry),
		max:     max,
		window:  window,
	}
}

func (l *attemptLimiter) Allow(key string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	entry, ok := l.entries[key]
	if !ok {
		return true
	}
	if now.After(entry.reset) {
		delete(l.entries, key)
		return true
	}
	return entry.count < l.max
}

func (l *attemptLimiter) RecordFailure(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	now := time.Now()
	if len(l.entries) > 1024 {
		for k, e := range l.entries {
			if now.After(e.reset) {
				delete(l.entries, k)
			}
		}
	}
	entry, ok := l.entries[key]
	if !ok || now.After(entry.reset) {
		l.entries[key] = &attemptEntry{
			count: 1,
			reset: now.Add(l.window),
		}
		return
	}
	entry.count++
}

func (l *attemptLimiter) Reset(key string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.entries, key)
}
