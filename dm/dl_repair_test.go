package dm

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// repairSites: old.local always asks for a login, new.local gives the file to anybody, closed.local and old.local give it
// to ann:pw.
func repairSites(t *testing.T) (*namedSites, *dlManager) {
	s := newNamedSites(t, func(w http.ResponseWriter, r *http.Request, host string) {
		u, p, _ := r.BasicAuth()
		if host != "new.local" && (u != "ann" || p != "pw") {
			http.Error(w, "no", 401)
			return
		}
		http.ServeContent(w, r, "f.bin", time.Unix(1e9, 0), strings.NewReader(strings.Repeat("x", 9000)))
	})
	return s, s.manager(t)
}

func (s *namedSites) sent(host string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.got[host]...)
}

func addReq(t *testing.T, m *dlManager, a dlAdd) string {
	t.Helper()
	a.Force = true
	out, err := m.handle(dlReq{Action: "add", dlAdd: a})
	if err != nil {
		t.Fatal(err)
	}
	return out["added"].([]*dlItem)[0].ID
}

func do(t *testing.T, m *dlManager, r dlReq) {
	t.Helper()
	if _, err := m.handle(r); err != nil {
		t.Fatal(err)
	}
}

func headerOf(m *dlManager, id string) map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.find(id).Header
}

// A new link on another website does not take the login and the cookies of the old one along.
func TestNewLinkOnAnotherSiteGetsNoOldLogin(t *testing.T) {
	s, m := repairSites(t)
	for name, a := range map[string]dlAdd{
		"typed":   {URL: "http://old.local/a.bin", User: "ann", Pass: "wrong"},
		"in link": {URL: "http://ann:wrong@old.local/a.bin"},
		"browser": {URL: "http://old.local/a.bin", Header: map[string]string{"Authorization": "Bearer tok", "Cookie": "session=1", "Referer": "http://old.local/"}},
	} {
		id := addReq(t, m, a)
		waitState(t, m, id, "error", 20*time.Second)
		do(t, m, dlReq{Action: "relink", ID: id, dlAdd: dlAdd{URL: "http://new.local/a.bin"}})
		h := headerOf(m, id)
		if h["Authorization"] != "" || h["Cookie"] != "" || h[authScopeKey] != "" || h[cookieScopeKey] != "" {
			t.Errorf("%s: the old login is still with the download", name)
		}
		waitState(t, m, id, "done", 20*time.Second)
	}
	if got := s.sent("new.local"); len(got) != 0 {
		t.Fatalf("the new website was sent %d login value(s) of the old one", len(got))
	}
}

// The same site keeps its login; a site with a saved login gets that one, at once.
func TestNewLinkUsesTheLoginOfItsSite(t *testing.T) {
	_, m := repairSites(t)
	id := addReq(t, m, dlAdd{URL: "http://old.local/a.bin", User: "ann", Pass: "wrong", Header: map[string]string{"Cookie": "a=b"}})
	waitState(t, m, id, "error", 20*time.Second)
	do(t, m, dlReq{Action: "relink", ID: id, dlAdd: dlAdd{URL: "http://old.local/b.bin"}})
	if h := headerOf(m, id); h["Authorization"] != dlBasicAuth("ann", "wrong") || h["Cookie"] != "a=b" {
		t.Fatal("the login of the same website was dropped")
	}
	waitState(t, m, id, "error", 20*time.Second)
	do(t, m, dlReq{Action: "loginSet", Host: "closed.local", dlAdd: dlAdd{User: "ann", Pass: "pw"}})
	do(t, m, dlReq{Action: "relink", ID: id, dlAdd: dlAdd{URL: "http://closed.local/a.bin"}})
	waitState(t, m, id, "done", 20*time.Second)
}

