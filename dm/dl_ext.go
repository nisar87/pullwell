package dm

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// The browser extension talks to the program on the same local port as the window, under /ext/. Only extension pages may
// call it (a normal website is refused by its Origin), the Host header must be local, and every call except "ping"
// and "pair" needs a private token that the extension got by typing a one-time code shown in the program.

type extBrowser struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Hash     string `json:"hash"`
	Created  int64  `json:"created"`
	LastSeen int64  `json:"lastSeen"`
	Ver      string `json:"ver,omitempty"` // the extension's own version, as it last reported it
}

// ExtStoreID is the extension's address in the Chrome Web Store; ExtStoreURL its page there.
const (
	ExtStoreID  = "afmpagjigeklekbjmenipkphlcfijagi"
	ExtStoreURL = "https://chromewebstore.google.com/detail/pullwell-downloads/" + ExtStoreID

	// the same extension in Microsoft's Edge Add-ons store, which signs it with a key of its own
	ExtEdgeID  = "agnnnoegcdohnfnpagclhppflhfjcelo"
	ExtEdgeURL = "https://microsoftedge.microsoft.com/addons/detail/pullwell-downloads/" + ExtEdgeID
)

// ExtCurrentVersion is the newest extension that ships with this program. Raise it in a release that changes anything
// under extension/ (the extension's version is the program's version at the time its zip was made). A paired browser
// that reports an older version, or none (an extension from before 0.15.0), is told to update.
// extStaleAfter: seconds without any call after which a browser with an unknown extension version no longer counts.
const extStaleAfter = 7 * 24 * 3600

const ExtCurrentVersion = "0.15.0"

// VersionLess is verLess for the main package's tests.
func VersionLess(a, b string) bool { return verLess(a, b) }

// verLess reports whether version a is older than b. Empty or unreadable counts as oldest.
func verLess(a, b string) bool {
	pa, pb := verParts(a), verParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] != pb[i] {
			return pa[i] < pb[i]
		}
	}
	return false
}

func verParts(v string) [3]int {
	var out [3]int
	for i, s := range strings.SplitN(strings.TrimPrefix(v, "v"), ".", 3) {
		n := 0
		for _, c := range s {
			if c < '0' || c > '9' {
				break
			}
			n = n*10 + int(c-'0')
			if n > 1e6 {
				break
			}
		}
		out[i] = n
	}
	if v == "" {
		return [3]int{-1, 0, 0}
	}
	return out
}

// setVer remembers the version a paired browser's extension reported.
func (s *extStore) setVer(tok, ver string) {
	if len(ver) > 20 || strings.Trim(ver, "0123456789.") != "" {
		return
	}
	h := extHash(tok)
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.Browsers {
		if subtle.ConstantTimeCompare([]byte(h), []byte(s.Browsers[i].Hash)) == 1 && s.Browsers[i].Ver != ver {
			s.Browsers[i].Ver = ver
			s.saveLocked()
		}
	}
}

type extStore struct {
	mu       sync.Mutex
	path     string
	Browsers []extBrowser `json:"browsers"`
	MinMB    int          `json:"minMB"`
	Off      bool         `json:"off"`
	NoAsk    bool         `json:"noAsk"` // false (the default): ask before a download from the browser starts
	code     string
	codeExp  time.Time
	tries    int
	failures []time.Time
}

var ext = &extStore{MinMB: 5}

func extFile() string { return filepath.Join(hRoot(), "data", "extension.json") }

func (s *extStore) load() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.loadLocked()
}

func (s *extStore) loadLocked() {
	s.path = extFile()
	st := SafeLoad(s.path, func(b []byte) error {
		d := extStore{MinMB: 5}
		if err := json.Unmarshal(b, &d); err != nil {
			return err
		}
		s.Browsers, s.MinMB, s.Off, s.NoAsk = d.Browsers, d.MinMB, d.Off, d.NoAsk
		return nil
	})
	safeLoadLog(s.path, st)
	if s.MinMB < 0 || s.MinMB > 100000 {
		s.MinMB = 5
	}
}

// freshLocked reads the file again when another program held it at the last try, so a change is not made to an empty list.
func (s *extStore) freshLocked() {
	if s.path != "" && s.path == extFile() && safeUnread(s.path) {
		s.loadLocked()
	}
}

