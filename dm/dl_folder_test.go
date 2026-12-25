package dm

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// pausedHalfway adds a download and pauses it when some of it is on the disk.
func pausedHalfway(t *testing.T, m *dlManager, link string) dlView {
	t.Helper()
	id := addOne(t, m, link)
	waitState(t, m, id, "downloading", 5*time.Second)
	time.Sleep(1500 * time.Millisecond)
	if _, err := m.handle(dlReq{Action: "pause", ID: id}); err != nil {
		t.Fatal(err)
	}
	v := waitState(t, m, id, "paused", 10*time.Second)
	if v.Done <= MiB || v.Done >= v.Size {
		t.Fatalf("not halfway: %d of %d", v.Done, v.Size)
	}
	return v
}

func setDirReq(m *dlManager, id, dir string) (map[string]any, error) {
	return m.handle(dlReq{Action: "setDir", ID: id, dlAdd: dlAdd{Dir: dir}})
}

func leftIn(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		out = append(out, e.Name())
	}
	return out
}

func TestSetDirCarriesThePartialFile(t *testing.T) {
	for _, otherDrive := range []bool{false, true} {
		size := int64(12 * MiB)
		s := newSim(size)
		s.perConn = 1 * MiB
		m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
		v := pausedHalfway(t, m, s.URL+"/file.bin")
		if otherDrive {
			dlRename = func(string, string) error { return errors.New("not the same drive") }
		}
		to := filepath.Join(t.TempDir(), "new", "place")
		r, err := setDirReq(m, v.ID, to)
		dlRename = os.Rename
		if err != nil || r["restarts"] != false {
			t.Fatalf("other drive %v: %v %v", otherDrive, r, err)
		}
		if left := leftIn(t, filepath.Dir(v.Path)); len(left) != 0 {
			t.Fatalf("other drive %v: left behind: %v", otherDrive, left)
		}
		if n := waitState(t, m, v.ID, "paused", time.Second); n.Done != v.Done || filepath.Dir(n.Path) != to {
			t.Fatalf("other drive %v: %d of %d kept, in %s", otherDrive, n.Done, v.Done, n.Path)
		}
		s.mu.Lock()
		before := s.seen["127.0.0.1"]
		s.mu.Unlock()
		if _, err := m.handle(dlReq{Action: "resume", ID: v.ID}); err != nil {
			t.Fatal(err)
		}
		n := waitState(t, m, v.ID, "done", 40*time.Second)
		if filepath.Dir(n.Path) != to || fileHash(t, n.Path) != simHash(size) {
			t.Fatalf("other drive %v: wrong place or content: %s", otherDrive, n.Path)
		}
		s.mu.Lock()
		again := s.seen["127.0.0.1"] - before
		s.mu.Unlock()
		if again > size-v.Done+MiB { // the last unfinished moments may be fetched again, not the whole file
			t.Fatalf("other drive %v: fetched %d bytes after the move, %d were missing", otherDrive, again, size-v.Done)
		}
		s.Close()
	}
}

