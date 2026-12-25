package dm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func randData(seed int64, n int) []byte {
	b := make([]byte, n)
	rand.New(rand.NewSource(seed)).Read(b)
	return b
}

// keepSrv serves one file whose content, validators and manners can be changed between two runs.
type keepSrv struct {
	*httptest.Server
	mu       sync.Mutex
	data     []byte
	etag, lm string
	mime     string
	noRange  bool
	unknown  bool
	page     bool // answers every request with a sign-in page
	gone     bool
	sent     int64
}

func newKeepSrv(t *testing.T, data []byte) *keepSrv {
	s := &keepSrv{data: data, mime: "video/x-matroska"}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		data, mime, etag, lm, noRange, unknown, page, gone := s.data, s.mime, s.etag, s.lm, s.noRange, s.unknown, s.page, s.gone
		s.mu.Unlock()
		if gone {
			http.NotFound(w, r)
			return
		}
		if page {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, "<html>Your link has expired, please sign in</html>")
			return
		}
		w.Header().Set("Content-Type", mime)
		if etag != "" {
			w.Header().Set("ETag", etag)
		}
		mod, _ := http.ParseTime(lm)
		if lm != "" {
			w.Header().Set("Last-Modified", lm)
		}
		if noRange {
			r.Header.Del("Range")
			if unknown {
				w.(http.Flusher).Flush()
			} else {
				w.Header().Set("Content-Length", fmt.Sprint(len(data)))
			}
			w.Write(data)
			return
		}
		http.ServeContent(&countWriter{w, &s.sent}, r, "", mod, bytes.NewReader(data))
	}))
	t.Cleanup(s.Close)
	return s
}

func (s *keepSrv) set(f func()) { s.mu.Lock(); f(); s.mu.Unlock() }

type countWriter struct {
	http.ResponseWriter
	n *int64
}

func (c *countWriter) Write(b []byte) (int, error) {
	atomic.AddInt64(c.n, int64(len(b)))
	return c.ResponseWriter.Write(b)
}

// writePartial puts an unfinished download of data on the disk: the first pieces are there, the rest is empty.
func writePartial(t *testing.T, path string, data []byte, etag, lm string) (part []byte) {
	t.Helper()
	n := (len(data) + dlMinPiece - 1) / dlMinPiece
	have := make([]int64, n)
	part = make([]byte, len(data))
	for i := 0; i < n/2; i++ {
		have[i] = dlMinPiece
	}
	have[n/2] = 100000
	held := n/2*dlMinPiece + 100000
	copy(part, data[:held])
	b, _ := json.Marshal(dlState{V: 1, Size: int64(len(data)), ETag: etag, LastMod: lm, PieceSize: dlMinPiece, Have: have})
	if err := errors.Join(os.WriteFile(dlPartPath(path), part, 0o644), os.WriteFile(dlStatePath(path), b, 0o644)); err != nil {
		t.Fatal(err)
	}
	return part
}

func mustKeep(t *testing.T, what, path string, part []byte) {
	t.Helper()
	if b, err := os.ReadFile(dlPartPath(path)); err != nil || !bytes.Equal(b, part) {
		t.Errorf("%s: the unfinished file was damaged (%d bytes, %v)", what, len(b), err)
	}
	if _, err := os.Stat(dlStatePath(path)); err != nil {
		t.Errorf("%s: the progress is gone: %v", what, err)
	}
	if _, err := os.Stat(path); err == nil {
		t.Errorf("%s: something was saved as the finished file", what)
	}
}

func keepRun(path, link string) error {
	return newDlTask(dlSpec{URL: link, Path: path}, env1()).Run(context.Background())
}

func env1() *simEnv { return newSimEnv(newSimLine("A", "127.0.0.1", 0)) }

const lmA, lmB = "Mon, 02 Jan 2006 15:04:05 GMT", "Tue, 03 Jan 2006 15:04:05 GMT"