func (s *extStore) saveLocked() { s.saveCleanLocked(false) }

func (s *extStore) saveCleanLocked(clean bool) {
	if s.path == "" {
		s.path = extFile()
	}
	b, _ := json.MarshalIndent(s, "", " ")
	if err := safeWrite(s.path, b, 0o600, clean); err != nil {
		hLog("extension.json could not be saved (%s)", dlErrClass(err))
	}
}

func extHash(tok string) string { h := sha256.Sum256([]byte(tok)); return hex.EncodeToString(h[:]) }

// newCode makes a one-time code that is valid for ten minutes, long enough to install the extension from a store
// (a new one replaces the old one, and five wrong tries end it).
func (s *extStore) newCode() (string, time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := randomHex(5) // 10 hex letters, read out as groups of 5
	s.code, s.codeExp, s.tries = d, time.Now().Add(10*time.Minute), 0
	return d, s.codeExp
}

var errExtCode = errors.New("That code is wrong or has expired.")

func (s *extStore) pair(code, name string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.freshLocked()
	code = strings.ToLower(strings.NewReplacer(" ", "", "-", "").Replace(code))
	if s.code == "" || time.Now().After(s.codeExp) {
		s.code = ""
		return "", errExtCode
	}
	if subtle.ConstantTimeCompare([]byte(code), []byte(s.code)) != 1 {
		s.tries++
		if s.tries >= 5 {
			s.code = "" // too many guesses: the code is dead
		}
		return "", errExtCode
	}
	s.code = ""
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 40 {
		name = "Browser"
	}
	// A fresh pairing from the same browser name replaces its leftovers: entries from before 0.15.0 never report a
	// version, so they are old installs that were reinstalled and paired again (the list grew with each one).
	kept := s.Browsers[:0]
	for _, b := range s.Browsers {
		if b.Name != name || b.Ver != "" {
			kept = append(kept, b)
		}
	}
	s.Browsers = kept
	if len(s.Browsers) >= 8 {
		return "", errors.New("Too many browsers are paired; remove one first.")
	}
	tok := randomHex(32)
	s.Browsers = append(s.Browsers, extBrowser{ID: randomHex(4), Name: name, Hash: extHash(tok), Created: time.Now().Unix()})
	s.saveLocked()
	return tok, nil
}

// HostKey is the secret that only the program's own browser starter can read (a file in the data folder); HostOriginOK
// tells whether an extension address may pair without a code. Both are set by the main package.
var (
	HostKey      func() string
	HostOriginOK func(origin string) bool
)

var errExtHost = errors.New("Not allowed.")

