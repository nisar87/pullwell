package dm

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

type extEnv struct {
	t   *testing.T
	srv *httptest.Server
	m   *dlManager
}

func newExtEnv(t *testing.T) *extEnv {
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	old, oldExt := dlMgr, ext
	dlMgr, ext = m, &extStore{MinMB: 5, NoAsk: true}
	t.Cleanup(func() { dlMgr, ext = old, oldExt })
	mux := http.NewServeMux()
	registerExtRoutes(mux)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &extEnv{t, srv, m}
}

func (e *extEnv) call(method, path, origin, token string, body any) (int, map[string]any) {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req, _ := http.NewRequest(method, e.srv.URL+path, rd)
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&out)
	return resp.StatusCode, out
}

const extO = "chrome-extension://abcdef"

func (e *extEnv) pairNow() string {
	code, _ := ext.newCode()
	st, out := e.call("POST", "/ext/pair", extO, "", map[string]string{"code": code, "name": "Chrome"})
	if st != 200 {
		e.t.Fatalf("pair: %d %v", st, out)
	}
	return out["token"].(string)
}

func TestExtPairingAndAuth(t *testing.T) {
	e := newExtEnv(t)
	if st, _ := e.call("GET", "/ext/status", extO, "", nil); st != 401 {
		t.Fatalf("status without token: %d", st)
	}
	tok := e.pairNow()
	if st, out := e.call("GET", "/ext/status", extO, tok, nil); st != 200 || out["minMB"].(float64) != 5 {
		t.Fatalf("status: %d %v", st, out)
	}
	if st, _ := e.call("GET", "/ext/status", extO, tok+"x", nil); st != 401 {
		t.Fatal("a wrong token was accepted")
	}
	// the code works only once
	code, _ := ext.newCode()
	e.call("POST", "/ext/pair", extO, "", map[string]string{"code": code})
	if st, _ := e.call("POST", "/ext/pair", extO, "", map[string]string{"code": code}); st != 403 {
		t.Fatal("a code was used twice")
	}
	// the token is not stored in plain text
	ext.mu.Lock()
	ext.saveLocked()
	ext.mu.Unlock()
	raw, _ := os.ReadFile(extFile())
	if strings.Contains(string(raw), tok) {
		t.Fatal("token stored in plain text")
	}
	if fi, _ := os.Stat(extFile()); fi != nil && fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("file mode %v", fi.Mode())
	}
}

func TestExtCodeGuessingAndExpiry(t *testing.T) {
	e := newExtEnv(t)
	code, _ := ext.newCode()
	for i := 0; i < 5; i++ {
		if st, _ := e.call("POST", "/ext/pair", extO, "", map[string]string{"code": "0000000000"}); st != 403 {
			t.Fatal("wrong code accepted")
		}
	}
	if st, _ := e.call("POST", "/ext/pair", extO, "", map[string]string{"code": code}); st != 403 {
		t.Fatal("the code still worked after 5 wrong guesses")
	}
	code, _ = ext.newCode()
	ext.mu.Lock()
	ext.codeExp = time.Now().Add(-time.Second)
	ext.mu.Unlock()
	if st, _ := e.call("POST", "/ext/pair", extO, "", map[string]string{"code": code}); st != 403 {
		t.Fatal("an expired code worked")
	}
	// the code can be typed with a dash and capitals
	code, _ = ext.newCode()
	typed := strings.ToUpper(code[:5] + "-" + code[5:])
	if st, _ := e.call("POST", "/ext/pair", extO, "", map[string]string{"code": typed}); st != 200 {
		t.Fatal("formatted code refused")
	}
}

