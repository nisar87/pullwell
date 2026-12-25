package dm

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// namedSites serves several website names from one local server and remembers which login each name was sent.
type namedSites struct {
	*httptest.Server
	mu  sync.Mutex
	got map[string][]string // host -> every Cookie and Authorization value it received
	hit map[string]int
}

func newNamedSites(t *testing.T, h func(w http.ResponseWriter, r *http.Request, host string)) *namedSites {
	s := &namedSites{got: map[string][]string{}, hit: map[string]int{}}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := strings.Cut(r.Host, ":")
		s.mu.Lock()
		s.hit[host]++
		for _, k := range []string{"Cookie", "Authorization"} {
			if v := r.Header.Get(k); v != "" {
				s.got[host] = append(s.got[host], v)
			}
		}
		for k := range r.Header {
			if strings.HasSuffix(k, "-Scope") {
				s.got[host] = append(s.got[host], k)
			}
		}
		s.mu.Unlock()
		h(w, r, host)
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *namedSites) lines() []dlLine {
	return []dlLine{{Name: "A", Kind: "ethernet", Dial: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, network, s.Listener.Addr().String())
	}}}
}

func (s *namedSites) manager(t *testing.T) *dlManager {
	old := H.Root
	H.Root = t.TempDir()
	t.Cleanup(func() { H.Root = old })
	m := newDlManager(s.lines)
	m.cfg.Dir = H.Root
	m.startLoop()
	t.Cleanup(m.shutdown)
	return m
}

// check: host was asked, and got a login exactly when want says so.
func (s *namedSites) check(t *testing.T, host string, want bool) {
	t.Helper()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.hit[host] == 0 {
		t.Errorf("%s was never asked", host)
	}
	if got := len(s.got[host]) > 0; got != want {
		t.Errorf("%s received %v; a login there: want %v", host, s.got[host], want)
	}
}

var scopeData = bytes.Repeat([]byte("0123456789abcdef"), 200000) // 3.2 MB: several pieces

func scopeServe(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("ETag", `"x"`)
	w.Header().Set("Content-Type", "application/octet-stream")
	http.ServeContent(w, r, "f.bin", time.Unix(1e9, 0), bytes.NewReader(scopeData))
}

func scopeAdd(t *testing.T, m *dlManager, a dlAdd) string {
	t.Helper()
	a.User, a.Pass, a.Header = "me", "secret", map[string]string{"Cookie": "session=SECRET"}
	it, err := m.add(a)
	if err != nil {
		t.Fatal(err)
	}
	return it.ID
}

func scopeDone(t *testing.T, m *dlManager, id string) {
	t.Helper()
	v := waitState(t, m, id, "done", 30*time.Second)
	if b, _ := os.ReadFile(v.Path); !bytes.Equal(b, scopeData) {
		t.Fatalf("the file is wrong (%d bytes)", len(b))
	}
}

func TestLoginStaysWithItsSiteAfterARedirect(t *testing.T) {
	for _, c := range []struct {
		to    string
		login bool
	}{{"other.local", false}, {"cdn.site.local", false}, {"eu.shop.site.local", true}, {"shop.site.local", true}, {"evilshop.site.local", false}} {
		for _, ranges := range []bool{true, false} {
			s := newNamedSites(t, func(w http.ResponseWriter, r *http.Request, host string) {
				if r.URL.Path == "/start" {
					http.Redirect(w, r, "http://"+c.to+"/f.bin", 302)
					return
				}
				if !ranges { // the single connection path
					w.Header().Set("Content-Type", "application/octet-stream")
					w.Write(scopeData)
					return
				}
				scopeServe(w, r)
			})
			m := s.manager(t)
			scopeDone(t, m, scopeAdd(t, m, dlAdd{URL: "http://shop.site.local/start"}))
			s.check(t, "shop.site.local", true)
			s.check(t, c.to, c.login)
			m.shutdown() // the next one changes the folder both would save to
		}
	}
}

func TestLoginIsNotGivenToAMirrorOrANewLinkElsewhere(t *testing.T) {
	s := newNamedSites(t, func(w http.ResponseWriter, r *http.Request, host string) {
		if host == "www.site.local" {
			http.NotFound(w, r)
			return
		}
		scopeServe(w, r)
	})
	m := s.manager(t)
	scopeDone(t, m, scopeAdd(t, m, dlAdd{URL: "http://www.site.local/f.bin", Mirrors: []string{"http://mirror.local/f.bin"}}))
	s.check(t, "www.site.local", true)
	s.check(t, "mirror.local", false)

	id := scopeAdd(t, m, dlAdd{URL: "http://www.site.local/old.bin"})
	waitState(t, m, id, "error", 20*time.Second)
	m.save() // what is kept on the disk knows where the login belongs
	m2 := newDlManager(s.lines)
	m2.load()
	m2.startLoop()
	defer m2.shutdown()
	if err := m2.relink(id, "http://new.local/f.bin", nil); err != nil {
		t.Fatal(err)
	}
	scopeDone(t, m2, id)
	s.check(t, "new.local", false)
}

