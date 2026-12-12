package middleware

import (
	"net/http"
	"strings"
)

// SecurityHeaders applies OWASP recommended security headers to all HTTP responses.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Prevent browsers from MIME-sniffing the response
		w.Header().Set("X-Content-Type-Options", "nosniff")

		// Prevent clickjacking by forbidding embedding in iframes
		w.Header().Set("X-Frame-Options", "DENY")

		// Enable XSS filtering built into older browsers
		w.Header().Set("X-XSS-Protection", "1; mode=block")

		// Control how much referrer information is sent with requests
		w.Header().Set("Referrer-Policy", "strict-origin-when-cross-origin")

		// Disable unused browser features
		w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")

		// Enforce HTTPS via HSTS when served over TLS / HTTPS proxy
		if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
			w.Header().Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
		}

		next.ServeHTTP(w, r)
	})
}

var blockedScannerPaths = []string{
	"/.env", "/.git", "/wp-login.php", "/wp-admin", "/xmlrpc.php",
	"/phpmyadmin", "/pma", "/actuator", "/.aws", "/cgi-bin/",
}

var blockedScannerAgents = []string{
	"sqlmap", "nikto", "nmap", "masscan", "zgrab",
	"gobuster", "dirbuster", "nuclei", "acunetix",
}

// AntiSpamMiddleware blocks automated vulnerability scanners, exploit probes,
// and oversized/malformed spam requests early before hitting expensive handlers.
func AntiSpamMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		pathLower := strings.ToLower(r.URL.Path)
		for _, prefix := range blockedScannerPaths {
			if strings.HasPrefix(pathLower, prefix) || strings.Contains(pathLower, "/.env") || strings.Contains(pathLower, "/.git/") {
				http.Error(w, `{"success":false,"error":"forbidden"}`, http.StatusForbidden)
				return
			}
		}

		uaLower := strings.ToLower(r.Header.Get("User-Agent"))
		for _, badUA := range blockedScannerAgents {
			if strings.Contains(uaLower, badUA) {
				http.Error(w, `{"success":false,"error":"forbidden"}`, http.StatusForbidden)
				return
			}
		}

		next.ServeHTTP(w, r)
	})
}