// "Add a login…" on a failed download replaces the login of that download, whatever its origin, and of no other.
func TestLoginSavedFromADownloadReplacesItsOwn(t *testing.T) {
	_, m := repairSites(t)
	cases := map[string]dlAdd{
		"typed":   {URL: "http://old.local/a.bin", User: "ann", Pass: "wrong"},
		"in link": {URL: "http://ann:wrong@old.local/b.bin"},
		"browser": {URL: "http://old.local/c.bin", Header: map[string]string{"Authorization": "Bearer tok", "Cookie": "session=1"}},
	}
	other := addReq(t, m, dlAdd{URL: "http://old.local/other.bin", User: "ann", Pass: "wrong"})
	waitState(t, m, other, "error", 20*time.Second)
	for name, a := range cases {
		id := addReq(t, m, a)
		waitState(t, m, id, "error", 20*time.Second)
		// a login for another website changes nothing
		do(t, m, dlReq{Action: "loginSet", ID: id, Host: "elsewhere.local", dlAdd: dlAdd{User: "ann", Pass: "pw"}})
		if h := headerOf(m, id); h["Authorization"] == "" || h["Authorization"] == dlBasicAuth("ann", "pw") {
			t.Fatalf("%s: a login for another website was applied", name)
		}
		do(t, m, dlReq{Action: "loginSet", ID: id, Host: "old.local", dlAdd: dlAdd{User: "ann", Pass: "pw"}})
		if h := headerOf(m, id); a.Header["Cookie"] != "" && h["Cookie"] != "session=1" {
			t.Fatalf("%s: the cookies were touched", name)
		}
		do(t, m, dlReq{Action: "retry", ID: id})
		waitState(t, m, id, "done", 20*time.Second)
	}
	do(t, m, dlReq{Action: "retry", ID: other})
	time.Sleep(700 * time.Millisecond)
	waitState(t, m, other, "error", 20*time.Second)
	if headerOf(m, other)["Authorization"] != dlBasicAuth("ann", "wrong") {
		t.Fatal("the typed login of another download was replaced")
	}
}

// The place that is written next to a login does not hide that it came from the saved ones.
func TestSavedLoginOfAnHTTPSDownloadIsStillFollowed(t *testing.T) {
	_, m := repairSites(t)
	no := false
	set := func(pass string) {
		do(t, m, dlReq{Action: "loginSet", Host: "example.com", dlAdd: dlAdd{User: "u", Pass: pass}})
	}
	set("old")
	saved := addReq(t, m, dlAdd{URL: "https://dl.example.com/f.zip", Start: &no})
	typed := addReq(t, m, dlAdd{URL: "https://dl.example.com/g.zip", Start: &no, User: "me", Pass: "own"})
	m.mu.Lock()
	m.cfg.MaxActive = 0
	m.mu.Unlock()
	if h := headerOf(m, saved); h["Authorization"] != dlBasicAuth("u", "old") || h[authScopeKey] != "https://example.com" {
		t.Fatal("not added with the saved login")
	}
	set("new")
	for _, id := range []string{saved, typed} {
		do(t, m, dlReq{Action: "resume", ID: id})
	}
	if h := headerOf(m, saved); h["Authorization"] != dlBasicAuth("u", "new") || h[authScopeKey] != "https://example.com" {
		t.Fatal("the changed login is not used")
	}
	do(t, m, dlReq{Action: "loginRemove", Host: "example.com"})
	for _, id := range []string{saved, typed} {
		do(t, m, dlReq{Action: "pause", ID: id})
		do(t, m, dlReq{Action: "resume", ID: id})
	}
	if headerOf(m, saved)["Authorization"] != "" {
		t.Fatal("a removed login is still used")
	}
	if headerOf(m, typed)["Authorization"] != dlBasicAuth("me", "own") {
		t.Fatal("a typed login was replaced")
	}
}

