package dm

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func newTestMgr(t *testing.T, env *simEnv) *dlManager {
	t.Helper()
	oldRoot := H.Root
	H.Root = t.TempDir()
	t.Cleanup(func() { H.Root = oldRoot })
	m := newDlManager(env.Lines)
	m.cfg.Dir = filepath.Join(H.Root, "dl")
	m.startLoop()
	t.Cleanup(func() { m.shutdown() })
	return m
}

func waitState(t *testing.T, m *dlManager, id, want string, d time.Duration) dlView {
	t.Helper()
	end := time.Now().Add(d)
	var last dlView
	for time.Now().Before(end) {
		for _, v := range m.views() {
			if v.ID == id {
				last = v
				if v.State == want {
					return v
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("download never reached %q (state %q, err %q)", want, last.State, last.Err)
	return last
}

func addOne(t *testing.T, m *dlManager, link string) string {
	t.Helper()
	out, err := m.handle(dlReq{Action: "add", dlAdd: dlAdd{URL: link, Force: true}})
	if err != nil {
		t.Fatal(err)
	}
	return out["added"].([]*dlItem)[0].ID
}

func TestDLManagerEndToEnd(t *testing.T) {
	size := int64(6*MiB + 99)
	s := newSim(size)
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0), newSimLine("B", "127.0.0.2", 0)))
	id := addOne(t, m, s.URL+"/file.bin")
	v := waitState(t, m, id, "done", 30*time.Second)
	if v.Name != "sim file.bin" || v.Size != size || v.Done != size {
		t.Fatalf("%+v", v)
	}
	if filepath.Base(filepath.Dir(v.Path)) != "Other" {
		t.Fatalf("category folder: %s", v.Path)
	}
	if fileHash(t, v.Path) != simHash(size) {
		t.Fatal("content")
	}
	if len(v.Bytes) == 0 {
		t.Fatal("per-line bytes not kept")
	}
	// same name again does not overwrite
	id2 := addOne(t, m, s.URL+"/file.bin")
	v2 := waitState(t, m, id2, "done", 30*time.Second)
	if v2.Path == v.Path || !strings.Contains(v2.Name, "(2)") {
		t.Fatalf("name clash: %s %s", v.Path, v2.Path)
	}
}

func TestDLManagerPauseResume(t *testing.T) {
	size := int64(10 * MiB)
	s := newSim(size)
	s.perConn = 1 * MiB
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	id := addOne(t, m, s.URL+"/file.bin")
	waitState(t, m, id, "downloading", 5*time.Second)
	time.Sleep(900 * time.Millisecond)
	if _, err := m.handle(dlReq{Action: "pause", ID: id}); err != nil {
		t.Fatal(err)
	}
	v := waitState(t, m, id, "paused", 10*time.Second)
	if v.Done <= 0 || v.Done >= size {
		t.Fatalf("done=%d", v.Done)
	}
	time.Sleep(1200 * time.Millisecond)
	if _, err := m.handle(dlReq{Action: "resume", ID: id}); err != nil {
		t.Fatal(err)
	}
	v = waitState(t, m, id, "done", 40*time.Second)
	if fileHash(t, v.Path) != simHash(size) {
		t.Fatal("content")
	}
}

func TestDLManagerSurvivesRestart(t *testing.T) {
	size := int64(10 * MiB)
	s := newSim(size)
	s.perConn = 1 * MiB
	defer s.Close()
	env := newSimEnv(newSimLine("A", "127.0.0.1", 0))
	m := newTestMgr(t, env)
	id := addOne(t, m, s.URL+"/file.bin")
	waitState(t, m, id, "downloading", 5*time.Second)
	time.Sleep(900 * time.Millisecond)
	m.shutdown() // NetMerge closes
	m2 := newDlManager(env.Lines)
	m2.load()
	got := m2.views()
	if len(got) != 1 || got[0].State != "queued" || got[0].Done <= 0 {
		t.Fatalf("after restart: %+v", got)
	}
	m2.startLoop()
	defer m2.shutdown()
	v := waitState(t, m2, id, "done", 40*time.Second)
	if fileHash(t, v.Path) != simHash(size) {
		t.Fatal("content")
	}
}

func TestDLManagerRetriesThenWorks(t *testing.T) {
	size := int64(2 * MiB)
	s := newSim(size)
	s.failFirst = 2 // the probe fails on both lines once
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0), newSimLine("B", "127.0.0.2", 0)))
	id := addOne(t, m, s.URL+"/file.bin")
	v := waitState(t, m, id, "done", 40*time.Second)
	if v.Retries < 1 {
		t.Fatalf("expected a retry: %+v", v)
	}
}

