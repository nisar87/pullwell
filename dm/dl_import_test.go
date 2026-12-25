package dm

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestImportedFinishedDownloadsStayFinished(t *testing.T) {
	var asked atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked.Add(1)
		w.Write([]byte("hello"))
	}))
	defer s.Close()
	m := newTestMgr(t, env1())
	here := waitState(t, m, addOne(t, m, s.URL+"/here.zip"), "done", 10*time.Second)
	waitState(t, m, addOne(t, m, s.URL+"/gone.zip"), "done", 10*time.Second)
	other := waitState(t, m, addOne(t, m, s.URL+"/other.zip"), "done", 10*time.Second)
	no := false
	if _, err := m.add(dlAdd{URL: s.URL + "/open.zip", Start: &no}); err != nil {
		t.Fatal(err)
	}
	out, err := m.handle(dlReq{Action: "export"})
	if err != nil {
		t.Fatal(err)
	}
	list, _ := json.Marshal(out["file"])
	dir := filepath.Dir(here.Path)
	os.Remove(filepath.Join(dir, "gone.zip"))
	os.WriteFile(other.Path, []byte("another file with that name"), 0o644)

	m.shutdown() // the next one changes the folder both would save to
	m2 := newTestMgr(t, env1())
	setCfg(t, m2, func(c *dlConfig) { c.Dir, c.UseCategories = dir, false })
	asked.Store(0)
	res, err := m2.handle(dlReq{Action: "import", Text: string(list)})
	if err != nil || res["imported"].(int) != 4 {
		t.Fatal(res, err)
	}
	by := map[string]dlView{}
	for _, v := range m2.views() {
		by[v.Name] = v
	}
	for _, n := range []string{"here.zip", "gone.zip", "other.zip"} {
		if v := by[n]; v.State != "done" || v.Size != 5 || v.Finished == 0 {
			t.Errorf("%s: %s, %d bytes, finished %d", n, v.State, v.Size, v.Finished)
		}
	}
	if by["open.zip"].State == "done" {
		t.Error("an unfinished one became finished")
	}
	if by["here.zip"].Path != here.Path || by["gone.zip"].Path != "" || by["other.zip"].Path != "" {
		t.Errorf("paths: %q %q %q", by["here.zip"].Path, by["gone.zip"].Path, by["other.zip"].Path)
	}
	if by["gone.zip"].Note == "" || by["here.zip"].Note != "" {
		t.Errorf("notes: %q %q", by["gone.zip"].Note, by["here.zip"].Note)
	}
	_ = m2.pause(by["open.zip"].ID)
	time.Sleep(700 * time.Millisecond)
	asked.Store(0)
	m2.mu.Lock()
	m2.find(by["open.zip"].ID).URL = "http://127.0.0.1:1/x" // only the finished ones could ask the server now
	m2.mu.Unlock()
	if _, err := m2.handle(dlReq{Action: "resumeAll"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond)
	if n := asked.Load(); n != 0 {
		t.Errorf("Resume all fetched finished downloads again (%d requests)", n)
	}
	// an older list says only "finished"
	old := `{"app":"` + strings.ToLower(hName()) + `-downloads","version":1,"items":[{"url":"http://e.example/a.zip","name":"a.zip","finished":true}]}`
	if _, err := m2.handle(dlReq{Action: "import", Text: old}); err != nil {
		t.Fatal(err)
	}
	for _, v := range m2.views() {
		if v.Name == "a.zip" && v.State != "done" {
			t.Error("old list:", v.State)
		}
	}
}

func TestLargeRequestsReachTheDownloadsRouteOnly(t *testing.T) {
	newTestMgr(t, env1())
	mux := http.NewServeMux()
	was := Enabled()
	enabledFlag.set(true)
	defer enabledFlag.set(was)
	registerDownloadRoutes(mux)
	post := func(path string, size int) string {
		b, _ := json.Marshal(map[string]any{"action": "torrentInfo", "torrent": strings.Repeat("A", size)})
		r := httptest.NewRequest("POST", path, bytes.NewReader(b))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		return w.Body.String()
	}
	if got := post("/api/downloads", 14<<20); strings.Contains(got, "bad request") {
		t.Errorf("a .torrent file of 10 MB: %s", got)
	}
	if got := post("/api/downloads", 25<<20); !strings.Contains(got, "bad request") {
		t.Errorf("25 MB: %s", got)
	}
}
