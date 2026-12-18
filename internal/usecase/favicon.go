package usecase

import (
	"context"
	"encoding/json"
	"fmt"
	"html"
	"image"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Site icon fetching for external WebApps: discover the best icon a
// site declares (HTML link rel=icon / apple-touch-icon, the web app
// manifest, then /favicon.ico) and download it under strict limits.
//
// Safety rules, all enforced here so no caller can weaken them:
//   - The page scheme is the floor: an https site is only ever
//     fetched over https, redirects included (never a silent
//     downgrade). An http site may upgrade to https.
//   - Redirects are capped and only http(s) targets are followed.
//   - Hosts must resolve to public addresses. Loopback, private,
//     link-local and multicast targets are refused (SSRF guard), and
//     the connection is dialed to a validated address so a DNS
//     rebinding answer cannot swap it after the check.
//   - Byte, dimension and time limits bound every download; the
//     payload is decoded as an image, never executed. SVG is
//     rejected by DecodeIconImage.
//
// Any failure returns an error and the caller falls back to the
// default artwork with a warning; creation never breaks over an icon.

const (
	schemeHTTP        = "http"
	schemeHTTPS       = "https"
	siteIconTimeout   = 12 * time.Second
	siteIconMaxBytes  = 2 << 20 // per icon download
	siteIconHTMLBytes = 512 << 10
	siteIconJSONBytes = 256 << 10
	siteIconRedirects = 5
	siteIconPreferred = 192 // stop early once an icon this large decodes
)

// FetchSiteIcon returns the largest usable icon for the site at
// rawURL and the URL it came from.
func FetchSiteIcon(ctx context.Context, rawURL string) (image.Image, string, error) {
	return (&siteIconFetcher{}).fetch(ctx, rawURL)
}

type siteIconFetcher struct {
	// allowPrivate lifts the SSRF guard for tests against a local
	// fixture server. It is never set outside tests.
	allowPrivate bool
}

type iconCandidate struct {
	url  string
	size int // declared edge in px, 0 when unknown
}

func (f *siteIconFetcher) fetch(ctx context.Context, rawURL string) (image.Image, string, error) {
	page, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || page.Host == "" ||
		(page.Scheme != schemeHTTP && page.Scheme != schemeHTTPS) {
		return nil, "", fmt.Errorf("invalid site URL %q", rawURL)
	}
	ctx, cancel := context.WithTimeout(ctx, siteIconTimeout)
	defer cancel()

	candidates, manifestURL := f.discover(ctx, page)
	if manifestURL != nil {
		candidates = append(candidates, f.manifestIcons(ctx, page, manifestURL)...)
	}
	favicon := *page
	favicon.Path, favicon.RawQuery, favicon.Fragment = "/favicon.ico", "", ""
	candidates = append(candidates, iconCandidate{url: favicon.String()})
	candidates = rankCandidates(candidates)

	var best image.Image
	bestURL, bestEdge := "", 0
	var lastErr error
	for _, candidate := range candidates {
		target, err := url.Parse(candidate.url)
		if err != nil {
			continue
		}
		data, err := f.get(ctx, page.Scheme, target, siteIconMaxBytes)
		if err != nil {
			lastErr = err
			continue
		}
		img, _, err := DecodeIconImage(data)
		if err != nil {
			lastErr = err
			continue
		}
		edge := min(img.Bounds().Dx(), img.Bounds().Dy())
		if edge > bestEdge {
			best, bestURL, bestEdge = img, candidate.url, edge
		}
		if bestEdge >= siteIconPreferred {
			break
		}
	}
	if best == nil {
		if lastErr != nil {
			return nil, "", fmt.Errorf("no usable site icon: %w", lastErr)
		}
		return nil, "", fmt.Errorf("no usable site icon found")
	}
	return best, bestURL, nil
}

// discover fetches the page and extracts icon and manifest links.
// A page that cannot be fetched still leaves /favicon.ico to try.
func (f *siteIconFetcher) discover(ctx context.Context, page *url.URL) ([]iconCandidate, *url.URL) {
	data, err := f.get(ctx, page.Scheme, page, siteIconHTMLBytes)
	if err != nil {
		return nil, nil
	}
	var candidates []iconCandidate
	var manifest *url.URL
	for _, attrs := range parseLinkTags(string(data)) {
		rel := strings.ToLower(attrs["rel"])
		href := strings.TrimSpace(attrs["href"])
		if href == "" || strings.HasPrefix(strings.ToLower(href), "data:") {
			continue
		}
		resolved, err := page.Parse(html.UnescapeString(href))
		if err != nil || (resolved.Scheme != schemeHTTP && resolved.Scheme != schemeHTTPS) {
			continue
		}
		switch {
		case rel == "manifest":
			manifest = resolved
		case strings.Contains(rel, "icon"):
			if strings.Contains(strings.ToLower(attrs["type"]), "svg") ||
				strings.HasSuffix(strings.ToLower(resolved.Path), ".svg") {
				continue // SVG is never rasterized; skip it outright
			}
			candidates = append(candidates, iconCandidate{
				url:  resolved.String(),
				size: parseIconSizes(attrs["sizes"]),
			})
		}
	}
	return candidates, manifest
}

func (f *siteIconFetcher) manifestIcons(ctx context.Context, page, manifestURL *url.URL) []iconCandidate {
	data, err := f.get(ctx, page.Scheme, manifestURL, siteIconJSONBytes)
	if err != nil {
		return nil
	}
	var manifest struct {
		Icons []struct {
			Src     string `json:"src"`
			Sizes   string `json:"sizes"`
			Type    string `json:"type"`
			Purpose string `json:"purpose"`
		} `json:"icons"`
	}
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil
	}
	var candidates []iconCandidate
	for _, icon := range manifest.Icons {
		if icon.Src == "" || strings.Contains(strings.ToLower(icon.Type), "svg") ||
			strings.HasSuffix(strings.ToLower(icon.Src), ".svg") {
			continue
		}
		if icon.Purpose != "" && !strings.Contains(icon.Purpose, "any") &&
			!strings.Contains(icon.Purpose, "maskable") {
			continue // monochrome-only artwork is not a launcher icon
		}
		resolved, err := manifestURL.Parse(icon.Src)
		if err != nil || (resolved.Scheme != schemeHTTP && resolved.Scheme != schemeHTTPS) {
			continue
		}
		candidates = append(candidates, iconCandidate{
			url:  resolved.String(),
			size: parseIconSizes(icon.Sizes),
		})
	}
	return candidates
}

