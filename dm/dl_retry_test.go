package dm

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// endedRun is a run that is over, with what it had downloaded.
type endedRun struct {
	done     int64
	noResume bool
}

func (f *endedRun) Run(context.Context) error { return nil }
func (f *endedRun) Progress() dlProgress {
	return dlProgress{Done: f.done, Total: 100e9, NoResume: f.noResume}
}
func (f *endedRun) FinalPath() string { return "" }
func (f *endedRun) SetRate(float64)   {}

// retryItem is a download in a list whose loop does not run, so that the test ends its runs itself.
func retryItem(t *testing.T) (*dlManager, *dlEntry) {
	oldRoot := H.Root
	H.Root = t.TempDir()
	t.Cleanup(func() { H.Root = oldRoot })
	m := newDlManager(env1().Lines)
	e := &dlEntry{dlItem: dlItem{ID: "x", URL: "http://x.example/a", State: "queued", Size: 100e9}}
	m.items = []*dlEntry{e}
	return m, e
}

// end finishes one run and returns how long the download waits before the next one.
func endRun(m *dlManager, e *dlEntry, done int64, noResume bool, err error) time.Duration {
	e.running, e.State, e.doneCh = true, "downloading", make(chan struct{})
	e.started = time.Now()
	m.finishRun(e, &endedRun{done, noResume}, err)
	if e.State != "queued" {
		return 0
	}
	return time.Until(time.Unix(e.RetryAt, 0)).Round(time.Second)
}

var errCut = &url.Error{Op: "Get", URL: "http://x.example/a", Err: errors.New("read tcp: connection reset by peer")}

func TestRetriesStartAgainAfterProgress(t *testing.T) {
	for name, err := range map[string]error{"network": errCut, "server": dlHTTPErr{Code: 503}} {
		m, e := retryItem(t)
		for i := int64(1); i <= 30; i++ {
			if w := endRun(m, e, i*(5<<20), false, err); w < 3*time.Second || w > 6*time.Second {
				t.Fatalf("%s: problem %d after 5 MB more: state %s, wait %v", name, i, e.State, w)
			}
		}
	}
	// a server that lets a few bytes through each time is not asked without end, nor in a hot loop
	m, e := retryItem(t)
	n, total := 0, time.Duration(0)
	for ; n < 100; n++ {
		w := endRun(m, e, int64(n+1)*1000, false, dlHTTPErr{Code: 503})
		if w == 0 {
			break
		}
		total += w
	}
	if n != dlMaxRetries || total < 5*time.Minute {
		t.Errorf("trickle: %d tries in %v", n, total)
	}
}

func TestNetworkOutageIsWaitedOut(t *testing.T) {
	for name, err := range map[string]error{
		"offline": errors.New("no connection is available right now"),
		"dns":     &net.DNSError{Err: "no such host", Name: "x.example", IsNotFound: true},
		"cut":     dlPartErr{errCut},
		"timeout": context.DeadlineExceeded,
	} {
		m, e := retryItem(t)
		var total, longest time.Duration
		n := 0
		for ; n < 2000; n++ {
			w := endRun(m, e, 5<<20, false, err)
			if w == 0 {
				break
			}
			total, longest = total+w, max(longest, w)
		}
		if total < 23*time.Hour || total > 25*time.Hour || longest > 5*time.Minute+time.Second {
			t.Errorf("%s: gave up after %v (%d tries, the longest wait %v)", name, total, n, longest)
		}
		if e.State != "error" || !strings.Contains(e.Err, "24 hours") {
			t.Errorf("%s: %s %q", name, e.State, e.Err)
		}
		if len(e.Log) > 59 {
			t.Errorf("%s: the log is flooded", name)
		}
		// progress in between starts the 24 hours again
		_ = m.resume(e.ID)
		for i := 0; i < 200; i++ {
			endRun(m, e, 5<<20, false, err)
		}
		before := e.Waited
		endRun(m, e, 9<<20, false, err)
		if e.Waited >= before || e.State != "queued" {
			t.Errorf("%s: %d s counted after progress", name, e.Waited)
		}
	}
	// a site that cannot resume would send everything again each time
	m, e := retryItem(t)
	n := 0
	for ; n < 100 && endRun(m, e, 900<<10, true, errCut) > 0; n++ {
	}
	if n != dlMaxRetries {
		t.Errorf("without resume: %d tries", n)
	}
}

func TestServerRefusalsKeepTheirLimit(t *testing.T) {
	m, e := retryItem(t)
	n := 0
	for ; n < 100; n++ {
		w := endRun(m, e, 5<<20, false, dlHTTPErr{Code: 503, Retry: 20 * time.Minute})
		if w == 0 {
			break
		}
		if w < 19*time.Minute || w > 21*time.Minute {
			t.Fatalf("try %d waits %v although the server asked for 20 minutes", n, w)
		}
		if !strings.HasPrefix(e.Note, "Trying again at ") {
			t.Fatalf("note %q", e.Note)
		}
	}
	if n != dlMaxRetries {
		t.Errorf("%d tries", n)
	}
	if w := endRun(m, e, 5<<20, false, dlHTTPErr{Code: 404}); w != 0 {
		t.Error("404 is final")
	}
}

func TestRetryAfterHeader(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	for v, want := range map[string]time.Duration{
		"": 0, "7": 7 * time.Second, "600": 10 * time.Minute, "86400": time.Hour, "99999999999999999999999": time.Hour,
		"-5": 0, "soon": 0,
		now.Add(10 * time.Minute).Format(http.TimeFormat): 10 * time.Minute,
		now.Add(-time.Minute).Format(http.TimeFormat):     0,
		now.Add(48 * time.Hour).Format(http.TimeFormat):   time.Hour,
	} {
		r := &http.Response{Header: http.Header{"Retry-After": {v}, "Date": {now.Format(http.TimeFormat)}}}
		if got := dlRetryAfter(r); got != want {
			t.Errorf("%q: %v, want %v", v, got, want)
		}
	}
}

