package middleware

import (
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const numRateLimitShards = 64

type clientRecord struct {
	count       int
	windowEnd   time.Time
	strikes     int
	bannedUntil time.Time
}

type rateLimitShard struct {
	mu      sync.RWMutex
	records map[string]*clientRecord
}

// IPRateLimiter tracks request counts per client IP in memory using sharded locks for low contention
type IPRateLimiter struct {
	shards         [numRateLimitShards]*rateLimitShard
	limit          int
	window         time.Duration
	stopCleanup    chan struct{}
	trustedProxies []*net.IPNet
}

func getShardIndex(ip string) uint32 {
	var hash uint32 = 2166136261
	for i := 0; i < len(ip); i++ {
		hash ^= uint32(ip[i])
		hash *= 16777619
	}
	return hash % numRateLimitShards
}

// NewIPRateLimiter creates a new rate limiter with background garbage collection
func NewIPRateLimiter(limit int, window time.Duration, trustedProxyCIDRs ...string) *IPRateLimiter {
	limiter := &IPRateLimiter{
		limit:          limit,
		window:         window,
		stopCleanup:    make(chan struct{}),
		trustedProxies: parseTrustedProxyCIDRs(trustedProxyCIDRs),
	}

	for i := 0; i < numRateLimitShards; i++ {
		limiter.shards[i] = &rateLimitShard{
			records: make(map[string]*clientRecord),
		}
	}

	go func() {
		ticker := time.NewTicker(5 * time.Minute)
		defer ticker.Stop()

		for {
			select {
			case <-ticker.C:
				limiter.cleanup()
			case <-limiter.stopCleanup:
				return
			}
		}
	}()

	return limiter
}

func parseTrustedProxyCIDRs(values []string) []*net.IPNet {
	networks := make([]*net.IPNet, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}

		if ip := net.ParseIP(value); ip != nil {
			bits := 128
			if ip4 := ip.To4(); ip4 != nil {
				ip = ip4
				bits = 32
			}
			networks = append(networks, &net.IPNet{IP: ip, Mask: net.CIDRMask(bits, bits)})
			continue
		}

		_, network, err := net.ParseCIDR(value)
		if err == nil {
			networks = append(networks, network)
		}
	}
	return networks
}

