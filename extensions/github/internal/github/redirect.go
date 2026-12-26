package github

import (
	"net"
	"net/http"
	"net/url"
	"strings"
)

// sensitiveRedirectHeaders are credentials that must never follow a redirect to another origin.
var sensitiveRedirectHeaders = []string{
	"Authorization",
	"Cookie",
	"Proxy-Authorization",
}

// checkGitHubRedirect preserves GitHub's signed download redirects without letting a credential, cookie or device-code
// form follow a redirect across origins. It only follows read-only requests, never downgrades HTTPS to plaintext and
// rejects URLs that embed credentials in userinfo. A 307 or 308 must never repeat a write, even on the same origin.
func checkGitHubRedirect(req *http.Request, via []*http.Request) error {
	if len(via) == 0 || len(via) >= 10 {
		return http.ErrUseLastResponse
	}
	first := via[0]
	if req == nil || req.URL == nil || first == nil || first.URL == nil {
		return http.ErrUseLastResponse
	}
	last := via[len(via)-1]
	if last == nil || last.URL == nil {
		return http.ErrUseLastResponse
	}
	if !isReadMethod(first.Method) || !isReadMethod(req.Method) {
		return http.ErrUseLastResponse
	}

	targetScheme := canonicalScheme(req.URL.Scheme)
	if targetScheme != "http" && targetScheme != "https" {
		return http.ErrUseLastResponse
	}
	if req.URL.User != nil {
		return http.ErrUseLastResponse
	}

	// Once any hop used HTTPS, a later plaintext target would expose the signed download URL's token in the query
	// string. Check every predecessor so http -> https -> http is rejected as well as the first-hop downgrade.
	for _, previous := range via {
		if previous != nil && previous.URL != nil && isHTTPS(previous.URL) && targetScheme != "https" {
			return http.ErrUseLastResponse
		}
	}

	// Compare against both the first hop and the immediately preceding hop: a chain A -> B -> A must still drop the
	// headers when B is the cross-origin hop, even though the final target is A again.
	targetOrigin := originKey(req.URL)
	crossOrigin := targetOrigin != originKey(first.URL) || targetOrigin != originKey(last.URL)
	if crossOrigin {
		// Cross-origin follow-up is limited to GET: HEAD must not follow a redirect to another origin, while a
		// same-origin HEAD redirect stays allowed below.
		if first.Method != http.MethodGet {
			return http.ErrUseLastResponse
		}
		for _, name := range sensitiveRedirectHeaders {
			req.Header.Del(name)
		}
	}
	return nil
}

func isReadMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

func isHTTPS(u *url.URL) bool {
	return canonicalScheme(u.Scheme) == "https"
}

func canonicalScheme(scheme string) string {
	return strings.ToLower(strings.TrimSpace(scheme))
}

// originKey identifies an origin by canonical scheme, host and effective default port. Explicit :443 on HTTPS and :80
// on HTTP are equivalent to the omitted default port, and a trailing dot or IPv6 brackets do not change the host.
func originKey(u *url.URL) string {
	scheme := canonicalScheme(u.Scheme)
	host, port := splitHostAndPort(u.Host)
	if port == "" {
		switch scheme {
		case "https":
			port = "443"
		case "http":
			port = "80"
		}
	}
	return scheme + "://" + host + ":" + port
}

func splitHostAndPort(rawHost string) (host, port string) {
	rawHost = strings.TrimSpace(rawHost)
	if h, p, err := net.SplitHostPort(rawHost); err == nil {
		return canonicalHost(h), p
	}
	return canonicalHost(rawHost), ""
}

func canonicalHost(host string) string {
	host = strings.TrimSpace(host)
	host = strings.TrimPrefix(host, "[")
	host = strings.TrimSuffix(host, "]")
	for strings.HasSuffix(host, ".") {
		host = strings.TrimSuffix(host, ".")
	}
	return strings.ToLower(host)
}