func TestSetDirKeepsEverythingWhenTheMoveFails(t *testing.T) {
	s := newSim(12 * MiB)
	s.perConn = 1 * MiB
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	v := pausedHalfway(t, m, s.URL+"/file.bin")
	was := leftIn(t, filepath.Dir(v.Path))
	// no rename, and the copy of the second file fails: something is in its way
	dlRename = func(string, string) error { return errors.New("not the same drive") }
	defer func() { dlRename = os.Rename }()
	to := t.TempDir()
	block := filepath.Join(to, filepath.Base(dlStatePath(v.Path)))
	if err := os.WriteFile(block, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := setDirReq(m, v.ID, to); err == nil {
		t.Fatal("the copy should have failed")
	}
	if now := leftIn(t, filepath.Dir(v.Path)); len(now) != len(was) {
		t.Fatalf("lost files: %v, were %v", now, was)
	}
	if n := waitState(t, m, v.ID, "paused", time.Second); n.Path != v.Path || n.Done != v.Done || n.Dir != v.Dir {
		t.Fatalf("changed although it failed: %+v", n)
	}
}

func TestSetDirRefusals(t *testing.T) {
	s := newSim(12 * MiB)
	s.perConn = 1 * MiB
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	id := addOne(t, m, s.URL+"/file.bin")
	waitState(t, m, id, "downloading", 5*time.Second)
	to := t.TempDir()
	if _, err := setDirReq(m, id, to); err == nil || !strings.Contains(err.Error(), "Pause the download first") {
		t.Fatalf("while it runs: %v", err)
	}
	if _, err := m.handle(dlReq{Action: "pause", ID: id}); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, id, "paused", 10*time.Second)
	for _, bad := range []string{"", "Downloads", "../x", `\\.\C:`} {
		if _, err := setDirReq(m, id, bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	file := filepath.Join(to, "a-file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := setDirReq(m, id, filepath.Join(file, "sub")); err == nil {
		t.Error("a folder that cannot be made was accepted")
	}
	s.perConn = 0
	if _, err := m.handle(dlReq{Action: "resume", ID: id}); err != nil {
		t.Fatal(err)
	}
	waitState(t, m, id, "done", 40*time.Second)
	if _, err := setDirReq(m, id, to); err == nil {
		t.Error("a finished download was accepted")
	}
	if _, err := setDirReq(m, "nope", to); err == nil {
		t.Error("an unknown download was accepted")
	}
}

// The folder of one download is not usable: another folder makes it go on by itself.
func TestSetDirRepairsAFailedDownload(t *testing.T) {
	size := int64(3 * MiB)
	s := newSim(size)
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	file := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := m.handle(dlReq{Action: "add", dlAdd: dlAdd{URL: s.URL + "/file.bin", Dir: filepath.Join(file, "sub")}})
	if err != nil {
		t.Fatal(err)
	}
	id := out["added"].([]*dlItem)[0].ID
	if v := waitState(t, m, id, "error", 20*time.Second); !strings.Contains(v.Err, "cannot save to this folder") || v.Fix != "folder" {
		t.Fatalf("message: %s, fix %q", v.Err, v.Fix)
	}
	to := t.TempDir()
	if r, err := setDirReq(m, id, to); err != nil || r["restarts"] != false {
		t.Fatalf("%v %v", r, err)
	}
	if v := waitState(t, m, id, "done", 20*time.Second); filepath.Dir(v.Path) != to || fileHash(t, v.Path) != simHash(size) {
		t.Fatalf("%+v", v)
	}
}

// The old folder is gone with the partial file in it: the download starts over, and says so.
func TestSetDirSaysWhenThePartIsGone(t *testing.T) {
	size := int64(12 * MiB)
	s := newSim(size)
	s.perConn = 1 * MiB
	defer s.Close()
	m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
	v := pausedHalfway(t, m, s.URL+"/file.bin")
	if err := os.RemoveAll(filepath.Dir(v.Path)); err != nil {
		t.Fatal(err)
	}
	to := t.TempDir()
	r, err := setDirReq(m, v.ID, to)
	if err != nil || r["restarts"] != true {
		t.Fatalf("%v %v", r, err)
	}
	if n := waitState(t, m, v.ID, "paused", time.Second); n.Done != 0 || !strings.Contains(n.Log[len(n.Log)-1].S, "starts from the beginning") {
		t.Fatalf("%+v", n)
	}
}

func TestSetDirCarriesATorrent(t *testing.T) {
	for _, otherDrive := range []bool{false, true} {
		tt := makeTorrent("Tor", []tFile{{"sub/x.bin", 6 * MiB}, {"y.txt", 1000}}, 64<<10)
		sd := newSeeder(t, tt)
		sd.rate = 2 * MiB
		m := newTestMgr(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)))
		tr, _ := httpTracker(t, tt.meta.InfoHash, sd.addr()) // it knows the seeder again after the pause
		id := addOne(t, m, btMagnetLink(tt.meta.InfoHash, "Tor", []string{tr.URL + "/a"}))
		end := time.Now().Add(20 * time.Second)
		for waitState(t, m, id, "downloading", 5*time.Second).Done < 2*MiB && time.Now().Before(end) {
			time.Sleep(50 * time.Millisecond)
		}
		if _, err := m.handle(dlReq{Action: "pause", ID: id}); err != nil {
			t.Fatal(err)
		}
		v := waitState(t, m, id, "paused", 10*time.Second)
		if otherDrive {
			dlRename = func(string, string) error { return errors.New("not the same drive") }
		}
		to := t.TempDir()
		r, err := setDirReq(m, id, to)
		dlRename = os.Rename
		if err != nil || r["restarts"] != false {
			t.Fatalf("other drive %v: %v %v", otherDrive, r, err)
		}
		if left := leftIn(t, filepath.Dir(v.Path)); len(left) != 0 {
			t.Fatalf("other drive %v: left behind: %v", otherDrive, left)
		}
		before := atomic.LoadInt64(&sd.served)
		if _, err := m.handle(dlReq{Action: "resume", ID: id}); err != nil {
			t.Fatal(err)
		}
		n := waitState(t, m, id, "done", 40*time.Second)
		if filepath.Dir(n.Path) != to {
			t.Fatalf("other drive %v: %s", otherDrive, n.Path)
		}
		checkContent(t, tt, n.Path)
		if again := atomic.LoadInt64(&sd.served) - before; again > 5*MiB {
			t.Fatalf("other drive %v: %d bytes fetched again", otherDrive, again)
		}
	}
}
