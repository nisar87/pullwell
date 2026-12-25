package dm

import (
	"net/http"
	"net/url"
	"strings"
)

// ---- where a login may go ------------------------------------------------------------------------------------------
//
// Cookies and passwords belong to the website they were given for. Go's own client drops them when a redirect leaves that
// site, but the engine also asks other addresses directly: the address a redirect led to, a mirror, the parts of a
// stream. So the header map carries, next to the login, the place it belongs to, and every request is built through
// dlHeadersFor. The rule is Go's: the same host or a subdomain of it, and never from https down to http.

// cookieScopeKey is, like authScopeKey, a header that is never sent: it names the place ("https://example.com") the
// cookies belong to. authScopeKey does the same for the Authorization header; a value without a scheme is a saved site.
const cookieScopeKey = "X-Cookie-Scope"

// dlLoginHeader says whether a header carries a login.
func dlLoginHeader(k string) bool {
	switch strings.ToLower(k) {
	case "cookie", "cookie2", "authorization", "www-authenticate", "proxy-authorization", "proxy-authenticate":
		return true
	}
	return false
}

func dlScopeKeyOf(k string) string {
	if strings.EqualFold(k, "Authorization") {
		return authScopeKey
	}
	return cookieScopeKey
}

// dlBindLogin returns hdr with the place of link written next to every login that has none yet.
func dlBindLogin(link string, hdr map[string]string) map[string]string {
	u, err := url.Parse(link)
	if err != nil || u.Hostname() == "" {
		return hdr
	}
	out := make(map[string]string, len(hdr)+2)
	for k, v := range hdr {
		out[k] = v
	}
	for k := range hdr {
		if !dlLoginHeader(k) {
			continue
		}
		sk := dlScopeKeyOf(k)
		switch sc := out[sk]; {
		case sc == "":
			host := strings.ToLower(u.Hostname())
			if sk == cookieScopeKey {
				host = dlCookieSite(host)
			}
			out[sk] = u.Scheme + "://" + host
		case u.Scheme == "https" && !strings.Contains(sc, "://"): // a saved site, used for an https link
			out[sk] = "https://" + sc
		}
	}
	return out
}

// dlCookieSite is the site that cookies given for host may be used on. Video sites sign in at www.example.com and keep
// the parts at cdn.example.com, where a browser sends the site's cookies too, so a leading "www." does not count. Other
// names are left as they are: a.example.com and b.example.com can belong to different people. Passwords stay with
// the exact host.
func dlCookieSite(host string) string {
	if rest, ok := strings.CutPrefix(host, "www."); ok && strings.Contains(rest, ".") {
		return rest
	}
	return host
}

// dlSavedScope says whether the login in hdr was just taken from the saved ones: its place has no scheme until dlBindLogin
// has seen it.
func dlSavedScope(hdr map[string]string) bool {
	return hdr[authScopeKey] != "" && !strings.Contains(hdr[authScopeKey], "://")
}

// dlWithoutAuth returns hdr without the Authorization header and its place.
func dlWithoutAuth(hdr map[string]string) map[string]string {
	out := make(map[string]string, len(hdr))
	for k, v := range hdr {
		if k != authScopeKey && !strings.EqualFold(k, "Authorization") {
			out[k] = v
		}
	}
	return out
}

// dlLoginGone says whether old holds a login or cookies that now does not.
func dlLoginGone(old, now map[string]string) bool {
	for k, v := range old {
		if dlLoginHeader(k) && now[k] != v {
			return true
		}
	}
	return false
}

// dropForeignLogins takes out of the headers what no address of this download may get: the login and the cookies of the
// website an old link led to. Call it when the link has changed.
func (e *dlEntry) dropForeignLogins() {
	out := make(map[string]string, len(e.Header))
	for k, v := range e.Header {
		out[k] = v
	}
	for k := range e.Header {
		if !dlLoginHeader(k) || e.Header[dlScopeKeyOf(k)] == "" {
			continue
		}
		used := false
		for _, l := range append([]string{e.URL}, e.Mirrors...) {
			u, err := url.Parse(l)
			used = used || err == nil && dlScopeCovers(e.Header[dlScopeKeyOf(k)], u)
		}
		if !used {
			delete(out, k)
			delete(out, dlScopeKeyOf(k))
		}
	}
	e.Header = out
}

func dlScopeCovers(scope string, u *url.URL) bool {
	scheme, host, ok := strings.Cut(scope, "://")
	if !ok {
		scheme, host = "", scope
	}
	return host != "" && (scheme != "https" || u.Scheme == "https") && dlHostCovers(host, u.Hostname())
}

// dlHeadersFor returns the headers of hdr that may be sent to u. A login without a place belongs to u itself.
func dlHeadersFor(u *url.URL, hdr map[string]string) map[string]string {
	out := make(map[string]string, len(hdr))
	for k, v := range hdr {
		if k == authScopeKey || k == cookieScopeKey {
			continue
		}
		if dlLoginHeader(k) {
			if sc := hdr[dlScopeKeyOf(k)]; sc != "" && !dlScopeCovers(sc, u) {
				continue
			}
		}
		out[k] = v
	}
	return out
}

// dlDropForeignLogin takes a password out of hdr that belongs to another site than link's, so a login saved for link's
// own site can be used.
func dlDropForeignLogin(link string, hdr map[string]string) map[string]string {
	u, err := url.Parse(link)
	if err != nil || hdr[authScopeKey] == "" || dlScopeCovers(hdr[authScopeKey], u) {
		return hdr
	}
	return dlWithoutAuth(hdr)
}

// dlRedirectLogin is called for every redirect. Go has already dropped the logins when the host changed; it keeps them when
// the same host goes from https to http, where anybody on the way could read them.
func dlRedirectLogin(r *http.Request, via []*http.Request) {
	if len(via) > 0 && via[0].URL.Scheme == "https" && r.URL.Scheme != "https" {
		for k := range r.Header {
			if dlLoginHeader(k) {
				r.Header.Del(k)
			}
		}
	}
}