// Moving a torrent into its own folder would copy it into itself without end.
func TestSetDirRefusesItsOwnFolder(t *testing.T) {
	m := newTestMgr(t, newSimEnv())
	own := filepath.Join(t.TempDir(), "Demo")
	if err := os.MkdirAll(filepath.Join(own, "inside"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(own, link); err != nil {
		link = own
	}
	e := &dlEntry{}
	e.ID, e.Kind, e.Path, e.State, e.Done, e.Name = "t", "torrent", own, "paused", 5, "Demo"
	m.mu.Lock()
	m.items = append(m.items, e)
	m.mu.Unlock()
	for _, d := range []string{own, filepath.Join(own, "sub", "deeper"), filepath.Join(own, "inside"), filepath.Join(link, "sub")} {
		if _, err := setDirReq(m, "t", d); err == nil || !strings.Contains(err.Error(), "inside the download's own folder") {
			t.Fatalf("%s: %v", d, err)
		}
	}
	if left := leftIn(t, own); len(left) != 1 {
		t.Fatalf("something was made in the folder: %v", left)
	}
	if _, err := setDirReq(m, "t", own+"2"); err != nil {
		t.Fatalf("a neighbour with a similar name: %v", err)
	}
}

// The lines that are no links are named, so the window can leave them in the box.
func TestAddNamesTheLinesItCouldNotUse(t *testing.T) {
	_, m := repairSites(t)
	no := false
	out, err := m.handle(dlReq{Action: "add", URLs: []string{"http://new.local/a.bin", "garbage", "http://new.local/[1-900].bin", "http://new.local/a.bin", "magnet:?dn=nothing"}, dlAdd: dlAdd{Start: &no}})
	if err != nil {
		t.Fatal(err)
	}
	if bad := out["bad"].([]string); len(out["added"].([]*dlItem)) != 1 || out["skipped"] != 1 || strings.Join(bad, "|") != "http://new.local/[1-900].bin|garbage|magnet:?dn=nothing" {
		t.Fatalf("%d added, skipped %v, bad %q", len(out["added"].([]*dlItem)), out["skipped"], bad)
	}
	if _, err := m.handle(dlReq{Action: "add", URLs: []string{"garbage", "more garbage"}}); err == nil {
		t.Fatal("nothing usable must be an error")
	}
}

func TestStartOverIsOfferedWhenTheFileChanged(t *testing.T) {
	for err, want := range map[error]string{errDlExpired: "link", errDlChanged: "restart", errDlNoRange: "restart", dlHTTPErr{Code: 403}: "login"} {
		if got := dlFixFor(dlErrClass(err), err); got != want {
			t.Errorf("%v: %q", err, got)
		}
	}
}

// A version before the mark wrote only the site of a saved login: after an upgrade it still counts as saved.
func TestSavedLoginFromAnOlderListIsFollowed(t *testing.T) {
	newTestMgr(t, newSimEnv())
	for _, u := range []string{"http://example.com/a.zip", "https://example.com/a.zip"} {
		for _, how := range []string{"relink", "mirror"} {
			for _, saved := range []bool{false, true} {
				if saved {
					if err := savedLogins.set("example.com", "u", "new"); err != nil {
						t.Fatal(err)
					}
				} else {
					_ = savedLogins.remove("example.com")
				}
				e := dlLoadedEntry(dlItem{ID: "x", URL: u, State: "paused", Mirrors: []string{u + "2"},
					Header: map[string]string{"Authorization": "Basic b2xk", authScopeKey: "example.com"}})
				m := &dlManager{items: []*dlEntry{e}}
				if how == "relink" {
					if err := m.relink("x", u+"3", nil); err != nil {
						t.Fatal(err)
					}
				} else if !m.rotateMirror(e) {
					t.Fatal("no mirror")
				}
				want := ""
				if saved {
					want = dlBasicAuth("u", "new")
				}
				if e.Header["Authorization"] != want || e.SavedAuth != saved {
					t.Errorf("%s %s, a login is saved: %v: the old login is still used", u, how, saved)
				}
			}
		}
	}
}

// A login that was replaced or dropped is not left in the last good copy of the list or of the saved logins.
func TestReplacedLoginIsNotLeftInTheCopies(t *testing.T) {
	const old, cookie = "old-password-1", "session=old-cookie-1"
	for name, change := range map[string]func(m *dlManager, id string) error{
		"replaced from the download": func(m *dlManager, id string) error {
			_, err := m.handle(dlReq{Action: "loginSet", ID: id, Host: "example.com", dlAdd: dlAdd{User: "u", Pass: "new"}})
			return err
		},
		"changed and resumed": func(m *dlManager, id string) error {
			if err := savedLogins.set("example.com", "u", "new"); err != nil {
				return err
			}
			return m.resume(id)
		},
		"changed in Options": func(m *dlManager, id string) error {
			_, err := m.handle(dlReq{Action: "loginSet", Host: "example.com", dlAdd: dlAdd{User: "u", Pass: "new"}})
			return err
		},
		"removed in Options": func(m *dlManager, id string) error {
			_, err := m.handle(dlReq{Action: "loginRemove", Host: "example.com"})
			return err
		},
		"new link": func(m *dlManager, id string) error { return m.relink(id, "https://other.example/f", nil) },
	} {
		m := newTestMgr(t, newSimEnv())
		if err := savedLogins.set("example.com", "u", old); err != nil {
			t.Fatal(err)
		}
		loginsBefore, _ := os.ReadFile(loginsFile())
		no := false
		id := addReq(t, m, dlAdd{URL: "https://example.com/f?key=old-key-1", Start: &no, Header: map[string]string{"Cookie": cookie}})
		m.mu.Lock()
		m.cfg.MaxActive = 0
		m.mu.Unlock()
		m.save()
		m.mu.Lock()
		m.seq++
		m.mu.Unlock()
		m.save() // now the copy has them too
		list := filepath.Join(H.Root, "data", "downloads.json")
		if b, _ := os.ReadFile(list + ".bak"); !strings.Contains(string(b), dlBasicAuth("u", old)) {
			t.Fatalf("%s: the test does not see the login in the copy", name)
		}
		if err := change(m, id); err != nil {
			t.Fatal(name, err)
		}
		m.save()
		for _, f := range []string{list, list + ".bak"} {
			b, _ := os.ReadFile(f)
			if strings.Contains(string(b), dlBasicAuth("u", old)) {
				t.Errorf("%s: the old login is still in %s", name, filepath.Base(f))
			}
			if name == "new link" && (strings.Contains(string(b), cookie) || strings.Contains(string(b), "old-key-1")) {
				t.Errorf("%s: the old cookies or link are still in %s", name, filepath.Base(f))
			}
		}
		if name == "new link" {
			continue
		}
		b, _ := os.ReadFile(loginsFile() + ".bak")
		for _, l := range strings.Split(string(loginsBefore), "\n") {
			if strings.Contains(l, `"secret"`) && strings.Contains(string(b), strings.TrimSpace(l)) {
				t.Errorf("%s: the old password is still in the copy of the saved logins", name)
			}
		}
	}
}

// One bad mirror is named; the links are not blamed for it, and none is added half.
func TestBadMirrorIsNamed(t *testing.T) {
	_, m := repairSites(t)
	no := false
	_, err := m.handle(dlReq{Action: "add", URLs: []string{"http://new.local/a.bin", "http://new.local/b.bin"}, dlAdd: dlAdd{Start: &no, Mirrors: []string{"http://old.local/a.bin", "nonsense"}}})
	if err == nil || err.Error() != "This mirror address cannot be used: nonsense" || len(m.views()) != 0 {
		t.Fatalf("%v, %d on the list", err, len(m.views()))
	}
}

func TestAnswerOfAWebsiteIsASentence(t *testing.T) {
	if s := (dlHTTPErr{Code: 404}).Error(); s != "The website answered 404 Not Found." {
		t.Fatal(s)
	}
	if s := (dlHTTPErr{Code: 599}).Error(); s != "The website answered 599." {
		t.Fatal(s)
	}
}

// "Resume" on a download that waits for its next try uses the login as it is saved now.
func TestWaitingDownloadTakesTheChangedLogin(t *testing.T) {
	newTestMgr(t, newSimEnv())
	if err := savedLogins.set("example.com", "u", "new"); err != nil {
		t.Fatal(err)
	}
	e := dlLoadedEntry(dlItem{ID: "x", URL: "https://example.com/a", State: "queued", SavedAuth: true,
		Header: map[string]string{"Authorization": "Basic b2xk", authScopeKey: "https://example.com"}})
	e.RetryAt = time.Now().Unix() + 600
	m := &dlManager{items: []*dlEntry{e}}
	if err := m.resume("x"); err != nil {
		t.Fatal(err)
	}
	if e.Header["Authorization"] != dlBasicAuth("u", "new") || !m.scrub {
		t.Fatal("the old login is still used")
	}
}

// A saved login is not sent to an http mirror of an https link, and it is there again when the download comes back; so
// it is after a mirror on a website without a saved login.
func TestSavedLoginOverMirrorsAndBack(t *testing.T) {
	newTestMgr(t, newSimEnv())
	if err := savedLogins.set("example.com", "u", "pw"); err != nil {
		t.Fatal(err)
	}
	for _, mirror := range []string{"http://example.com/a", "http://files.example.com/a", "https://other.example/a"} {
		e := dlLoadedEntry(dlItem{ID: "x", URL: "https://example.com/a", State: "paused", Mirrors: []string{mirror}})
		m := &dlManager{items: []*dlEntry{e}}
		e.useSavedLogin()
		for i, want := range []bool{true, false, true} {
			if i > 0 && !m.rotateMirror(e) {
				t.Fatal("no mirror")
			}
			if got := e.Header["Authorization"] != ""; got != want {
				t.Errorf("mirror %s, step %d: a login is sent: %v", mirror, i, got)
			}
		}
	}
	// an http link of its own does get it
	e := dlLoadedEntry(dlItem{ID: "x", URL: "http://example.com/a", State: "paused"})
	if e.useSavedLogin(); e.Header["Authorization"] == "" {
		t.Error("an http link gets no saved login")
	}
}

func TestAddressInAMessageIsShortAndHasNoPassword(t *testing.T) {
	for in, want := range map[string]string{
		"ftpx://ann:pw@host/a@b": "ftpx://host/a@b", "ann:pw@host": "host", "nonsense": "nonsense",
		"x://" + strings.Repeat("é", 300): "x://" + strings.Repeat("é", 115) + "…",
	} {
		if got := dlShortAddr(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}