func TestDLManagerNotFoundIsAnError(t *testing.T) {
	s := newSim(MiB)
	s.fails404 = true
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	id := addOne(t, m, s.URL+"/gone.zip")
	v := waitState(t, m, id, "error", 15*time.Second)
	if !strings.Contains(v.Err, "not found") {
		t.Fatalf("message: %q", v.Err)
	}
	if _, err := m.handle(dlReq{Action: "remove", ID: id}); err != nil {
		t.Fatal(err)
	}
	if len(m.views()) != 0 {
		t.Fatal("not removed")
	}
}

func TestDLManagerQueueLimit(t *testing.T) {
	size := int64(4 * MiB)
	s := newSim(size)
	s.perConn = 1 * MiB
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	m.cfg.MaxActive = 1
	var ids []string
	for i := 0; i < 3; i++ {
		ids = append(ids, addOne(t, m, s.URL+"/file.bin?n="+string(rune('a'+i))))
	}
	maxSeen := 0
	end := time.Now().Add(60 * time.Second)
	for time.Now().Before(end) {
		run, done := 0, 0
		for _, v := range m.views() {
			if v.State == "downloading" {
				run++
			}
			if v.State == "done" {
				done++
			}
		}
		if run > maxSeen {
			maxSeen = run
		}
		if done == 3 {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if maxSeen != 1 {
		t.Fatalf("expected exactly 1 at a time, saw %d", maxSeen)
	}
	for _, id := range ids {
		waitState(t, m, id, "done", time.Second)
	}
}

func TestDLManagerKeepsCookiesOutOfTheView(t *testing.T) {
	s := newSim(MiB)
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	_, err := m.handle(dlReq{Action: "add", dlAdd: dlAdd{URL: s.URL + "/file.bin", Header: map[string]string{"Cookie": "secret=1", "X-Evil": "x"}}})
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(m.snapshot())
	if strings.Contains(string(b), "secret=1") || strings.Contains(string(b), "X-Evil") {
		t.Fatalf("header leaked to the page: %s", b)
	}
	m.save()
	raw, _ := os.ReadFile(dlFile())
	if !strings.Contains(string(raw), "secret=1") || strings.Contains(string(raw), "X-Evil") {
		t.Fatal("cookie must be saved for resuming and unknown headers dropped")
	}
	if fi, _ := os.Stat(dlFile()); fi != nil && fi.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("downloads.json is readable by others: %v", fi.Mode())
	}
}

func TestDLManagerAddValidation(t *testing.T) {
	m := newTestMgr(t, newSimEnv())
	for _, bad := range []string{"", "gopher://x/y", "javascript:alert(1)", "file:///etc/passwd", "notaurl", "http://"} {
		if _, err := m.handle(dlReq{Action: "add", dlAdd: dlAdd{URL: bad}}); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	if _, err := m.handle(dlReq{Action: "add", dlAdd: dlAdd{URL: "http://x/y", Dir: "relative/dir"}}); err == nil {
		t.Error("accepted a relative folder")
	}
	if _, err := m.handle(dlReq{Action: "config", Config: &dlConfig{Dir: "relative"}}); err == nil {
		t.Error("accepted a relative folder in settings")
	}
	if _, err := m.handle(dlReq{Action: "config", Config: &dlConfig{Dir: filepath.Join(t.TempDir(), "ok"), MaxActive: 99}}); err != nil {
		t.Error(err)
	}
	if m.config().MaxActive != 3 {
		t.Error("out-of-range value should be fixed")
	}
}

func TestDLMobileOnlyWhenAllowed(t *testing.T) {
	a, mob := []dlLine{{Name: "LAN"}}, []dlLine{{Name: "4G"}}
	if got := dlPickLines(a, mob, false); len(got) != 1 || got[0].Name != "LAN" {
		t.Fatal("mobile used without permission")
	}
	if got := dlPickLines(a, mob, true); len(got) != 2 {
		t.Fatal("mobile not used when allowed")
	}
	if got := dlPickLines(nil, mob, false); len(got) != 1 {
		t.Fatal("mobile should be used when it is the only line")
	}
}

func TestDLFriendlyMessages(t *testing.T) {
	cases := map[string]bool{
		`Get "http://x": dial tcp 1.2.3.4:80: connect: connection refused`:                 true,
		`dial tcp: lookup nope.invalid: no such host`:                                      true,
		`tls: failed to verify certificate: x509: certificate signed by unknown authority`: false,
		`context deadline exceeded`:                                                        true,
		`open E:\x\a.bin: The filename or extension is too long.`:                          false,
		`open F:\Downloads\a.bin: The system cannot find the path specified.`:              false,
		`open F:\a.bin: The device is not ready.`:                                          false,
	}
	for in, retry := range cases {
		msg, r := dlFriendly(errors.New(in))
		if strings.Contains(msg, "dial tcp") || strings.Contains(msg, "x509") || strings.Contains(msg, "open ") || msg == "The download could not continue." || r != retry {
			t.Errorf("%q -> %q retry=%v", in, msg, r)
		}
	}
}

// A name typed in the Add dialog is kept even when the server suggests another one (Content-Disposition); without a
// typed name the server's name is used. (Pullwell fix; NetMerge 3.11.20 always used the server's name.)
func TestDLChosenNameKept(t *testing.T) {
	s := newSim(MiB)
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	mine, err := m.add(dlAdd{URL: s.URL + "/redir", Name: "my name.bin", Force: true})
	if err != nil {
		t.Fatal(err)
	}
	theirs, err := m.add(dlAdd{URL: s.URL + "/redir?2", Force: true})
	if err != nil {
		t.Fatal(err)
	}
	a := waitState(t, m, mine.ID, "done", 20*time.Second)
	b := waitState(t, m, theirs.ID, "done", 20*time.Second)
	if filepath.Base(a.Path) != "my name.bin" {
		t.Errorf("typed name lost: %s", a.Path)
	}
	if !strings.HasPrefix(filepath.Base(b.Path), "sim file") {
		t.Errorf("server's name not used: %s", b.Path)
	}
}

// With a proxy set by the program, downloads go through it, also for links from the browser (which may not reach
// the own network): the proxy itself may sit in the own network. (Pullwell)
func TestDLThroughProxy(t *testing.T) {
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "via proxy") }))
	defer site.Close()
	var hits atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		r.URL.Host = strings.TrimPrefix(site.URL, "http://")
		resp, err := http.DefaultTransport.RoundTrip(r)
		if err != nil {
			w.WriteHeader(502)
			return
		}
		defer resp.Body.Close()
		w.WriteHeader(resp.StatusCode)
		io.Copy(w, resp.Body)
	}))
	defer proxy.Close()
	pu, _ := url.Parse(proxy.URL)
	old := H.Proxy
	H.Proxy = func(*http.Request) (*url.URL, error) { return pu, nil }
	defer func() { H.Proxy = old }()
	c := dlLineClient(newSimLine("A", "127.0.0.1", 0).line(), false)
	resp, err := c.Get("http://files.example.test/a.bin")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(b) != "via proxy" || hits.Load() != 1 {
		t.Fatalf("%q, %d requests at the proxy", b, hits.Load())
	}
	H.Proxy = nil
	if _, err := c.Get(proxy.URL + "/x"); err == nil {
		t.Fatal("without a proxy, a local address must still be refused for such a client")
	}
}

