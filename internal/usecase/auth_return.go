package usecase

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// Sign-in return links.
//
// Google sign-in runs in a Custom Tab (the user's browser), never in
// the embedded WebView. When the site finishes the OAuth callback it
// is still inside that browser tab: nothing brings the user back to
// the app, and the session cookie the callback set belongs to the
// browser, not to the WebView. The supported way back is a return
// link the site redirects to after the callback:
//
//   - a custom-scheme deep link (myapp://auth/callback), declared in
//     the manifest by the build, or
//   - an https app link on the site's own domain
//     (https://example.com/app/auth-return), which Android only
//     delivers to the app when the domain verifies it
//     (/.well-known/assetlinks.json naming this package and its
//     signing certificate, intent-filter android:autoVerify="true").
//
// The site appends where the WebView should land, on its own origin,
// as ?url=<absolute same-origin URL or /path> — typically a one-time
// code exchange endpoint that sets the session cookie inside the
// WebView and redirects to the dashboard. A long-lived token must
// never travel in that URL; a short-lived single-use code is the
// handoff. Without ?url=, an https return link loads itself in the
// WebView (the endpoint sets the cookie there), and a custom-scheme
// link reloads the configured start URL.
//
// auth_return_url in tamk.config (external WebApp only) is the single
// source: the build derives the manifest intent-filter and the
// generated runtime from it on every build, like web_url. The
// navigation decision is mirrored into the generated Kotlin runtime
// and unit-tested here.

// ValidateAuthReturnURL checks a configured return link. Empty is
// valid (no return link). It returns the normalized form.
func ValidateAuthReturnURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", nil
	}
	if len(raw) > 512 || strings.ContainsAny(raw, " \t\r\n") {
		return "", fmt.Errorf("invalid auth_return_url %q: at most 512 characters, no spaces", raw)
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("invalid auth_return_url %q: use a deep link like myapp://auth/callback or an https app link like https://example.com/app/auth-return", raw)
	}
	scheme := strings.ToLower(u.Scheme)
	if !authReturnSchemeRe.MatchString(scheme) {
		return "", fmt.Errorf("invalid auth_return_url %q: scheme must start with a letter and contain only letters, digits, +, - or dot", raw)
	}
	switch scheme {
	case "javascript", "data", "blob", "file", "intent", "about",
		"tel", "mailto", "sms", "geo", "market", "content", "android-app":
		return "", fmt.Errorf("invalid auth_return_url %q: scheme %q cannot be a sign-in return link", raw, scheme)
	case schemeHTTP:
		return "", fmt.Errorf("invalid auth_return_url %q: an app link must be https (verified), or use a custom scheme like myapp://auth/callback", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("invalid auth_return_url %q: no credentials, query or fragment in the configured link (the site appends ?url= when it redirects)", raw)
	}
	if scheme == schemeHTTPS && len(strings.Trim(u.Path, "/")) == 0 {
		return "", fmt.Errorf("invalid auth_return_url %q: an https app link needs a specific path (for example /app/auth-return), never the whole domain", raw)
	}
	u.Scheme = scheme
	u.Host = strings.ToLower(u.Host)
	return u.String(), nil
}

var authReturnSchemeRe = regexp.MustCompile(`^[a-z][a-z0-9+.-]*$`)

// authReturnMatches reports whether an incoming URI is the
// configured return link: same scheme and host, and the path is the
// configured path or below it. A configured link without a path
// matches any path on that host.
func authReturnMatches(configured, incoming string) bool {
	cfg, err := url.Parse(configured)
	if err != nil || configured == "" {
		return false
	}
	inc, err := url.Parse(incoming)
	if err != nil {
		return false
	}
	if !strings.EqualFold(cfg.Scheme, inc.Scheme) ||
		!strings.EqualFold(cfg.Host, inc.Host) {
		return false
	}
	cfgPath := strings.TrimSuffix(cfg.Path, "/")
	if cfgPath == "" {
		return true
	}
	return inc.Path == cfgPath || strings.HasPrefix(inc.Path, cfgPath+"/")
}

