package dm

import (
	"context"
	"net"
	"net/http"
	"net/url"
	"strings"
	"testing"
)

// webManager reaches the names of s through a proxy, as links from the browser may not lead to this computer.
func webManager(t *testing.T, s *namedSites) *dlManager {
	oldP, oldL := H.Proxy, dlLookupHost
	t.Cleanup(func() { H.Proxy, dlLookupHost = oldP, oldL })
	pu, _ := url.Parse(s.URL)
	H.Proxy = func(*http.Request) (*url.URL, error) { return pu, nil }
	dlLookupHost = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.IPv4(192, 0, 2, 1)}, nil }
	return s.manager(t)
}

// The browser holds its own download while it asks us. When the site gives us anything but the file, the browser keeps it.
func TestBrowserKeepsAFileWeGetOnlyAPageFor(t *testing.T) {
	extNoAsk(t)
	s := newNamedSites(t, func(w http.ResponseWriter, r *http.Request, host string) {
		page := func() {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			_, _ = w.Write([]byte("<html>Sign in</html>"))
		}
		switch r.URL.Path {
		case "/page":
			page()
		case "/login": // redirected to the sign-in page of another name
			http.Redirect(w, r, "http://accounts.site.example/ServiceLogin.html", 302)
		case "/ServiceLogin.html":
			page()
		case "/once":
			http.Error(w, "gone", 410)
		case "/form":
			http.Error(w, "post only", 405)
		case "/cut":
			panic(http.ErrAbortHandler)
		case "/broken":
			http.Error(w, "no", 500)
		case "/busy":
			http.Error(w, "one connection only", 503)
		case "/report":
			w.Header().Set("Content-Disposition", `Attachment; filename="report.html"`)
			page()
		default:
			scopeServe(w, r)
		}
	})
	m := webManager(t, s)
	m.mu.Lock()
	m.cfg.MaxActive = 0
	m.mu.Unlock()
	const a = "http://photos.site.example"
	for _, p := range []string{"/page", "/login", "/once", "/form", "/broken", "/cut"} {
		r, err := m.takeFromBrowser(browserLink{URL: a + p, Auto: true, Name: "Photos.zip"})
		if err == nil {
			t.Errorf("%s was taken: %v", p, r)
		}
	}
	for _, p := range []string{"/busy", "/report", "/file.zip"} {
		if _, err := m.takeFromBrowser(browserLink{URL: a + p, Auto: true}); err != nil {
			t.Errorf("%s was not taken: %v", p, err)
		}
	}
	// a link the person picked by hand is a wish to have just that
	if _, err := m.addFromBrowser(a+"/page", "", "", "", ""); err != nil {
		t.Error(err)
	}
	_, err := m.takeFromBrowser(browserLink{URL: a + "/page", Auto: true})
	if err == nil || !strings.Contains(err.Error(), "refused") { // the extension looks for this word
		t.Error(err)
	}
}

// The address the browser was led to is used when it works without the sign-in of the first one, with its own cookies only.
func TestAddressBehindTheSignInIsUsed(t *testing.T) {
	extNoAsk(t)
	s := newNamedSites(t, func(w http.ResponseWriter, r *http.Request, host string) {
		if host == "files.example.net" && r.URL.Path == "/signed" {
			scopeServe(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>Sign in</html>"))
	})
	m := webManager(t, s)
	b := browserLink{URL: "http://photos.site.example/a", Cookie: "photos=SECRET", Auto: true, FinalURL: "http://files.example.net/signed", FinalCookie: "files=1"}
	r, err := m.takeFromBrowser(b)
	if err != nil {
		t.Fatal(err)
	}
	scopeDone(t, m, r["id"].(string))
	for _, c := range s.got["files.example.net"] {
		if c != "files=1" {
			t.Errorf("the second site got %q", c)
		}
	}
	for _, bad := range []string{"", b.URL, "http://files.example.net/other", "http://127.0.0.1/signed", "file:///c:/x", "javascript:1", "http://"} {
		b.FinalURL = bad
		if _, err := m.takeFromBrowser(b); err == nil {
			t.Errorf("taken with the final address %q", bad)
		}
	}
	b.FinalURL, b.Auto = "http://files.example.net/signed", false
	if r, err := m.takeFromBrowser(b); err != nil {
		t.Error(err)
	} else if func() string { m.mu.Lock(); defer m.mu.Unlock(); return m.find(r["id"].(string)).URL }() != b.URL {
		t.Error("a link picked by hand was changed")
	}
}