func TestExtOnlyExtensionsMayCall(t *testing.T) {
	e := newExtEnv(t)
	tok := e.pairNow()
	for _, o := range []string{"https://evil.example", "http://127.0.0.1:9196", "http://localhost:9196", "null"} {
		if st, _ := e.call("GET", "/ext/ping", o, "", nil); st != 403 {
			t.Errorf("origin %q allowed on ping", o)
		}
		if st, _ := e.call("GET", "/ext/status", o, tok, nil); st != 403 {
			t.Errorf("origin %q allowed with a valid token", o)
		}
	}
	if st, _ := e.call("GET", "/ext/ping", "moz-extension://x", "", nil); st != 200 {
		t.Error("firefox extension refused")
	}
	if st, _ := e.call("GET", "/ext/ping", "", "", nil); st != 200 {
		t.Error("no origin (a plain tool) refused on ping")
	}
	req, _ := http.NewRequest("OPTIONS", e.srv.URL+"/ext/add", nil)
	req.Header.Set("Origin", extO)
	resp, _ := http.DefaultClient.Do(req)
	if resp.StatusCode != 204 || resp.Header.Get("Access-Control-Allow-Origin") != extO || !strings.Contains(resp.Header.Get("Access-Control-Allow-Headers"), "Authorization") {
		t.Errorf("preflight: %d %v", resp.StatusCode, resp.Header)
	}
}

func TestExtGuessingTokensIsSlowedDown(t *testing.T) {
	e := newExtEnv(t)
	tok := e.pairNow()
	for i := 0; i < 25; i++ {
		e.call("GET", "/ext/status", extO, "bad", nil)
	}
	if st, _ := e.call("GET", "/ext/status", extO, tok, nil); st != 401 {
		t.Fatal("tokens are still being checked at full speed after many wrong ones")
	}
}

func TestExtAddRefusesLocalNetworkAndBadLinks(t *testing.T) {
	e := newExtEnv(t)
	s := newSim(MiB)
	defer s.Close()
	tok := e.pairNow()
	for _, bad := range []string{"file:///etc/passwd", "gopher://x/y", "javascript:alert(1)", "", "not a link"} {
		if st, _ := e.call("POST", "/ext/add", extO, tok, map[string]string{"url": bad}); st != 400 {
			t.Errorf("accepted %q", bad)
		}
	}
	// the simulated server is on the loopback: the link is refused up front (the browser keeps its own download),
	// no row is left behind and no byte reaches the server
	st, out := e.call("POST", "/ext/add", extO, tok, map[string]string{"url": s.URL + "/file.bin", "cookie": "a=b", "referrer": "https://site/"})
	if st != 400 || !strings.Contains(fmt.Sprint(out["error"]), "inside your own network") {
		t.Fatalf("a link into the local network was not refused: %d %v", st, out)
	}
	if s.bytesFrom("127.0.0.1") != 0 {
		t.Fatal("a browser link reached the local network")
	}
	e.m.mu.Lock()
	n := len(e.m.items)
	e.m.mu.Unlock()
	if n != 0 {
		t.Fatalf("the refused link left %d rows behind", n)
	}
}
func TestExtRevoke(t *testing.T) {
	e := newExtEnv(t)
	tok := e.pairNow()
	ext.mu.Lock()
	id := ext.Browsers[0].ID
	ext.mu.Unlock()
	ext.revoke(id)
	if st, _ := e.call("GET", "/ext/status", extO, tok, nil); st != 401 {
		t.Fatal("revoked browser still works")
	}
	tok = e.pairNow()
	if st, _ := e.call("POST", "/ext/unpair", extO, tok, nil); st != 200 {
		t.Fatal("unpair")
	}
	if st, _ := e.call("GET", "/ext/status", extO, tok, nil); st != 401 {
		t.Fatal("unpaired browser still works")
	}
}

func TestExtLimitsAndConfig(t *testing.T) {
	e := newExtEnv(t)
	for i := 0; i < 8; i++ {
		e.call("GET", "/ext/status?ev="+ExtCurrentVersion, extO, e.pairNow(), nil) // browsers that report a version stay
	}
	code, _ := ext.newCode()
	if st, _ := e.call("POST", "/ext/pair", extO, "", map[string]string{"code": code}); st != 403 {
		t.Fatal("more than 8 browsers paired")
	}
	if err := ext.setConfig(-1, false, false); err == nil {
		t.Fatal("negative size accepted")
	}
	if err := ext.setConfig(20, true, false); err != nil {
		t.Fatal(err)
	}
	if v := ext.view(); v["minMB"] != 20 || v["enabled"] != false {
		t.Fatal(v)
	}
}