// rankCandidates dedupes by URL and orders by declared size, largest
// first; unknown sizes rank as a typical 48px favicon. The list is
// capped so a hostile page cannot fan out into many downloads.
func rankCandidates(candidates []iconCandidate) []iconCandidate {
	seen := map[string]bool{}
	ranked := candidates[:0]
	for _, c := range candidates {
		if seen[c.url] {
			continue
		}
		seen[c.url] = true
		ranked = append(ranked, c)
	}
	sort.SliceStable(ranked, func(i, j int) bool {
		return declaredEdge(ranked[i]) > declaredEdge(ranked[j])
	})
	if len(ranked) > 12 {
		ranked = ranked[:12]
	}
	return ranked
}

func declaredEdge(c iconCandidate) int {
	if c.size <= 0 {
		return 48
	}
	return c.size
}

// parseIconSizes returns the largest edge from a sizes attribute
// ("16x16 32x32", "any", "192x192").
func parseIconSizes(sizes string) int {
	largest := 0
	for _, part := range strings.Fields(sizes) {
		w, h, ok := strings.Cut(strings.ToLower(part), "x")
		if !ok {
			continue
		}
		wi, err1 := strconv.Atoi(w)
		hi, err2 := strconv.Atoi(h)
		if err1 == nil && err2 == nil {
			largest = max(largest, min(wi, hi))
		}
	}
	return largest
}