// resolveAuthReturnTarget decides what the WebView loads when the
// return link arrives. The site may name the landing page with
// ?url= (also accepted: return_to, next), but only on the start
// URL's own origin — a return link must never become an open
// redirect into an arbitrary site inside the app. Without a usable
// ?url=, an https return link loads itself (its endpoint can set
// the WebView session cookie), and a custom-scheme link reloads the
// start URL.
func resolveAuthReturnTarget(webURL, incoming string) string {
	inc, err := url.Parse(incoming)
	if err != nil {
		return webURL
	}
	web, err := url.Parse(webURL)
	if err != nil || web.Host == "" {
		return webURL
	}
	for _, param := range []string{"url", "return_to", "next"} {
		raw := inc.Query().Get(param)
		if raw == "" {
			continue
		}
		if strings.HasPrefix(raw, "/") && !strings.HasPrefix(raw, "//") {
			return web.Scheme + "://" + web.Host + raw
		}
		target, err := url.Parse(raw)
		if err == nil && target.Scheme == web.Scheme &&
			strings.EqualFold(target.Host, web.Host) {
			return target.String()
		}
		// A foreign or malformed target is ignored, never loaded.
		break
	}
	if inc.Scheme == schemeHTTPS {
		return inc.String()
	}
	return webURL
}

// ensureAuthReturnFilter declares the return link on the launcher
// activity in the merged manifest: VIEW + DEFAULT + BROWSABLE, the
// configured scheme/host/path, autoVerify for https app links, and
// singleTop so the return lands in the running activity (onNewIntent)
// instead of stacking a second WebView. Idempotent: a filter for the
// same scheme+host already present is left alone.
func ensureAuthReturnFilter(root *manifestNode, configured string) error {
	normalized, err := ValidateAuthReturnURL(configured)
	if err != nil {
		return fmt.Errorf("%w (edit auth_return_url in tamk.config and rebuild)", err)
	}
	if normalized == "" {
		return nil
	}
	u, _ := url.Parse(normalized)
	app := root.child(componentApplication)
	if app == nil {
		return fmt.Errorf("AndroidManifest.xml has no <application>, so the auth_return_url deep link cannot be declared")
	}
	activity := launcherActivity(app)
	if activity == nil {
		return fmt.Errorf("AndroidManifest.xml has no launcher activity, so the auth_return_url deep link cannot be declared")
	}
	activity.setAttr("android:launchMode", "singleTop")
	if activity.attr("android:exported") == "" {
		activity.setAttr("android:exported", attrTrue)
	}
	for _, filter := range activity.Children {
		if filter.Name != "intent-filter" {
			continue
		}
		for _, el := range filter.Children {
			if el.Name == "data" &&
				strings.EqualFold(el.attr("android:scheme"), u.Scheme) &&
				strings.EqualFold(el.attr("android:host"), u.Hostname()) {
				return nil
			}
		}
	}
	data := &manifestNode{Name: "data"}
	data.setAttr("android:scheme", u.Scheme)
	data.setAttr("android:host", u.Hostname())
	if u.Port() != "" {
		data.setAttr("android:port", u.Port())
	}
	if path := strings.TrimSuffix(u.Path, "/"); path != "" {
		data.setAttr("android:pathPrefix", path)
	}
	filter := &manifestNode{Name: "intent-filter"}
	if u.Scheme == schemeHTTPS {
		filter.setAttr("android:autoVerify", attrTrue)
	}
	action := &manifestNode{Name: "action"}
	action.setAttr("android:name", "android.intent.action.VIEW")
	filter.Children = append(filter.Children, action)
	for _, category := range []string{
		"android.intent.category.DEFAULT",
		"android.intent.category.BROWSABLE",
	} {
		el := &manifestNode{Name: "category"}
		el.setAttr("android:name", category)
		filter.Children = append(filter.Children, el)
	}
	filter.Children = append(filter.Children, data)
	activity.Children = append(activity.Children, filter)
	return nil
}

// launcherActivity finds the activity that carries MAIN + LAUNCHER,
// falling back to the first activity named *MainActivity.
func launcherActivity(app *manifestNode) *manifestNode {
	var fallback *manifestNode
	for _, child := range app.Children {
		if child.Name != componentActivity && child.Name != componentActivityAlias {
			continue
		}
		if fallback == nil && strings.HasSuffix(child.attr("android:name"), "MainActivity") {
			fallback = child
		}
		for _, filter := range child.Children {
			if filter.Name != "intent-filter" {
				continue
			}
			main, launcher := false, false
			for _, el := range filter.Children {
				if el.Name == "action" && el.attr("android:name") == "android.intent.action.MAIN" {
					main = true
				}
				if el.Name == "category" && el.attr("android:name") == "android.intent.category.LAUNCHER" {
					launcher = true
				}
			}
			if main && launcher {
				return child
			}
		}
	}
	return fallback
}