func TestExtCodeOnlyFromTheWindowAPI(t *testing.T) {
	newExtEnv(t)
	// no route under /ext can create a code
	mux := http.NewServeMux()
	registerExtRoutes(mux)
	srv := httptest.NewServer(mux)
	defer srv.Close()
	for _, p := range []string{"/ext/code", "/ext/newcode"} {
		resp, _ := http.Post(srv.URL+p, "application/json", strings.NewReader("{}"))
		if resp.StatusCode != 404 {
			t.Errorf("%s exists", p)
		}
	}
}

// extNoAsk makes browser downloads start without the "Download file info" box for the rest of a test.
func extNoAsk(t *testing.T) {
	old := ext.NoAsk
	ext.NoAsk = true
	t.Cleanup(func() { ext.NoAsk = old })
}

func TestBrowserDownloadWaitsForTheBox(t *testing.T) {
	m := newTestMgr(t, newSimEnv())
	oldQ := askQ
	askQ = nil
	t.Cleanup(func() { askQ = oldQ })
	old := ext.NoAsk
	ext.NoAsk = false
	t.Cleanup(func() { ext.NoAsk = old })
	link := "http://example.com/big.zip"
	oldShow := H.ShowWindow
	H.ShowWindow = func() {}
	t.Cleanup(func() { H.ShowWindow = oldShow })
	r, err := m.addFromBrowser(link, "https://site/", "a=b", "UA", "big.zip")
	if err != nil || r["asked"] != true {
		t.Fatalf("not asked: %v %v", r, err)
	}
	m.mu.Lock()
	n := len(m.items)
	m.mu.Unlock()
	if n != 0 {
		t.Fatal("a download was added before the person said yes")
	}
	if _, err = m.addFromBrowser(link, "", "", "", ""); err != nil {
		t.Fatal(err)
	}
	a := takeAsk()
	if a == nil || a.URL != link || a.Name != "big.zip" || a.Header["Cookie"] != "a=b" || a.Header["Referer"] != "https://site/" {
		t.Fatalf("the waiting download lost its details: %+v", a)
	}
	if takeAsk() != nil {
		t.Fatal("the same link was asked twice")
	}
	if v := ext.view(); v["ask"] != true {
		t.Fatal(v)
	}
}

func TestCancelledLinkIsNotAskedAboutAgain(t *testing.T) {
	const l = "https://site.example/mydata.zip?sig=abc"
	if recentlyDeclined(l) {
		t.Fatal("a link nobody cancelled must be asked about")
	}
	declineAsk(l)
	if !recentlyDeclined(l) {
		t.Fatal("a cancelled link must be remembered")
	}
	if recentlyDeclined(l + "2") {
		t.Fatal("only the cancelled link is remembered")
	}
	declineMu.Lock()
	declined[l] = time.Now().Add(-declineFor - time.Second)
	declineMu.Unlock()
	if recentlyDeclined(l) {
		t.Fatal("after a few minutes the link is asked about again")
	}
}

func TestVerLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		less bool
	}{{"", "0.15.0", true}, {"0.14.9", "0.15.0", true}, {"0.15.0", "0.15.0", false}, {"0.15.1", "0.15.0", false},
		{"0.9.9", "0.15.0", true}, {"1.0.2", "0.15.0", false}, {"v0.14.0", "0.15.0", true}, {"junk", "0.15.0", true}} {
		if verLess(c.a, c.b) != c.less {
			t.Errorf("verLess(%q,%q) should be %v", c.a, c.b, c.less)
		}
	}
}