func TestDLRename(t *testing.T) {
	s := newSim(MiB)
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	it, _ := m.add(dlAdd{URL: s.URL + "/file.bin", Force: true})
	v := waitState(t, m, it.ID, "done", 20*time.Second)
	if err := m.rename(it.ID, "renamed.bin"); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	e := m.find(it.ID)
	path, name := e.Path, e.Name
	m.mu.Unlock()
	if name != "renamed.bin" || filepath.Base(path) != "renamed.bin" {
		t.Fatalf("%s %s", name, path)
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("the renamed file is not there")
	}
	if _, err := os.Stat(v.Path); !os.IsNotExist(err) {
		t.Fatal("the old file is still there")
	}
	os.WriteFile(filepath.Join(filepath.Dir(path), "taken.bin"), []byte("x"), 0o644)
	if err := m.rename(it.ID, "taken.bin"); err == nil {
		t.Fatal("renamed over another file")
	}
	if err := m.rename(it.ID, "../escape.bin"); err != nil || filepath.Dir(func() string { m.mu.Lock(); defer m.mu.Unlock(); return m.find(it.ID).Path }()) != filepath.Dir(path) {
		t.Fatalf("a name with a folder in it must stay in the same folder: %v", err)
	}
	later, _ := m.add(dlAdd{URL: s.URL + "/file.bin?2", Force: true, Start: new(bool)})
	if err := m.rename(later.ID, "chosen.bin"); err != nil {
		t.Fatal(err)
	}
	m.resume(later.ID)
	w := waitState(t, m, later.ID, "done", 20*time.Second)
	if filepath.Base(w.Path) != "chosen.bin" {
		t.Fatalf("a name set before the start was not used: %s", w.Path)
	}
}