func TestAnswerThatIsNotTheFileKeepsThePartial(t *testing.T) {
	data := randData(1, 4<<20)
	for name, c := range map[string]struct {
		set  func(s *keepSrv)
		want string // the class of the error
	}{
		"a sign-in page":        {func(s *keepSrv) { s.page = true }, "link-expired"},
		"another size":          {func(s *keepSrv) { s.data = data[:3<<20]; s.etag = `"b"` }, "file-changed"},
		"another size, unnamed": {func(s *keepSrv) { s.data = data[:3<<20]; s.etag = "" }, "file-changed"},
		"an empty file":         {func(s *keepSrv) { s.data = nil; s.noRange = true }, "file-changed"},
		"same size, new":        {func(s *keepSrv) { s.data = randData(2, 4<<20); s.etag, s.lm = `"b"`, lmB }, "file-changed"},
		"same size and date":    {func(s *keepSrv) { s.data = randData(2, 4<<20); s.etag = `"b"` }, "file-changed"},
		"no ranges now":         {func(s *keepSrv) { s.noRange = true }, "no-range"},
		"no size now":           {func(s *keepSrv) { s.noRange, s.unknown = true, true }, "no-range"},
	} {
		s := newKeepSrv(t, data)
		s.etag, s.lm = `"a"`, lmA
		path := filepath.Join(t.TempDir(), "movie.mkv")
		part := writePartial(t, path, data, s.etag, s.lm)
		s.set(func() { c.set(s) })
		if got := dlErrClass(keepRun(path, s.URL+"/movie.mkv")); got != c.want {
			t.Errorf("%s: ended with %q, want %q", name, got, c.want)
		}
		mustKeep(t, name, path, part)
	}
}

// Servers of one CDN, and mirrors, often name the same file differently: that must not stop or restart a download.
func TestSameFileUnderOtherNamesContinues(t *testing.T) {
	data := randData(1, 4<<20)
	type v struct{ etag, lm string }
	for name, c := range map[string]struct{ old, now v }{
		"nothing changed":       {v{`"a"`, lmA}, v{`"a"`, lmA}},
		"other etag":            {v{`"a"`, lmA}, v{`"b"`, lmA}},
		"other etag and date":   {v{`"a"`, lmA}, v{`"b"`, lmB}},
		"other date only":       {v{"", lmA}, v{"", lmB}},
		"weak and strong":       {v{`W/"a"`, lmA}, v{`"a"`, lmB}},
		"etag gone, other date": {v{`"a"`, lmA}, v{"", lmB}},
		"no names at all":       {v{}, v{}},
	} {
		s := newKeepSrv(t, data)
		s.etag, s.lm = c.now.etag, c.now.lm
		path := filepath.Join(t.TempDir(), "movie.mkv")
		writePartial(t, path, data, c.old.etag, c.old.lm)
		if err := keepRun(path, s.URL+"/movie.mkv"); err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if b, _ := os.ReadFile(path); !bytes.Equal(b, data) {
			t.Errorf("%s: wrong content", name)
		}
		if n := atomic.LoadInt64(&s.sent); n > 5*int64(len(data))/8 {
			t.Errorf("%s: %d of %d bytes were fetched again although half was there", name, n, len(data))
		}
	}
}

func TestProgressThatCannotBeReadIsNotThrownAway(t *testing.T) {
	data := randData(1, 2<<20)
	s := newKeepSrv(t, data)
	path := filepath.Join(t.TempDir(), "movie.mkv")
	part := writePartial(t, path, data, "", "")
	os.Remove(dlStatePath(path))
	if err := os.Mkdir(dlStatePath(path), 0o755); err != nil { // reading a folder fails, like a file another program holds
		t.Fatal(err)
	}
	err := keepRun(path, s.URL+"/movie.mkv")
	if err == nil {
		t.Fatal("it must wait and try again")
	}
	if _, retry := dlFriendly(err); !retry {
		t.Errorf("%v should be tried again", err)
	}
	mustKeep(t, "unreadable", path, part)
}

// keepItem puts an unfinished download with a partial on the disk into a manager's list.
func keepItem(t *testing.T, m *dlManager, s *keepSrv, data []byte, mirrors ...string) (id, path string, part []byte) {
	t.Helper()
	no := false
	it, err := m.add(dlAdd{URL: s.URL + "/movie.mkv", Start: &no, Mirrors: mirrors})
	if err != nil {
		t.Fatal(err)
	}
	path = filepath.Join(t.TempDir(), "movie.mkv")
	part = writePartial(t, path, data, s.etag, s.lm)
	m.mu.Lock()
	e := m.find(it.ID)
	e.Path, e.Size, e.Done = path, int64(len(data)), int64(len(data)/2)
	m.mu.Unlock()
	return it.ID, path, part
}