// The program learns the extension's version from its status calls and offers the newer one.
func TestExtReportsItsVersionAndOutdatedIsFlagged(t *testing.T) {
	e := newExtEnv(t)
	tok := e.pairNow()
	// an extension from before 0.15.0 reports nothing: it counts as old
	if st, _ := e.call("GET", "/ext/status", extO, tok, nil); st != 200 {
		t.Fatal(st)
	}
	if v := ext.view(); v["extOutdated"] != true || v["extCurrent"] != ExtCurrentVersion {
		t.Fatalf("no version should count as outdated: %v", v)
	}
	e.call("GET", "/ext/status?ev=0.14.1", extO, tok, nil)
	if v := ext.view(); v["extOutdated"] != true || v["browsers"].([]map[string]any)[0]["ver"] != "0.14.1" {
		t.Fatalf("0.14.1 is older than %s: %v", ExtCurrentVersion, v)
	}
	e.call("GET", "/ext/status?ev="+ExtCurrentVersion, extO, tok, nil)
	if v := ext.view(); v["extOutdated"] != false {
		t.Fatalf("the current version must not be flagged: %v", v)
	}
	// nonsense is ignored and a wrong token cannot set it
	e.call("GET", "/ext/status?ev=%3Cscript%3E", extO, tok, nil)
	e.call("GET", "/ext/status?ev=0.1.0", extO, tok+"x", nil)
	if v := ext.view(); v["browsers"].([]map[string]any)[0]["ver"] != ExtCurrentVersion {
		t.Fatalf("the version changed from bad input: %v", v)
	}
}

func TestExtStoreURL(t *testing.T) {
	if len(ExtStoreID) != 32 || !strings.HasSuffix(ExtStoreURL, "/"+ExtStoreID) || !strings.HasPrefix(ExtStoreURL, "https://chromewebstore.google.com/detail/") {
		t.Fatalf("store address: %s %s", ExtStoreID, ExtStoreURL)
	}
	if len(ExtEdgeID) != 32 || !strings.HasSuffix(ExtEdgeURL, "/"+ExtEdgeID) || !strings.HasPrefix(ExtEdgeURL, "https://microsoftedge.microsoft.com/addons/detail/") || ExtEdgeID == ExtStoreID {
		t.Fatalf("edge store address: %s %s", ExtEdgeID, ExtEdgeURL)
	}
}

// Reinstalling the extension and pairing again used to leave one more entry each time, every one "outdated".
func TestExtLeftoversAreReplacedAndNotFlagged(t *testing.T) {
	e := newExtEnv(t)
	for i := 0; i < 3; i++ { // three installs that never reported a version
		e.pairNow()
	}
	if n := len(ext.view()["browsers"].([]map[string]any)); n != 1 {
		t.Fatalf("pairing again must replace the leftovers, there are %d entries", n)
	}
	// one that reports its version stays when another browser pairs
	tok := e.pairNow()
	e.call("GET", "/ext/status?ev="+ExtCurrentVersion, extO, tok, nil)
	e.pairNow()
	if n := len(ext.view()["browsers"].([]map[string]any)); n != 2 {
		t.Fatalf("an entry with a known version must stay: %d", n)
	}
	// a leftover nobody has used for over a week is not an old extension
	ext.mu.Lock()
	ext.Browsers = ext.Browsers[:1]
	ext.Browsers = append(ext.Browsers, extBrowser{ID: "old1", Name: "Chrome", Hash: "x", Created: time.Now().Unix() - 9*24*3600, LastSeen: time.Now().Unix() - 8*24*3600})
	ext.Browsers[0].Ver = ExtCurrentVersion
	ext.mu.Unlock()
	v := ext.view()
	if v["extOutdated"] != false || v["browsers"].([]map[string]any)[1]["stale"] != true {
		t.Fatalf("a long unused leftover must not trigger the notice: %v", v)
	}
	ext.mu.Lock()
	ext.Browsers[1].LastSeen = time.Now().Unix() - 3600
	ext.mu.Unlock()
	if ext.view()["extOutdated"] != true {
		t.Fatal("a recently used extension that reports nothing is still old")
	}
	// paired a moment ago and not heard from yet: also still counts
	ext.mu.Lock()
	ext.Browsers[1].LastSeen, ext.Browsers[1].Created = 0, time.Now().Unix()
	ext.mu.Unlock()
	if ext.view()["extOutdated"] != true {
		t.Fatal("a browser paired just now must count")
	}
}