func (l *IPRateLimiter) isTrustedProxy(ip net.IP) bool {
	for _, network := range l.trustedProxies {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}

func (l *IPRateLimiter) cleanup() {
	now := time.Now()
	for i := 0; i < numRateLimitShards; i++ {
		shard := l.shards[i]
		shard.mu.Lock()
		for ip, rec := range shard.records {
			if now.After(rec.windowEnd) {
				delete(shard.records, ip)
			}
		}
		shard.mu.Unlock()
	}
}

// Stop terminates the background cleanup routine
func (l *IPRateLimiter) Stop() {
	close(l.stopCleanup)
}

// CheckAndAllow checks if the given IP is within the rate limit and returns headers metadata
func (l *IPRateLimiter) CheckAndAllow(ip string) (allowed bool, remaining int, resetInSec int64) {
	shardIdx := getShardIndex(ip)
	shard := l.shards[shardIdx]

	shard.mu.Lock()
	defer shard.mu.Unlock()

	now := time.Now()
	rec, exists := shard.records[ip]

	// Enforce 15-minute cooldown if an abuser repeatedly triggers rate limits
	if exists && !rec.bannedUntil.IsZero() && now.Before(rec.bannedUntil) {
		return false, 0, int64(time.Until(rec.bannedUntil).Seconds()) + 1
	}

	if !exists || now.After(rec.windowEnd) {
		strikes := 0
		if exists && now.Before(rec.windowEnd.Add(10*time.Minute)) && rec.bannedUntil.IsZero() {
			strikes = rec.strikes
		}
		rec = &clientRecord{
			count:     1,
			windowEnd: now.Add(l.window),
			strikes:   strikes,
		}
		shard.records[ip] = rec
		remaining = l.limit - 1
		resetInSec = int64(time.Until(rec.windowEnd).Seconds())
		if resetInSec < 0 {
			resetInSec = 0
		}
		return true, remaining, resetInSec
	}

	resetInSec = int64(time.Until(rec.windowEnd).Seconds())
	if resetInSec < 0 {
		resetInSec = 0
	}

	if rec.count < l.limit {
		rec.count++
		remaining = l.limit - rec.count
		return true, remaining, resetInSec
	}

	rec.strikes++
	if rec.strikes >= 3 {
		rec.bannedUntil = now.Add(15 * time.Minute)
		return false, 0, int64((15 * time.Minute).Seconds())
	}

	remaining = 0
	return false, remaining, resetInSec
}

// ExtractIP extracts the client IP address from request headers or remote addr
func ExtractIP(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil {
		if ip := net.ParseIP(host); ip != nil {
			return ip.String()
		}
		return host
	}
	if ip := net.ParseIP(r.RemoteAddr); ip != nil {
		return ip.String()
	}
	return r.RemoteAddr
}

func (l *IPRateLimiter) clientIP(r *http.Request) string {
	remoteIP := ExtractIP(r)
	parsedRemoteIP := net.ParseIP(remoteIP)
	if parsedRemoteIP == nil || !l.isTrustedProxy(parsedRemoteIP) {
		return remoteIP
	}

	if forwardedIP := net.ParseIP(strings.TrimSpace(r.Header.Get("CF-Connecting-IP"))); forwardedIP != nil {
		return forwardedIP.String()
	}

	forwarded := strings.Split(r.Header.Get("X-Forwarded-For"), ",")
	for index := len(forwarded) - 1; index >= 0; index-- {
		ip := net.ParseIP(strings.TrimSpace(forwarded[index]))
		if ip == nil {
			continue
		}
		if !l.isTrustedProxy(ip) {
			return ip.String()
		}
	}

	if forwardedIP := net.ParseIP(strings.TrimSpace(r.Header.Get("X-Real-IP"))); forwardedIP != nil {
		return forwardedIP.String()
	}
	return remoteIP
}

// Middleware returns a Chi middleware handler function
func (l *IPRateLimiter) Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			ip := l.clientIP(r)
			allowed, remaining, resetInSec := l.CheckAndAllow(ip)

			w.Header().Set("X-RateLimit-Limit", strconv.Itoa(l.limit))
			w.Header().Set("X-RateLimit-Remaining", strconv.Itoa(remaining))
			w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(resetInSec, 10))

			if !allowed {
				w.Header().Set("Retry-After", strconv.FormatInt(resetInSec, 10))
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"success":false,"error":"Too many requests. Please slow down and try again in a moment."}`))
				return
			}

			next.ServeHTTP(w, r)
		})
	}
}

// Pre-configured standard limiters
var (
	// AuthRateLimiter limits sensitive login/register requests (10 requests per minute)
	AuthRateLimiter = NewIPRateLimiter(10, 1*time.Minute)

	// GlobalRateLimiter protects the API from aggressive scraping or DoS (120 requests per minute)
	GlobalRateLimiter = NewIPRateLimiter(120, 1*time.Minute)

	// AI-specific burst & daily quota limiters to protect Gemini/OpenAI/Serper token budgets
	aiUserMinuteLimiter  = NewIPRateLimiter(25, 1*time.Minute)
	aiUserDailyLimiter   = NewIPRateLimiter(250, 24*time.Hour)
	aiGuestMinuteLimiter = NewIPRateLimiter(8, 1*time.Minute)
	aiGuestDailyLimiter  = NewIPRateLimiter(30, 24*time.Hour)
)

// AIProtectionMiddleware enforces strict per-user / per-IP burst and daily quotas
// on expensive AI generation endpoints. Requests carrying a user-supplied custom
// API key header bypass the server's daily key quota while still enforcing burst protection.
func AIProtectionMiddleware(trustedProxies ...string) func(http.Handler) http.Handler {
	ipExtractor := NewIPRateLimiter(1, time.Minute, trustedProxies...)
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hasCustomKey := strings.TrimSpace(r.Header.Get("X-Gemini-API-Key")) != "" ||
				strings.TrimSpace(r.Header.Get("X-Google-API-Key")) != "" ||
				strings.TrimSpace(r.Header.Get("X-OpenAI-API-Key")) != "" ||
				strings.TrimSpace(r.Header.Get("X-API-Key")) != ""

			claims := GetUserFromContext(r.Context())
			if claims != nil && claims.UserID != "" {
				key := "user:" + claims.UserID
				allowed, remaining, resetInSec := aiUserMinuteLimiter.CheckAndAllow(key)
				w.Header().Set("X-AI-RateLimit-Remaining", strconv.Itoa(remaining))
				if !allowed {
					w.Header().Set("Retry-After", strconv.FormatInt(resetInSec, 10))
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = w.Write([]byte(`{"success":false,"error":"Too many AI requests. Please wait a few seconds before trying again."}`))
					return
				}
				if !hasCustomKey {
					dailyAllowed, dailyRem, dailyReset := aiUserDailyLimiter.CheckAndAllow(key)
					w.Header().Set("X-AI-Daily-Remaining", strconv.Itoa(dailyRem))
					if !dailyAllowed {
						w.Header().Set("Retry-After", strconv.FormatInt(dailyReset, 10))
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusTooManyRequests)
						_, _ = w.Write([]byte(`{"success":false,"error":"Daily AI quota reached. Add your own API key in Settings or try again tomorrow."}`))
						return
					}
				}
			} else {
				ip := ipExtractor.clientIP(r)
				key := "guest:" + ip
				allowed, remaining, resetInSec := aiGuestMinuteLimiter.CheckAndAllow(key)
				w.Header().Set("X-AI-RateLimit-Remaining", strconv.Itoa(remaining))
				if !allowed {
					w.Header().Set("Retry-After", strconv.FormatInt(resetInSec, 10))
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(http.StatusTooManyRequests)
					_, _ = w.Write([]byte(`{"success":false,"error":"Too many guest AI requests. Please sign in or wait a moment."}`))
					return
				}
				if !hasCustomKey {
					dailyAllowed, dailyRem, dailyReset := aiGuestDailyLimiter.CheckAndAllow(key)
					w.Header().Set("X-AI-Daily-Remaining", strconv.Itoa(dailyRem))
					if !dailyAllowed {
						w.Header().Set("Retry-After", strconv.FormatInt(dailyReset, 10))
						w.Header().Set("Content-Type", "application/json")
						w.WriteHeader(http.StatusTooManyRequests)
						_, _ = w.Write([]byte(`{"success":false,"error":"Guest daily AI limit reached. Please sign in to continue."}`))
						return
					}
				}
			}

			next.ServeHTTP(w, r)
		})
	}
}

// MaxBodySizeMiddleware caps request body size to protect against oversized payload DoS & token flooding.
func MaxBodySizeMiddleware(maxBytes int64) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Body != nil && maxBytes > 0 {
				r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
			}
			next.ServeHTTP(w, r)
		})
	}
}