func TestExpiredLinkThenANewOneThenStartOver(t *testing.T) {
	data := randData(1, 4<<20)
	s := newKeepSrv(t, data)
	s.etag = `"a"`
	m := newTestMgr(t, env1())
	id, path, part := keepItem(t, m, s, data)
	s.set(func() { s.page = true })
	_ = m.resume(id)
	v := waitState(t, m, id, "error", 10*time.Second)
	if !strings.Contains(v.Err, "expired") || v.Size != int64(len(data)) || v.Done != int64(len(data)/2) {
		t.Errorf("err %q size %d done %d", v.Err, v.Size, v.Done)
	}
	mustKeep(t, "expired", path, part)

	// a new link for the same file continues where it was
	fresh := newKeepSrv(t, data)
	fresh.etag = `"other-server"`
	if err := m.relink(id, fresh.URL+"/dl?token=2", nil); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, id, "done", 20*time.Second)
	if b, _ := os.ReadFile(path); !bytes.Equal(b, data) {
		t.Fatal("content after the new link")
	}
	if n := atomic.LoadInt64(&fresh.sent); n > int64(len(data))*5/8 {
		t.Errorf("fetched %d bytes again", n)
	}

	// a file that really changed waits for the person
	s.set(func() { s.page = false })
	id, path, part = keepItem2(t, m, s, data)
	newer := randData(9, 3<<20+5)
	s.set(func() { s.data, s.etag = newer, `"b"` })
	_ = m.resume(id)
	v = waitState(t, m, id, "error", 10*time.Second)
	if !strings.Contains(v.Err, "has changed") || !strings.Contains(v.Err, "Start over") {
		t.Errorf("err %q", v.Err)
	}
	mustKeep(t, "changed", path, part)
	if _, err := m.handle(dlReq{Action: "startOver", ID: id}); err != nil {
		t.Fatal(err)
	}
	v = waitState(t, m, id, "done", 20*time.Second)
	if b, _ := os.ReadFile(v.Path); v.Path != path || !bytes.Equal(b, newer) {
		t.Fatalf("after starting over: %s, %d bytes", v.Path, len(b))
	}
	if _, err := m.handle(dlReq{Action: "startOver", ID: id}); err == nil {
		t.Error("a finished download cannot be started over")
	}
}

func keepItem2(t *testing.T, m *dlManager, s *keepSrv, data []byte) (string, string, []byte) {
	s.URL += "/second"
	return keepItem(t, m, s, data)
}

func TestMirrorContinuesThePartial(t *testing.T) {
	data := randData(1, 4<<20)
	s, mir := newKeepSrv(t, data), newKeepSrv(t, data)
	s.etag, mir.etag = `"a"`, `"mirror"`
	m := newTestMgr(t, env1())
	id, path, _ := keepItem(t, m, s, data, mir.URL+"/movie.mkv")
	s.set(func() { s.page = true })
	_ = m.resume(id)
	waitState(t, m, id, "done", 20*time.Second)
	if b, _ := os.ReadFile(path); !bytes.Equal(b, data) {
		t.Fatal("content")
	}
	if n := atomic.LoadInt64(&mir.sent); n > int64(len(data))*5/8 {
		t.Errorf("the mirror sent %d bytes: the partial was not used", n)
	}
}

func TestWebPagesStillDownload(t *testing.T) {
	s := newKeepSrv(t, nil)
	s.page = true
	m := newTestMgr(t, env1())
	for _, p := range []string{"/page.html", "/page", "/index.php?x=1", "/movie.zip"} { // the person was asked in the Add box
		v := waitState(t, m, addOne(t, m, s.URL+p), "done", 10*time.Second)
		if b, _ := os.ReadFile(v.Path); !strings.Contains(string(b), "<html>") {
			t.Errorf("%s: %q", p, b)
		}
		if v.Mime != "text/html" {
			t.Errorf("%s: %q", p, v.Mime)
		}
	}
	// a page that grew since the pause, saved as a page: "changed", not "expired"
	page := bytes.Repeat([]byte("<p>x</p>"), 1<<18)
	s.set(func() { s.page, s.mime, s.data = false, "text/html", append(page, "more"...) })
	path := filepath.Join(t.TempDir(), "big.html")
	writePartial(t, path, page, `"a"`, "")
	if err := keepRun(path, s.URL+"/big.html"); !errors.Is(err, errDlChanged) {
		t.Error(err)
	}
}

// A site that cannot resume starts from the beginning each time, as before; a sign-in page is still noticed.
func TestDownloadWithoutResume(t *testing.T) {
	data := randData(3, 3<<20)
	s := newKeepSrv(t, data)
	s.noRange, s.unknown = true, true
	path := filepath.Join(t.TempDir(), "movie.mkv")
	os.WriteFile(dlPartPath(path), data[:1<<20], 0o644)
	run := func() error {
		return newDlTask(dlSpec{URL: s.URL + "/movie.mkv", Path: path, Type: "video/x-matroska"}, env1()).Run(context.Background())
	}
	s.set(func() { s.page = true })
	if err := run(); !errors.Is(err, errDlExpired) {
		t.Fatalf("sign-in page: %v", err)
	}
	if fi, _ := os.Stat(dlPartPath(path)); fi == nil || fi.Size() != 1<<20 {
		t.Fatal("the unfinished file was emptied")
	}
	s.set(func() { s.page = false })
	if err := run(); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, data) {
		t.Fatal("content")
	}
}