func hlsEncryptForTest(t *testing.T, b, key []byte, seq byte) []byte {
	pad := aes.BlockSize - len(b)%aes.BlockSize
	b = append(b, bytes.Repeat([]byte{byte(pad)}, pad)...)
	blk, err := aes.NewCipher(key)
	if err != nil {
		t.Error(err)
		return nil
	}
	iv := make([]byte, 16)
	iv[15] = seq
	cipher.NewCBCEncrypter(blk, iv).CryptBlocks(b, b)
	return b
}

func TestStreamPartsElsewhereGetNoLogin(t *testing.T) {
	key := []byte("0123456789abcdef")
	s := newNamedSites(t, func(w http.ResponseWriter, r *http.Request, host string) {
		switch {
		case r.URL.Path == "/start":
			http.Redirect(w, r, "http://list.local/v.m3u8", 302)
		case strings.HasSuffix(r.URL.Path, ".m3u8"):
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXT-X-TARGETDURATION:4\n#EXT-X-MAP:URI=\"http://init.local/i.mp4\"\n#EXTINF:4,\nhttp://a.www.site.local/1.ts\n#EXT-X-KEY:METHOD=AES-128,URI=\"http://key.local/k\"\n#EXTINF:4,\nhttp://parts.local/2.ts\n#EXT-X-ENDLIST\n")
		case host == "key.local":
			w.Write(key)
		case host == "parts.local":
			w.Write(hlsEncryptForTest(t, bytes.Repeat([]byte("b"), 1000), key, 1))
		default:
			w.Write(bytes.Repeat([]byte("a"), 1000))
		}
	})
	m := s.manager(t)
	waitState(t, m, scopeAdd(t, m, dlAdd{URL: "http://www.site.local/start"}), "done", 30*time.Second)
	s.check(t, "www.site.local", true)
	s.check(t, "a.www.site.local", true)
	for _, h := range []string{"list.local", "init.local", "key.local", "parts.local"} {
		s.check(t, h, false)
	}
	// the "add" box reads the same stream
	if p, err := m.probe("http://www.site.local/start", map[string]string{"Cookie": "session=SECRET"}, 0); err != nil || p["ok"] != true {
		t.Fatal(p, err)
	}
	s.check(t, "list.local", false)
}

func TestMetalinkLoginStaysWithTheList(t *testing.T) {
	s := newNamedSites(t, func(w http.ResponseWriter, r *http.Request, host string) {
		if strings.HasSuffix(r.URL.Path, ".meta4") {
			io.WriteString(w, `<metalink xmlns="urn:ietf:params:xml:ns:metalink"><file name="f.bin"><url>http://files.local/f.bin</url></file></metalink>`)
			return
		}
		scopeServe(w, r)
	})
	m := s.manager(t)
	its, _, err := m.addMetalink("http://www.site.local/x.meta4", dlAdd{User: "me", Pass: "secret", Header: map[string]string{"Cookie": "session=SECRET"}})
	if err != nil || len(its) != 1 {
		t.Fatal(its, err)
	}
	scopeDone(t, m, its[0].ID)
	s.check(t, "www.site.local", true)
	s.check(t, "files.local", false)
}

func TestTorrentLinkSendsNoScopeMarker(t *testing.T) {
	s := newNamedSites(t, func(w http.ResponseWriter, r *http.Request, host string) {
		if host == "www.site.local" {
			http.Redirect(w, r, "http://other.local/x.torrent", 302)
		}
	})
	hdr := map[string]string{"Authorization": "Basic abc", authScopeKey: "site.local"}
	bt := newBtTask(btSpec{TorrentURL: "http://www.site.local/x.torrent", Header: hdr}, namedEnv{s.lines()})
	_, _ = bt.loadTorrentURL(context.Background())
	s.check(t, "other.local", false)
	s.mu.Lock()
	defer s.mu.Unlock()
	if g := s.got["www.site.local"]; len(g) != 1 || g[0] != "Basic abc" {
		t.Fatalf("the site itself got %v", g)
	}
}

type namedEnv struct{ ls []dlLine }

func (e namedEnv) Lines() []dlLine                                  { return e.ls }
func (e namedEnv) Limit(ctx context.Context, _ string, _ int) error { return ctx.Err() }
func (e namedEnv) HostLocked(string) bool                           { return false }
func (e namedEnv) LockHost(string)                                  {}
func (e namedEnv) Changed()                                         {}