// pairDirect pairs a browser without a typed code. The caller is the browser's starter (native messaging): the browser
// itself has checked which extension asked, and the starter proves it is this program's by the key in the data folder.
func (s *extStore) pairDirect(key, origin, name string) (string, error) {
	want := ""
	if HostKey != nil {
		want = HostKey()
	}
	if want == "" || subtle.ConstantTimeCompare([]byte(key), []byte(want)) != 1 || HostOriginOK == nil || !HostOriginOK(origin) {
		return "", errExtHost
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.freshLocked()
	name = strings.TrimSpace(name)
	if name == "" || len(name) > 40 {
		name = "Browser"
	}
	now := time.Now().Unix()
	active := func(b extBrowser) int64 { return max(b.LastSeen, b.Created) }
	kept := s.Browsers[:0]
	for _, b := range s.Browsers { // leftovers of reinstalls: the same browser, never said its version, unused for a week
		if !(b.Name == name && b.Ver == "" && now-active(b) > extStaleAfter) {
			kept = append(kept, b)
		}
	}
	s.Browsers = kept
	for len(s.Browsers) >= 8 { // full: the one used longest ago makes room, a new install must always connect
		oldest := 0
		for i, b := range s.Browsers {
			if active(b) < active(s.Browsers[oldest]) {
				oldest = i
			}
		}
		s.Browsers = append(s.Browsers[:oldest], s.Browsers[oldest+1:]...)
	}
	tok := randomHex(32)
	s.Browsers = append(s.Browsers, extBrowser{ID: randomHex(4), Name: name, Hash: extHash(tok), Created: now})
	s.saveLocked()
	return tok, nil
}

func (s *extStore) check(tok string) bool {
	if tok == "" {
		return false
	}
	h := extHash(tok)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.freshLocked()
	now := time.Now()
	// too many wrong tokens in a minute: slow down guessing
	keep := s.failures[:0]
	for _, t := range s.failures {
		if now.Sub(t) < time.Minute {
			keep = append(keep, t)
		}
	}
	s.failures = keep
	if len(s.failures) >= 20 {
		return false
	}
	for i := range s.Browsers {
		if subtle.ConstantTimeCompare([]byte(h), []byte(s.Browsers[i].Hash)) == 1 {
			s.Browsers[i].LastSeen = now.Unix()
			return true
		}
	}
	s.failures = append(s.failures, now)
	return false
}

func (s *extStore) revoke(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.freshLocked()
	var keep []extBrowser
	for _, b := range s.Browsers {
		if b.ID != id {
			keep = append(keep, b)
		}
	}
	s.Browsers = keep
	s.saveCleanLocked(true) // the copy must not bring a removed browser back
}

func (s *extStore) setConfig(minMB int, off, noAsk bool) error {
	if minMB < 0 || minMB > 100000 {
		return errors.New("The minimum size must be between 0 and 100000 MB.")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.freshLocked()
	s.MinMB, s.Off, s.NoAsk = minMB, off, noAsk
	s.saveLocked()
	return nil
}

func (s *extStore) view() map[string]any {
	s.mu.Lock()
	defer s.mu.Unlock()
	bs := []map[string]any{}
	outdated := false
	for _, b := range s.Browsers {
		// a browser that says nothing about its version and has not been used for a week is a leftover, not an old extension
		stale := b.Ver == "" && time.Now().Unix()-max(b.LastSeen, b.Created) > extStaleAfter
		old := !stale && verLess(b.Ver, ExtCurrentVersion)
		outdated = outdated || old
		bs = append(bs, map[string]any{"id": b.ID, "name": b.Name, "created": b.Created, "lastSeen": b.LastSeen, "ver": b.Ver, "outdated": old, "stale": stale})
	}
	return map[string]any{"extCurrent": ExtCurrentVersion, "extStore": ExtStoreURL, "extEdge": ExtEdgeURL, "extOutdated": outdated, "browsers": bs, "minMB": s.MinMB, "enabled": !s.Off, "ask": !s.NoAsk, "asked": askedTotal.Load()}
}

func extOrigin(o string) bool {
	return strings.HasPrefix(o, "chrome-extension://") || strings.HasPrefix(o, "moz-extension://") || strings.HasPrefix(o, "safari-web-extension://")
}

// OnExtOrigin is told the address of every extension that talks to the program (set by the main package).
var OnExtOrigin func(origin string)

func extHandler(auth bool, h http.HandlerFunc) http.HandlerFunc {
	return safeHandler(func(w http.ResponseWriter, r *http.Request) {
		if !Enabled() { // the manager is off: the browser extension sees a plain "not found"
			http.NotFound(w, r)
			return
		}
		o := r.Header.Get("Origin")
		if o != "" && !extOrigin(o) {
			writeErr(w, 403, "forbidden")
			return
		}
		if o != "" {
			if OnExtOrigin != nil {
				OnExtOrigin(o)
			}
			w.Header().Set("Access-Control-Allow-Origin", o)
			w.Header().Set("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Private-Network", "true")
			w.Header().Set("Access-Control-Max-Age", "600")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(204)
			return
		}
		if auth {
			tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ext.check(tok) {
				writeErr(w, 401, "not paired")
				return
			}
		}
		h(w, r)
	})
}

func registerExtRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/ext/ping", extHandler(false, func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"app": strings.ToLower(hName()), "version": H.Version})
	}))
	mux.HandleFunc("/ext/hostpair", extHandler(false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.Header.Get("Origin") != "" { // only the starter (no Origin: it is not a web page) may ask
			writeErr(w, 403, "forbidden")
			return
		}
		var in struct{ Key, Origin, Name string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
			writeErr(w, 400, "bad request")
			return
		}
		tok, err := ext.pairDirect(in.Key, in.Origin, in.Name)
		if err != nil {
			writeErr(w, 403, err.Error())
			return
		}
		writeJSON(w, map[string]any{"token": tok})
	}))
	mux.HandleFunc("/ext/pair", extHandler(false, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, 405, "POST only")
			return
		}
		var in struct{ Code, Name string }
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in) != nil {
			writeErr(w, 400, "bad request")
			return
		}
		tok, err := ext.pair(in.Code, in.Name)
		if err != nil {
			writeErr(w, 403, err.Error())
			return
		}
		writeJSON(w, map[string]any{"token": tok})
	}))
	mux.HandleFunc("/ext/status", extHandler(true, func(w http.ResponseWriter, r *http.Request) {
		act, sp := dlMgr.summary()
		if ev := r.URL.Query().Get("ev"); ev != "" { // the extension tells its version, so the program can offer a newer one
			ext.setVer(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), ev)
		}
		v := ext.view()
		writeJSON(w, map[string]any{"version": H.Version, "enabled": v["enabled"], "minMB": v["minMB"], "active": act, "speed": sp, "lines": len(dlMgr.lines())})
	}))
	mux.HandleFunc("/ext/unpair", extHandler(true, func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		h := extHash(tok)
		ext.mu.Lock()
		var id string
		for _, b := range ext.Browsers {
			if b.Hash == h {
				id = b.ID
			}
		}
		ext.mu.Unlock()
		if id != "" {
			ext.revoke(id)
		}
		writeJSON(w, map[string]any{"ok": true})
	}))
	mux.HandleFunc("/ext/add", extHandler(true, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			writeErr(w, 405, "POST only")
			return
		}
		var in struct {
			URL       string `json:"url"`
			Referrer  string `json:"referrer"`
			Cookie    string `json:"cookie"`
			UserAgent string `json:"userAgent"`
			Filename  string `json:"filename"`
			Auto      bool   `json:"auto"` // the browser started it (not a right-click or the video button)
			// where the browser's download ended up after the redirects, and the cookies it has there (from 0.18.1)
			FinalURL    string `json:"finalUrl"`
			FinalCookie string `json:"finalCookie"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in) != nil {
			writeErr(w, 400, "bad request")
			return
		}
		if in.Auto && recentlyDeclined(in.URL) {
			// The person just pressed Cancel in the "Download file info" box for this very link, and the page (or the
			// browser) started it again: say ok so the extension drops the browser's copy, and do not ask again.
			hCount("browser.declined-again")
			writeJSON(w, map[string]any{"ok": true, "declined": true})
			return
		}
		res, err := dlMgr.takeFromBrowser(browserLink{URL: in.URL, Referrer: in.Referrer, Cookie: in.Cookie, UA: in.UserAgent, Name: in.Filename,
			Auto: in.Auto, FinalURL: in.FinalURL, FinalCookie: in.FinalCookie})
		if err != nil {
			hLog("browser download: not taken (%s)", dlErrClass(err))
			hCount("browser.not-taken")
			if noteTakenTry(in.URL) {
				hCount("browser.not-taken-again") // the same link came again within a minute: tells a retry loop from many links
			}
			writeErr(w, 400, err.Error())
			return
		}
		hCount("browser.taken")
		writeJSON(w, res)
	}))
}

// browserLink is what the extension tells about a link.
type browserLink struct {
	URL, Referrer, Cookie, UA, Name string
	Auto                            bool // the browser has started the download itself and holds it until we answer
	FinalURL, FinalCookie           string
}

// header is what the browser would send to link. The cookies are the ones it read for that very link.
func (b browserLink) header(link, cookie string) map[string]string {
	h := map[string]string{}
	for k, v := range map[string]string{"Referer": b.Referrer, "Cookie": cookie, "User-Agent": b.UA} {
		if v != "" {
			h[k] = v
		}
	}
	return dlBindLogin(link, h)
}

// addFromBrowser adds a link the person chose in the browser.
func (m *dlManager) addFromBrowser(link, referrer, cookie, ua, name string) (map[string]any, error) {
	return m.takeFromBrowser(browserLink{URL: link, Referrer: referrer, Cookie: cookie, UA: ua, Name: name})
}

// takeFromBrowser adds a link the browser was about to download. Local-network targets are refused.
func (m *dlManager) takeFromBrowser(b browserLink) (map[string]any, error) {
	link, name := b.URL, b.Name
	h := b.header(link, b.Cookie)
	// Refuse a local-network target now, while the browser still has its own download: the extension cancels that
	// download as soon as we answer ok, and a link on an ordinary-looking name can resolve to an inside address.
	if err := dlRefuseLocalTarget(link); err != nil {
		return nil, err
	}
	// A site that refuses us even after the retries (a login wall, bot protection) would leave the person with a
	// dead "Download file info" box and a cancelled browser download. Ask the site once now, briefly; when it refuses,
	// say no, and the extension lets the browser carry on with its own download (it has the person's sign-in).
	if refused := m.refusedForUs(link, h, b.Auto); refused != "" {
		// The website may want its sign-in only at the first address: the one the browser was led to often works by itself.
		fh := b.header(b.FinalURL, b.FinalCookie)
		if !b.Auto || b.FinalURL == link || !dlIsWeb(b.FinalURL) || dlRefuseLocalTarget(b.FinalURL) != nil || m.refusedForUs(b.FinalURL, fh, true) != "" {
			return nil, &errSiteRefused{msg: refused}
		}
		link, h = b.FinalURL, fh
		hCount("browser.final-address")
	}
	if dlIsMetalink(link) { // the file lists what to download: add those files (no box: the person asked for the list)
		its, _, err := m.addMetalink(link, dlAdd{Header: h, FromWeb: true})
		if err != nil {
			return nil, err
		}
		if len(its) == 0 {
			return map[string]any{"ok": true, "duplicate": true}, nil // all of them are in the list already
		}
		return map[string]any{"ok": true, "id": its[0].ID}, nil
	}
	if ext.asks() {
		// Like IDM: the person sees the "Download file info" box first (a wrong click costs nothing). The browser's own
		// download is cancelled once we answer ok, so the link waits here until the window takes it.
		queueAsk(extAsk{URL: link, Name: name, Header: h})
		if H.ShowWindow != nil {
			go H.ShowWindow()
		}
		return map[string]any{"ok": true, "asked": true}, nil
	}
	a := dlAdd{URL: link, Header: h, Name: name, FromWeb: true}
	it, err := m.add(a)
	if errors.Is(err, errDlDuplicate) {
		// The browser download is cancelled once we answer ok, so the person must be left with something that works:
		// a running or waiting copy is enough; a stopped or failed one is restarted; a finished one (the person asked
		// for the file again) becomes a new download, named by the file-exists rule.
		switch st := m.restartDuplicate(link); st {
		case "running":
			return map[string]any{"ok": true, "duplicate": true}, nil
		case "restarted":
			return map[string]any{"ok": true, "duplicate": true, "restarted": true}, nil
		default:
			a.Force = true
			it, err = m.add(a)
		}
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"ok": true, "id": it.ID}, nil
}

func dlIsWeb(link string) bool {
	u, err := url.Parse(link)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

// refusedForUs returns a message when the site answers 401/403 to every way we ask; "" otherwise (including
// when the check itself could not run: no line, timeout, other errors - those are handled by the normal flow).
// held: the browser has this very download open and goes on with it when we say no. Then everything that is not the
// file counts: no answer in time, a sign-in page sent as if all was well (Google Photos and Takeout do that), a link that works only once,
// one that works only for the form it came from. Busy (429, 503) does not: some sites allow one connection at a time,
// and that is the browser's, which ends when we take over.
func (m *dlManager) refusedForUs(link string, h map[string]string, held bool) string {
	if dlIsFTP(link) || len(m.lines()) == 0 {
		return ""
	}
	l := m.lines()[0]
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	pc := dlLineClient(l, dlLocalHost(dlHostOf(link)))
	defer pc.CloseIdleConnections()
	info, _, err := dlProbeReferer(ctx, pc, link, h)
	if held && err == nil && dlPage(info.Type) && !info.attached {
		hLog("browser download: the site sent us a web page, the browser keeps its file")
		hCount("browser.page-instead")
		return "The website refused the file without its sign-in and sent a web page."
	}
	var he dlHTTPErr
	if errors.As(err, &he) && (he.Code == 401 || he.Code == 403 || held && he.Code != 429 && he.Code != 503) {
		msg, _ := dlFriendly(err)
		hLog("browser download: the site refused it (%s)", msg)
		hCount("browser.refused")
		return msg
	}
	if held && err != nil && !errors.As(err, &he) { // no answer in time, a broken connection: the browser has one that works
		hLog("browser download: the site did not answer us, the browser keeps its file (%s)", dlErrClass(err))
		hCount("browser.no-answer")
		return "The website did not answer " + hName() + "."
	}
	return ""
}

// restartDuplicate looks at the existing download of a link: "running" (queued or downloading), "restarted" (it was paused or
// had failed and is started again) or "finished"/"" (nothing to continue).
func (m *dlManager) restartDuplicate(link string) string {
	m.mu.Lock()
	var id, state string
	for _, o := range m.items {
		if o.URL == link {
			id, state = o.ID, o.State
		}
	}
	m.mu.Unlock()
	switch state {
	case "done":
		return "finished"
	case "paused", "error":
		if m.resume(id) == nil {
			return "restarted"
		}
	}
	return "running"
}

// dlLookupHost is the name lookup used to check a link from the browser (replaced in tests).
var dlLookupHost = func(ctx context.Context, host string) ([]net.IP, error) {
	as, err := net.DefaultResolver.LookupIPAddr(ctx, host)
	var out []net.IP
	for _, a := range as {
		out = append(out, a.IP)
	}
	return out, err
}

// dlRefuseLocalTarget: an http(s) link from a web page must not lead into the local network, whether it names an inside
// address or a name that resolves to one. A name that cannot be looked up is left to the download itself to report.
func dlRefuseLocalTarget(link string) error {
	u, err := url.Parse(link)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https" && u.Scheme != "ftp") || u.Hostname() == "" {
		return nil
	}
	host := u.Hostname()
	if dlLocalHost(host) {
		return errors.New("The link leads to an address inside your own network.")
	}
	if net.ParseIP(host) != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	ips, err := dlLookupHost(ctx, host)
	if err != nil {
		return nil
	}
	for _, ip := range ips {
		if dlPrivateIP(ip) {
			return errors.New("The link leads to an address inside your own network.")
		}
	}
	return nil
}

// extAsk is a browser download waiting for the person's yes: the window shows the "Download file info" box for it.
type extAsk struct {
	URL    string            `json:"url"`
	Name   string            `json:"name"`
	Header map[string]string `json:"header"`
}

// askedTotal counts the browser downloads that were held for the box (shown in the extension view, for tests).
var askedTotal atomic.Int64

var (
	askMu sync.Mutex
	askQ  []extAsk
)

func (s *extStore) asks() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return !s.NoAsk
}

func queueAsk(a extAsk) {
	askedTotal.Add(1)
	askMu.Lock()
	defer askMu.Unlock()
	for _, o := range askQ {
		if o.URL == a.URL {
			return
		}
	}
	if len(askQ) < 50 {
		askQ = append(askQ, a)
	}
}

// takeAsk hands out the oldest waiting browser download, once.
func takeAsk() *extAsk {
	askMu.Lock()
	defer askMu.Unlock()
	if len(askQ) == 0 {
		return nil
	}
	a := askQ[0]
	askQ = askQ[1:]
	return &a
}

// A link the person cancelled in the "Download file info" box is not offered again for a while when the browser
// starts it again by itself (some pages retry a download that was cancelled). A link chosen by hand is never held back.
const declineFor = 3 * time.Minute

var (
	declineMu sync.Mutex
	declined  = map[string]time.Time{}
)

func declineAsk(link string) {
	declineMu.Lock()
	defer declineMu.Unlock()
	now := time.Now()
	for k, t := range declined {
		if now.Sub(t) > declineFor {
			delete(declined, k)
		}
	}
	if len(declined) < 200 {
		declined[link] = now
	}
}

func recentlyDeclined(link string) bool {
	declineMu.Lock()
	defer declineMu.Unlock()
	t, ok := declined[link]
	return ok && time.Since(t) <= declineFor
}

// errSiteRefused is a browser link the site answered with 401/403; the browser carries on with its own download.
type errSiteRefused struct{ msg string }

func (e *errSiteRefused) Error() string { return e.msg }

var (
	tryMu   sync.Mutex
	tryLast = map[string]time.Time{}
)

// noteTakenTry remembers a link that was not taken and reports whether it was seen already within the last minute.
func noteTakenTry(link string) bool {
	tryMu.Lock()
	defer tryMu.Unlock()
	now := time.Now()
	for k, t := range tryLast {
		if now.Sub(t) > time.Minute {
			delete(tryLast, k)
		}
	}
	_, seen := tryLast[link]
	if len(tryLast) < 200 {
		tryLast[link] = now
	}
	return seen
}
