package bizdemo

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

type partnerAppContextKey struct{}

func partnerAppFromContext(r *http.Request) *PartnerApp {
	app, _ := r.Context().Value(partnerAppContextKey{}).(*PartnerApp)
	return app
}

func hashPartnerToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func generatePartnerToken() (token, keyID, prefix, hash string, err error) {
	idBytes := make([]byte, 12)
	if _, err = rand.Read(idBytes); err != nil {
		return "", "", "", "", err
	}
	secretBytes := make([]byte, 32)
	if _, err = rand.Read(secretBytes); err != nil {
		return "", "", "", "", err
	}
	keyID = hex.EncodeToString(idBytes)
	token = "ncp_" + keyID + "_" + base64.RawURLEncoding.EncodeToString(secretBytes)
	prefix = token[:12]
	hash = hashPartnerToken(token)
	return token, keyID, prefix, hash, nil
}

func parsePartnerToken(raw string) (keyID, token string, ok bool) {
	token = strings.TrimSpace(raw)
	if !strings.HasPrefix(token, "ncp_") {
		return "", "", false
	}
	rest := strings.TrimPrefix(token, "ncp_")
	index := strings.IndexByte(rest, '_')
	if index <= 0 || index == len(rest)-1 {
		return "", "", false
	}
	keyID = rest[:index]
	if len(keyID) < 8 || len(keyID) > 64 {
		return "", "", false
	}
	return keyID, token, true
}

func (s *Server) requirePartnerApp(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		header := strings.TrimSpace(r.Header.Get("Authorization"))
		if !strings.HasPrefix(header, "Bearer ") {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeAPIError(w, http.StatusUnauthorized, PartnerCodeUnauthorized, "缺少第三方应用 Bearer Key")
			return
		}
		keyID, token, ok := parsePartnerToken(strings.TrimPrefix(header, "Bearer "))
		if !ok {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeAPIError(w, http.StatusUnauthorized, PartnerCodeUnauthorized, "第三方应用 Key 格式无效")
			return
		}
		key, err := s.store.PartnerKeyByID(keyID)
		if err != nil || key.RevokedAt != nil {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeAPIError(w, http.StatusUnauthorized, PartnerCodeUnauthorized, "第三方应用 Key 无效或已撤销")
			return
		}
		if subtle.ConstantTimeCompare([]byte(hashPartnerToken(token)), []byte(key.Hash)) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeAPIError(w, http.StatusUnauthorized, PartnerCodeUnauthorized, "第三方应用 Key 无效或已撤销")
			return
		}
		app, err := s.store.PartnerApp(key.AppID)
		if err != nil {
			writeAPIError(w, http.StatusUnauthorized, PartnerCodeUnauthorized, "第三方应用不存在")
			return
		}
		if !app.Enabled {
			writeAPIError(w, http.StatusForbidden, PartnerCodeAppDisabled, "第三方应用已停用")
			return
		}
		if allowed, retryAfter := s.partnerLimiter.allow(app.ID, app.RateLimitPerMinute); !allowed {
			seconds := int(retryAfter.Seconds())
			if seconds < 1 {
				seconds = 1
			}
			w.Header().Set("Retry-After", strconv.Itoa(seconds))
			writeAPIError(w, http.StatusTooManyRequests, PartnerCodeRateLimited, "请求过于频繁，请稍后重试")
			return
		}
		_ = s.store.MarkPartnerKeyUsed(key.ID, time.Now().UTC())
		ctx := context.WithValue(r.Context(), partnerAppContextKey{}, app)
		next(w, r.WithContext(ctx))
	}
}

// partnerRateLimiter 是每应用固定窗口限流。限流状态只在进程内，重启后重置；
// 在途限制由数据库中的 queued/running 父任务计数保证。
type partnerRateLimiter struct {
	mu      sync.Mutex
	windows map[string]rateWindow
}

type rateWindow struct {
	start time.Time
	count int
}

func newPartnerRateLimiter() *partnerRateLimiter {
	return &partnerRateLimiter{windows: make(map[string]rateWindow)}
}

func (l *partnerRateLimiter) allow(appID string, limit int) (bool, time.Duration) {
	if limit <= 0 {
		return true, 0
	}
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	window := l.windows[appID]
	if window.start.IsZero() || now.Sub(window.start) >= time.Minute {
		l.windows[appID] = rateWindow{start: now, count: 1}
		return true, 0
	}
	if window.count >= limit {
		return false, time.Minute - now.Sub(window.start)
	}
	window.count++
	l.windows[appID] = window
	return true, 0
}