// A storage address that works once: every request has to come through the link again (as it does when the storage
// site wants something only the redirect gives).
func TestRefusedStorageAddressIsAskedThroughTheLink(t *testing.T) {
	for _, ranges := range []bool{true, false} {
		var mu sync.Mutex
		n, valid := 0, map[string]bool{}
		s := newNamedSites(t, func(w http.ResponseWriter, r *http.Request, host string) {
			mu.Lock()
			defer mu.Unlock()
			if host == "www.site.local" {
				if r.Header.Get("Cookie") == "" {
					http.Error(w, "sign in", 403)
					return
				}
				n++
				k := fmt.Sprint(n)
				valid[k] = true
				http.Redirect(w, r, "http://store.local/f.bin?k="+k, 302)
				return
			}
			k := r.URL.Query().Get("k")
			if !valid[k] {
				http.Error(w, "used", 403)
				return
			}
			delete(valid, k)
			if ranges {
				scopeServe(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/octet-stream")
			w.Write(scopeData)
		})
		m := s.manager(t)
		scopeDone(t, m, scopeAdd(t, m, dlAdd{URL: "http://www.site.local/get?id=7"}))
		s.check(t, "store.local", false)
		m.shutdown()
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestLoginIsNeverSentOverPlainHTTPWhenGivenForHTTPS(t *testing.T) {
	hdr := dlBindLogin("https://Site.example/f", map[string]string{"Cookie": "c", "Authorization": "a", "Referer": "https://site.example/"})
	ask := func(link string) http.Header {
		r, err := dlRequest(context.Background(), link, hdr)
		if err != nil {
			t.Fatal(err)
		}
		return r.Header
	}
	if h := ask("https://dl.site.example/f"); h.Get("Cookie") != "c" || h.Get("Authorization") != "a" {
		t.Error("https keeps the login")
	}
	if h := ask("http://site.example/f"); h.Get("Cookie") != "" || h.Get("Authorization") != "" || h.Get("Referer") == "" {
		t.Errorf("http must not get it: %v", h)
	}
	up := dlBindLogin("http://site.example/f", map[string]string{"Cookie": "c"})
	if r, _ := dlRequest(context.Background(), "https://site.example/f", up); r.Header.Get("Cookie") != "c" {
		t.Error("from http up to https the login stays")
	}
	// the same inside a redirect that the client follows by itself
	c := dlLineClient(dlLine{}, true)
	seen := map[string]string{}
	c.Transport = roundTrip(func(r *http.Request) (*http.Response, error) {
		seen[r.URL.String()] = r.Header.Get("Cookie") + r.Header.Get("Authorization")
		resp := &http.Response{StatusCode: 200, Header: http.Header{}, Body: http.NoBody, Request: r}
		if r.URL.Path == "/f" {
			resp.StatusCode = 302
			resp.Header.Set("Location", "http://site.example/plain")
		}
		return resp, nil
	})
	r, _ := dlRequest(context.Background(), "https://site.example/f", hdr)
	if _, err := c.Do(r); err != nil {
		t.Fatal(err)
	}
	if len(seen["https://site.example/f"]) != 2 || seen["http://site.example/plain"] != "" {
		t.Errorf("%v", seen)
	}
}

func TestSavedLoginOfAnHTTPSLinkIsBoundToHTTPS(t *testing.T) {
	m := newTestMgr(t, newSimEnv())
	if err := savedLogins.set("example.com", "u", "p"); err != nil {
		t.Fatal(err)
	}
	no := false
	it, err := m.add(dlAdd{URL: "https://dl.example.com/f.zip", Start: &no})
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	h := m.find(it.ID).Header
	m.mu.Unlock()
	if h[authScopeKey] != "https://example.com" {
		t.Fatalf("%v", h[authScopeKey])
	}
	// a password that came along for another site does not hide the saved one
	it, err = m.add(dlAdd{URL: "https://example.com/g.zip", Start: &no, Header: map[string]string{"Authorization": "Basic zzz", authScopeKey: "https://lists.net"}})
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	h = m.find(it.ID).Header
	m.mu.Unlock()
	if h["Authorization"] != dlBasicAuth("u", "p") {
		t.Fatal("the saved login was not used")
	}
}

func TestCookiesOfTheWWWNameReachTheSitesOwnParts(t *testing.T) {
	hdr := dlBindLogin("https://www.example.com/v.m3u8", map[string]string{"Cookie": "a=b", "Authorization": "Basic x"})
	for link, want := range map[string][2]bool{ // cookie, password
		"https://www.example.com/1.ts":      {true, true},
		"https://cdn.example.com/1.ts":      {true, false},
		"https://example.com/1.ts":          {true, false},
		"http://cdn.example.com/1.ts":       {false, false},
		"https://cdn.example.net/1.ts":      {false, false},
		"https://notexample.com/1.ts":       {false, false},
		"https://example.com.evil.net/1.ts": {false, false},
	} {
		r, err := dlRequest(context.Background(), link, hdr)
		if err != nil {
			t.Fatal(err)
		}
		if got := [2]bool{r.Header.Get("Cookie") != "", r.Header.Get("Authorization") != ""}; got != want {
			t.Errorf("%s: cookie and password sent: %v, want %v", link, got, want)
		}
	}
	other := dlBindLogin("https://a.example.com/v", map[string]string{"Cookie": "a=b"})
	if r, _ := dlRequest(context.Background(), "https://b.example.com/v", other); r.Header.Get("Cookie") != "" {
		t.Error("cookies of one name went to its neighbour")
	}
	if dlCookieSite("www.com") != "www.com" || dlCookieSite("www.local") != "www.local" {
		t.Error("a whole top-level name is not a site")
	}
}