func TestDLUniquePathDoubleExtension(t *testing.T) {
	dir := t.TempDir()
	taken := func(p string) bool { _, err := os.Stat(p); return err == nil }
	os.WriteFile(filepath.Join(dir, "go.src.tar.gz"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "a.zip"), nil, 0o644)
	if got := filepath.Base(dlUniquePath(dir, "go.src.tar.gz", taken)); got != "go.src (2).tar.gz" {
		t.Errorf("got %q", got)
	}
	if got := filepath.Base(dlUniquePath(dir, "a.zip", taken)); got != "a (2).zip" {
		t.Errorf("got %q", got)
	}
}

// A partial file from an older version (".nmpart") is taken over under the new name, so the download continues.
func TestDLPartFileOldNameTakenOver(t *testing.T) {
	old := H.Name
	H.Name = "Tester"
	defer func() { H.Name = old }()
	final := filepath.Join(t.TempDir(), "a.bin")
	os.WriteFile(final+".nmpart", []byte("half"), 0o644)
	os.WriteFile(final+".nmdl", []byte("{}"), 0o644)
	if p := dlPartPath(final); filepath.Base(p) != "a.bin.tester-part" {
		t.Fatalf("part file %s", p)
	}
	if b, _ := os.ReadFile(final + ".tester-part"); string(b) != "half" {
		t.Fatal("the old partial file was not taken over")
	}
	if p := dlStatePath(final); filepath.Base(p) != "a.bin.tester-state" {
		t.Fatalf("state file %s", p)
	}
	if _, err := os.Stat(final + ".nmdl"); !os.IsNotExist(err) {
		t.Fatal("the old state file is still there")
	}
}

