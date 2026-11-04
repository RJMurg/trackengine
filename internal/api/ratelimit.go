package api

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"math"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"sync"
	"time"
)

const rateLimitWindow = time.Minute

type rateWindow struct {
	hits  int
	reset time.Time
}

// rateLimiter allows limit requests per client in a fixed window, which starts
// at the client's first request. It sends draft-8 RateLimit headers.
type rateLimiter struct {
	limit     int
	trustHops int
	mu        sync.Mutex
	clients   map[string]*rateWindow
	nextSweep time.Time
}

func newRateLimiter(limit, trustHops int) *rateLimiter {
	return &rateLimiter{limit: limit, trustHops: trustHops, clients: make(map[string]*rateWindow)}
}

func (l *rateLimiter) hit(key string) (hits int, reset time.Time) {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	if now.After(l.nextSweep) {
		for client, window := range l.clients {
			if !window.reset.After(now) {
				delete(l.clients, client)
			}
		}
		l.nextSweep = now.Add(rateLimitWindow)
	}

	window, ok := l.clients[key]
	if !ok || !window.reset.After(now) {
		window = &rateWindow{reset: now.Add(rateLimitWindow)}
		l.clients[key] = window
	}
	window.hits++
	return window.hits, window.reset
}

func (l *rateLimiter) middleware(next http.Handler) http.Handler {
	name := fmt.Sprintf(`"%d-in-1min"`, l.limit)
	windowSeconds := int(rateLimitWindow.Seconds())

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := clientKey(clientIP(r, l.trustHops))
		hits, reset := l.hit(key)
		resetSeconds := int(math.Ceil(time.Until(reset).Seconds()))

		header := w.Header()
		header.Set("RateLimit", fmt.Sprintf("%s; r=%d; t=%d", name, max(l.limit-hits, 0), resetSeconds))
		header.Set("RateLimit-Policy", fmt.Sprintf("%s; q=%d; w=%d; pk=:%s:", name, l.limit, windowSeconds, partitionKey(key)))

		if hits > l.limit {
			header.Set("Retry-After", strconv.Itoa(resetSeconds))
			writeJSON(w, http.StatusTooManyRequests, errorBody{"Too many requests", http.StatusTooManyRequests})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func partitionKey(key string) string {
	sum := sha256.Sum256([]byte(key))
	return base64.StdEncoding.EncodeToString([]byte(hex.EncodeToString(sum[:])[:12]))
}

// clientIP returns the socket address, or with trustHops proxies in front of
// us, the address the outermost of them saw. X-Forwarded-For is appended to by
// each proxy, so anything further left is client-supplied and can't be trusted.
func clientIP(r *http.Request, trustHops int) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if trustHops == 0 {
		return host
	}

	var forwarded []string
	for _, value := range r.Header.Values("X-Forwarded-For") {
		for address := range strings.SplitSeq(value, ",") {
			forwarded = append(forwarded, strings.TrimSpace(address))
		}
	}
	if len(forwarded) == 0 {
		return host
	}
	return forwarded[max(len(forwarded)-trustHops, 0)]
}

// clientKey groups IPv6 clients by /56, as one customer usually holds a whole
// block of addresses
func clientKey(ip string) string {
	address, err := netip.ParseAddr(ip)
	if err != nil {
		return ip
	}

	address = address.Unmap().WithZone("")
	if address.Is4() {
		return address.String()
	}
	prefix, err := address.Prefix(56)
	if err != nil {
		return ip
	}
	return prefix.Addr().String()
}