func TestExtPairsThroughTheStarter(t *testing.T) {
	e := newExtEnv(t)
	oldK, oldO := HostKey, HostOriginOK
	t.Cleanup(func() { HostKey, HostOriginOK = oldK, oldO })
	HostKey = func() string { return "secretsecretsecretsecretsecretsecret" }
	HostOriginOK = func(o string) bool { return o == "chrome-extension://good/" }
	body := func(key, origin string) map[string]string {
		return map[string]string{"key": key, "origin": origin, "name": "Chrome"}
	}
	if st, _ := e.call("POST", "/ext/hostpair", "", "", body("wrong", "chrome-extension://good/")); st != 403 {
		t.Fatalf("a wrong key must be refused: %d", st)
	}
	if st, _ := e.call("POST", "/ext/hostpair", "", "", body("secretsecretsecretsecretsecretsecret", "chrome-extension://other/")); st != 403 {
		t.Fatalf("an unknown extension must be refused: %d", st)
	}
	// a web page or extension page cannot use the door, even with the key
	if st, _ := e.call("POST", "/ext/hostpair", "chrome-extension://good", "", body("secretsecretsecretsecretsecretsecret", "chrome-extension://good/")); st != 403 {
		t.Fatalf("a request with an Origin must be refused: %d", st)
	}
	st, out := e.call("POST", "/ext/hostpair", "", "", body("secretsecretsecretsecretsecretsecret", "chrome-extension://good/"))
	if st != 200 || out["token"] == nil {
		t.Fatalf("the starter must get a token: %d %v", st, out)
	}
	if st, _ := e.call("GET", "/ext/status", extO, out["token"].(string), nil); st != 200 {
		t.Fatalf("the token must work: %d", st)
	}
	HostKey = func() string { return "" }
	if st, _ := e.call("POST", "/ext/hostpair", "", "", body("", "chrome-extension://good/")); st != 403 {
		t.Fatalf("without a key on disk nothing is allowed: %d", st)
	}
}

func TestExtDirectPairingMakesRoomWhenFull(t *testing.T) {
	newExtEnv(t)
	oldK, oldO := HostKey, HostOriginOK
	t.Cleanup(func() { HostKey, HostOriginOK = oldK, oldO })
	HostKey, HostOriginOK = func() string { return "k" }, func(string) bool { return true }
	now := time.Now().Unix()
	for i := 0; i < 8; i++ {
		ext.Browsers = append(ext.Browsers, extBrowser{ID: fmt.Sprint(i), Name: "Chrome", Hash: "h", Created: now - int64(100-i), Ver: "0.15.0"})
	}
	if _, err := ext.pairDirect("k", "o", "Chrome"); err != nil {
		t.Fatal(err)
	}
	if len(ext.Browsers) != 8 || ext.Browsers[0].ID == "0" {
		t.Fatalf("the one used longest ago must make room: %d %v", len(ext.Browsers), ext.Browsers[0])
	}
}

// The code lasts ten minutes (a store install takes a while), and five wrong tries still end it, whoever makes them.
func TestExtCodeLastsTenMinutesAndTriesAreLimited(t *testing.T) {
	e := newExtEnv(t)
	code, exp := ext.newCode()
	if d := time.Until(exp); d < 9*time.Minute || d > 10*time.Minute {
		t.Fatalf("the code lasts %v", d)
	}
	try := func(origin, code string) int {
		st, _ := e.call("POST", "/ext/pair", origin, "", map[string]string{"code": code})
		return st
	}
	for i := 0; i < 4; i++ {
		if st := try(fmt.Sprintf("chrome-extension://guess%d", i), "0000000000"); st != 403 {
			t.Fatalf("wrong code: %d", st)
		}
	}
	if st := try(extO, code); st != 200 {
		t.Fatalf("the right code after four wrong ones: %d", st)
	}
	code, _ = ext.newCode()
	for i := 0; i < 5; i++ {
		try(fmt.Sprintf("chrome-extension://guess%d", i), "0000000000")
	}
	if st := try(extO, code); st != 403 {
		t.Fatalf("the right code after five wrong ones: %d", st)
	}
}