func TestDLOpenWhenDoneCheckAndMove(t *testing.T) {
	s := newSim(MiB)
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	opened := make(chan string, 4) // the two downloads finish on goroutines of their own
	oldOpen := H.OpenPath
	H.OpenPath = func(p string, reveal bool) error {
		opened <- fmt.Sprintf("%s %v", filepath.Base(p), reveal)
		return nil
	}
	defer func() { H.OpenPath = oldOpen }()
	a, _ := m.add(dlAdd{URL: s.URL + "/doc.pdf", Name: "doc.pdf", Force: true, Open: true})
	b, _ := m.add(dlAdd{URL: s.URL + "/setup.exe", Name: "setup.exe", Force: true, Open: true})
	waitState(t, m, a.ID, "done", 20*time.Second)
	waitState(t, m, b.ID, "done", 20*time.Second)
	var got string
	for i := 0; i < 2; i++ {
		select {
		case o := <-opened:
			got += o + ","
		case <-time.After(10 * time.Second):
			t.Fatalf("only opened: %s", got)
		}
	}
	if !strings.Contains(got, "doc.pdf false") || !strings.Contains(got, "setup.exe true") {
		t.Fatalf("a document is opened, a program only shown in its folder: %s", got)
	}
	// a checksum given afterwards
	m.mu.Lock()
	path := m.find(a.ID).Path
	m.mu.Unlock()
	body, _ := os.ReadFile(path)
	sum := sha256.Sum256(body)
	if err := m.checkFile(a.ID, hex.EncodeToString(sum[:])); err != nil {
		t.Fatal(err)
	}
	if v := waitVerify(m, a.ID); v != "ok" {
		t.Fatalf("right checksum: %s", v)
	}
	m.checkFile(a.ID, strings.Repeat("ab", 32))
	if v := waitVerify(m, a.ID); v != "bad" {
		t.Fatalf("wrong checksum: %s", v)
	}
	if m.checkFile(a.ID, "not a checksum") == nil {
		t.Fatal("nonsense accepted as a checksum")
	}
	// move to another folder, twice to the same one (the second gets a number)
	to := t.TempDir()
	if err := m.moveTo(a.ID, to); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	moved := m.find(a.ID).Path
	m.mu.Unlock()
	if filepath.Dir(moved) != to {
		t.Fatalf("moved to %s", moved)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("the original is still there")
	}
	if m.moveTo(a.ID, "relative/dir") == nil {
		t.Fatal("a relative folder must be refused")
	}
}

func waitVerify(m *dlManager, id string) string {
	for i := 0; i < 100; i++ {
		m.mu.Lock()
		v := m.find(id).Verify
		m.mu.Unlock()
		if v != "checking" {
			return v
		}
		time.Sleep(20 * time.Millisecond)
	}
	return "checking"
}

func TestDlWholeStream(t *testing.T) {
	in := "https://scontent.fisb17-1.fna.fbcdn.net/o1/v/t2/f2/m367/AQP.mp4?_nc_cat=108&efg=eyJ%3D&bytestart=883&ccb=17-1&oh=00_AQ&oe=6B13&byteend=459409"
	want := "https://scontent.fisb17-1.fna.fbcdn.net/o1/v/t2/f2/m367/AQP.mp4?_nc_cat=108&efg=eyJ%3D&ccb=17-1&oh=00_AQ&oe=6B13"
	if got := dlWholeStream(in); got != want {
		t.Fatalf("got %s", got)
	}
	for _, same := range []string{
		"https://example.com/v.mp4?bytestart=1&byteend=2",          // another site: its values mean what it says
		"https://x.fbcdn.net/v.mp4?bytestart=1",                    // only one of the two
		"https://x.fbcdn.net/v.mp4?oh=1",                           // nothing to cut
		"https://x.fbcdn.net.evil.com/v.mp4?bytestart=1&byteend=2", // not Facebook's host
		"not a url %%",
	} {
		if got := dlWholeStream(same); got != same {
			t.Errorf("%s must stay as it is: %s", same, got)
		}
	}
	if got := dlWholeStream("https://video.cdninstagram.com/v/x.mp4?byteend=9&bytestart=0&a=b"); got != "https://video.cdninstagram.com/v/x.mp4?a=b" {
		t.Errorf("instagram: %s", got)
	}
}
