package api

import (
	"context"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

const (
	authRateLimit      = 10
	workRateLimit      = 60
	rateLimitWindow    = time.Minute
	rateLimiterMaxKeys = 10000
)

// rateLimiter is a fixed-window, per-key request counter.
type rateLimiter struct {
	mu      sync.Mutex
	limit   int
	window  time.Duration
	buckets map[string]*rateBucket
}

type rateBucket struct {
	count   int
	resetAt time.Time
}

func newRateLimiter(limit int, window time.Duration) *rateLimiter {
	return &rateLimiter{limit: limit, window: window, buckets: make(map[string]*rateBucket)}
}

// allow reports whether the key may proceed and, if not, how long until the window resets.
func (rl *rateLimiter) allow(key string, now time.Time) (bool, time.Duration) {
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if len(rl.buckets) >= rateLimiterMaxKeys {
		for k, b := range rl.buckets {
			if !now.Before(b.resetAt) {
				delete(rl.buckets, k)
			}
		}
	}

	bucket, ok := rl.buckets[key]
	if !ok || !now.Before(bucket.resetAt) {
		if !ok && len(rl.buckets) >= rateLimiterMaxKeys {
			return false, rl.window
		}
		rl.buckets[key] = &rateBucket{count: 1, resetAt: now.Add(rl.window)}
		return true, 0
	}
	if bucket.count >= rl.limit {
		return false, bucket.resetAt.Sub(now)
	}
	bucket.count++
	return true, 0
}

// RateLimit limits requests per client IP. The client IP is the TCP peer address;
// forwarded headers are not trusted.
func RateLimit(limiter *rateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		host, _, err := net.SplitHostPort(c.Request.RemoteAddr)
		if err != nil {
			host = c.Request.RemoteAddr
		}
		if allowed, retryAfter := limiter.allow(host, time.Now()); !allowed {
			seconds := int(retryAfter.Seconds()) + 1
			c.Header("Retry-After", strconv.Itoa(seconds))
			c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"error": "Rate limit exceeded"})
			return
		}
		c.Next()
	}
}

// SecurityHeaders sets conservative response headers for API responses.
func SecurityHeaders() gin.HandlerFunc {
	return func(c *gin.Context) {
		h := c.Writer.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "no-referrer")
		h.Set("Cache-Control", "no-store")
		c.Next()
	}
}

// RequestTimeout bounds the lifetime of the request context.
func RequestTimeout(timeout time.Duration) gin.HandlerFunc {
	return func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), timeout)
		defer cancel()
		c.Request = c.Request.WithContext(ctx)
		c.Next()
	}
}