func TestStreamPartsAreKeptWhenThePlaylistReadsDifferently(t *testing.T) {
	const n = 6
	var mode atomic.Value
	mode.Store("a")
	var hits atomic.Int32
	seg := func(set string, i int) []byte { return randData(int64(i)+int64(set[0])*100, 5000) }
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m := mode.Load().(string)
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			if m == "page" {
				w.Header().Set("Content-Type", "text/html")
				fmt.Fprint(w, "<html>sign in</html>")
				return
			}
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n")
			for i := 0; i < n; i++ {
				fmt.Fprintf(w, "#EXTINF:4,\n/%s/%d.ts\n", m, i)
			}
			fmt.Fprint(w, "#EXT-X-ENDLIST\n")
			return
		}
		hits.Add(1)
		var set string
		var i int
		fmt.Sscanf(strings.ReplaceAll(strings.Trim(r.URL.Path, "/"), "/", " "), "%s %d.ts", &set, &i)
		if set == "signed" { // the same video behind a new signature
			set = "a"
		}
		w.Write(seg(set, i))
	}))
	defer s.Close()
	path := filepath.Join(t.TempDir(), "v.ts")
	dir := hlsDir(path)
	os.MkdirAll(dir, 0o755)
	info, err := dlHLSInspect(context.Background(), http.DefaultClient, s.URL+"/v.m3u8", nil)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(hlsState{V: 1, Digest: hlsDigest(info.media), N: n})
	os.WriteFile(hlsStatePath(path), b, 0o644)
	for i := 0; i < 4; i++ {
		os.WriteFile(hlsSegPath(dir, i), seg("a", i), 0o644)
	}
	run := func() error {
		return newDlTask(dlSpec{URL: s.URL + "/v.m3u8", Path: path}, env1()).Run(context.Background())
	}
	for m, want := range map[string]string{"other": "file-changed", "page": "link-expired"} {
		mode.Store(m)
		if got := dlErrClass(run()); got != want {
			t.Errorf("%s: %q, want %q", m, got, want)
		}
		if got := len(hlsParts(dir)); got != 4 {
			t.Fatalf("%s: %d parts are left of 4", m, got)
		}
	}
	mode.Store("signed")
	hits.Store(0)
	if err := run(); err != nil {
		t.Fatal(err)
	}
	var want []byte
	for i := 0; i < n; i++ {
		want = append(want, seg("a", i)...)
	}
	if b, _ := os.ReadFile(path); !bytes.Equal(b, want) {
		t.Fatal("content")
	}
	if h := hits.Load(); h > 5 { // two that were missing and three to compare
		t.Errorf("%d parts were fetched", h)
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("the parts were left behind")
	}
}

func TestSignInPagesAreNotGluedIntoAVideo(t *testing.T) {
	var out atomic.Bool
	seg := func(i int) []byte { return randData(int64(i)+7, 5000) }
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, ".m3u8") {
			w.Header().Set("Content-Type", "application/vnd.apple.mpegurl")
			fmt.Fprint(w, "#EXTM3U\n#EXTINF:4,\n/0.ts\n#EXTINF:4,\n/1.ts\n#EXT-X-ENDLIST\n")
			return
		}
		w.Header().Set("Content-Type", "text/html") // some servers say this about real parts too
		if out.Load() && r.URL.Path == "/1.ts" {
			fmt.Fprint(w, "\n<!DOCTYPE html><html>please sign in</html>")
			return
		}
		var i int
		fmt.Sscanf(r.URL.Path, "/%d.ts", &i)
		w.Write(seg(i))
	}))
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	out.Store(true)
	it, err := m.add(dlAdd{URL: s.URL + "/v.m3u8"})
	if err != nil {
		t.Fatal(err)
	}
	v := waitState(t, m, it.ID, "error", 60*time.Second)
	if !strings.Contains(v.Err, "web page instead of the file") {
		t.Fatal(v.Err)
	}
	out.Store(false)
	if err := m.resume(it.ID); err != nil {
		t.Fatal(err)
	}
	v = waitState(t, m, it.ID, "done", 60*time.Second)
	if b, _ := os.ReadFile(v.Path); !bytes.Equal(b, append(seg(0), seg(1)...)) {
		t.Fatalf("the video is wrong (%d bytes)", len(b))
	}
}