func TestNetworkProblemsAreRecognised(t *testing.T) {
	for no, want := range map[syscall.Errno]string{10061: "refused", 10054: "reset", 10053: "reset", 10060: "timeout", 10051: "unreachable", 10065: "unreachable", 11001: "dns", 5: ""} {
		if got := dlErrnoClass(no, "windows"); got != want {
			t.Errorf("windows %d: %q, want %q", int(no), got, want)
		}
	}
	// the real thing, on whatever system this runs
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	l.Close()
	_, err = http.Get("http://" + addr + "/")
	if got := dlNetClass(err); got != "refused" {
		t.Errorf("%v: %q", err, got)
	}
	if msg, again := dlFriendly(err); !again || msg != "The website refused the connection." {
		t.Errorf("%q", msg)
	}
	for _, e := range []error{nil, dlHTTPErr{Code: 503}, errDlChanged, errDlExpired, errors.New("x509: certificate signed by unknown authority"), errors.New("not enough space on the disk"), dlPartErr{dlHTTPErr{Code: 503}}} {
		if got := dlNetClass(e); got != "" {
			t.Errorf("%v is not a network problem: %q", e, got)
		}
	}
	if dlNetClass(&url.Error{Op: "Get", URL: "x", Err: io.EOF}) != "reset" {
		t.Error("a closed connection")
	}
}

// While one download waits for its next try, others run, and Pause and Resume work at once.
func TestWaitingItemDoesNotBlockOthersNorTheShutdown(t *testing.T) {
	var ok atomic.Bool
	busy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !ok.Load() {
			w.Header().Set("Retry-After", "1800")
			w.WriteHeader(503)
			return
		}
		io.WriteString(w, "hello")
	}))
	defer busy.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "good") }))
	defer good.Close()
	m := newTestMgr(t, env1())
	var power atomic.Value
	m.mu.Lock()
	m.power = func(k string) { power.Store(k) }
	m.mu.Unlock()
	setCfg(t, m, func(c *dlConfig) { c.MaxActive = 1; c.AfterAll = "sleep" })
	id := addOne(t, m, busy.URL+"/a.bin")
	v := waitState2(t, m, id, func(v dlView) bool { return v.State == "queued" && v.RetryAt > 0 })
	if w := time.Until(time.Unix(v.RetryAt, 0)); w < 25*time.Minute {
		t.Errorf("waits %v, the server asked for 30 minutes", w)
	}
	waitState(t, m, addOne(t, m, good.URL+"/b.bin"), "done", 10*time.Second)
	end := time.Now().Add(5 * time.Second)
	for time.Now().Before(end) && power.Load() == nil {
		time.Sleep(50 * time.Millisecond)
	}
	if power.Load() == nil {
		t.Error("one download that waits half an hour kept the PC on")
	}
	if err := m.pause(id); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, id, "paused", time.Second)
	_ = m.resume(id)
	waitState2(t, m, id, func(v dlView) bool { return v.State == "queued" && v.RetryAt > 0 })
	ok.Store(true)
	if err := m.resume(id); err != nil { // "now", without pausing first
		t.Fatal(err)
	}
	waitState(t, m, id, "done", 10*time.Second)
}

func waitState2(t *testing.T, m *dlManager, id string, f func(dlView) bool) dlView {
	t.Helper()
	end := time.Now().Add(10 * time.Second)
	var last dlView
	for time.Now().Before(end) {
		for _, v := range m.views() {
			if v.ID == id {
				if last = v; f(v) {
					return v
				}
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("state %q, err %q", last.State, last.Err)
	return last
}

// A long Retry-After in the middle of a file ends the run at once instead of holding the place.
func TestLongRetryAfterInTheMiddleFreesThePlace(t *testing.T) {
	data := randData(1, 4<<20)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var from int
		fmt.Sscanf(r.Header.Get("Range"), "bytes=%d-", &from)
		if from > 0 {
			w.Header().Set("Retry-After", "900")
			w.WriteHeader(429)
			return
		}
		http.ServeContent(w, r, "", time.Time{}, strings.NewReader(string(data)))
	}))
	defer s.Close()
	path := t.TempDir() + "/f.bin"
	start := time.Now()
	err := keepRun(path, s.URL+"/f.bin")
	var he dlHTTPErr
	if !errors.As(err, &he) || he.Retry != 15*time.Minute || time.Since(start) > 20*time.Second {
		t.Errorf("%v (retry %v) after %v", err, he.Retry, time.Since(start))
	}
	if _, err := os.Stat(dlStatePath(path)); err != nil {
		t.Error("the progress was not kept")
	}
}

func TestDownloadsThatGetNowhereStartAfterTheOthers(t *testing.T) {
	mk := func(id string, retries int, waited int64) *dlEntry {
		return &dlEntry{dlItem: dlItem{ID: id, Retries: retries, Waited: waited}}
	}
	items := []*dlEntry{mk("dead5", 5, 400), mk("dead1", 1, 35), mk("hiccup", 1, 5), mk("dead1b", 1, 35), mk("new", 0, 0)}
	var got []string
	for _, e := range dlStartOrder(items) {
		got = append(got, e.ID)
	}
	if s := strings.Join(got, " "); s != "hiccup new dead1 dead1b dead5" {
		t.Fatal(s)
	}
	if items[0].ID != "dead5" {
		t.Fatal("the list itself was reordered")
	}
}