var (
	linkTagPattern = regexp.MustCompile(`(?is)<link\b[^>]*>`)
	attrPattern    = regexp.MustCompile(`(?is)([a-zA-Z-]+)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)
)

func parseLinkTags(document string) []map[string]string {
	var tags []map[string]string
	for _, tag := range linkTagPattern.FindAllString(document, 256) {
		attrs := map[string]string{}
		for _, m := range attrPattern.FindAllStringSubmatch(tag, -1) {
			value := m[2]
			if value == "" {
				value = m[3]
			}
			if value == "" {
				value = m[4]
			}
			attrs[strings.ToLower(m[1])] = value
		}
		tags = append(tags, attrs)
	}
	return tags
}

// get downloads target with the scheme floor, redirect cap, SSRF
// guard and byte limit applied. floorScheme is the project URL's
// scheme: https never downgrades, http may upgrade.
func (f *siteIconFetcher) get(ctx context.Context, floorScheme string, target *url.URL, limit int64) ([]byte, error) {
	transport := &http.Transport{
		TLSHandshakeTimeout:   5 * time.Second,
		ResponseHeaderTimeout: 5 * time.Second,
		DisableKeepAlives:     true,
	}
	// A proxy from the environment (the user's own egress config) is
	// honored: without it, proxied networks cannot fetch anything.
	// The proxy resolves the target, so the dial guard cannot run;
	// the host is pre-validated as public instead (see get).
	if proxy, err := http.ProxyFromEnvironment(&http.Request{URL: target}); err == nil && proxy != nil {
		transport.Proxy = http.ProxyURL(proxy)
	} else {
		transport.DialContext = f.dialContext
	}
	client := &http.Client{
		Timeout:   siteIconTimeout,
		Transport: transport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= siteIconRedirects {
				return fmt.Errorf("too many redirects")
			}
			return checkSchemeFloor(floorScheme, req.URL)
		},
	}
	if err := checkSchemeFloor(floorScheme, target); err != nil {
		return nil, err
	}
	if transport.Proxy != nil && !f.allowPrivate {
		if err := checkPublicHost(ctx, target.Hostname()); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target.String(), nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "tamk icon fetcher")
	req.Header.Set("Accept", "image/png,image/jpeg,image/webp,image/x-icon,text/html,application/json,*/*;q=0.5")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", target.Redacted(), resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("GET %s: response exceeds %d bytes", target.Redacted(), limit)
	}
	return data, nil
}

func checkSchemeFloor(floorScheme string, target *url.URL) error {
	switch target.Scheme {
	case schemeHTTPS:
		return nil
	case schemeHTTP:
		if floorScheme == schemeHTTPS {
			return fmt.Errorf("refusing https downgrade to %s", target.Redacted())
		}
		return nil
	default:
		return fmt.Errorf("refusing non-http(s) URL %s", target.Redacted())
	}
}

// dialContext resolves the host, refuses non-public addresses, and
// dials a validated address directly so the address checked is the
// address used. TLS still verifies against the original hostname:
// the transport derives the server name from the request URL, not
// from the dialed address.
func (f *siteIconFetcher) dialContext(ctx context.Context, network, addr string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return nil, err
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	dialer := &net.Dialer{Timeout: 5 * time.Second}
	var lastErr error
	for _, ip := range ips {
		if !f.allowPrivate && !isPublicIP(ip) {
			lastErr = fmt.Errorf("refusing non-public address %s for %s", ip, host)
			continue
		}
		conn, err := dialer.DialContext(ctx, network, net.JoinHostPort(ip.String(), port))
		if err == nil {
			return conn, nil
		}
		lastErr = err
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("no addresses for %s", host)
	}
	return nil, lastErr
}

// checkPublicHost refuses a host that resolves to any non-public
// address. It is the SSRF guard for the proxied path, where the
// proxy does the dialing; the direct path validates at dial time.
func checkPublicHost(ctx context.Context, host string) error {
	var ips []net.IP
	if ip := net.ParseIP(host); ip != nil {
		ips = []net.IP{ip}
	} else {
		addrs, err := net.DefaultResolver.LookupIPAddr(ctx, host)
		if err != nil {
			return err
		}
		for _, a := range addrs {
			ips = append(ips, a.IP)
		}
	}
	if len(ips) == 0 {
		return fmt.Errorf("no addresses for %s", host)
	}
	for _, ip := range ips {
		if !isPublicIP(ip) {
			return fmt.Errorf("refusing non-public address %s for %s", ip, host)
		}
	}
	return nil
}

func isPublicIP(ip net.IP) bool {
	return ip.IsGlobalUnicast() && !ip.IsPrivate()
}
