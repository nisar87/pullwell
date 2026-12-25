package dm

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func loadStr(path string) (string, LoadState) {
	got := ""
	st := SafeLoad(path, func(b []byte) error { return json.Unmarshal(b, &got) })
	return got, st
}

func TestSafeFileKeepsTheLastGoodCopy(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "sub", "x.json")
	if _, st := loadStr(p); st != LoadedNone {
		t.Fatal(st)
	}
	for _, s := range []string{`"one"`, `"two"`} {
		if err := SafeWrite(p, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if got, st := loadStr(p); got != "two" || st != LoadedFile {
		t.Fatal(got, st)
	}
	for name, bad := range map[string]string{"empty": "", "cut": `"tw`, "zeros": "\x00\x00\x00", "another kind": `{"a":1}`} {
		os.WriteFile(p, []byte(bad), 0o600)
		if got, st := loadStr(p); got != "one" || st != LoadedBackup {
			t.Errorf("%s: %q %v", name, got, st)
		}
	}
	os.Remove(p) // the power went between the two renames
	if got, st := loadStr(p); got != "one" || st != LoadedBackup {
		t.Error(got, st)
	}
	// a damaged file does not become the copy
	os.WriteFile(p, nil, 0o600)
	if err := SafeWrite(p, []byte(`"three"`), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p + ".bak"); string(b) != `"one"` {
		t.Errorf("copy: %q", b)
	}
	os.WriteFile(p, []byte("x"), 0o600)
	os.WriteFile(p+".bak", []byte("y"), 0o600)
	if got, st := loadStr(p); got != "" || st != LoadedDamaged {
		t.Error(got, st)
	}
	if b, _ := os.ReadFile(p + ".bad"); string(b) != "x" {
		t.Errorf("the damaged file was not kept: %q", b)
	}
}

func TestSafeFileModeIsNotWidened(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("file modes are a Unix thing")
	}
	p := filepath.Join(t.TempDir(), "x.json")
	os.WriteFile(p, []byte(`1`), 0o600)
	os.WriteFile(p+".tmp", []byte(`left over`), 0o666)
	if err := SafeWrite(p, []byte(`2`), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{p, p + ".bak"} {
		if fi, err := os.Stat(f); err != nil {
			t.Error(err)
		} else if fi.Mode().Perm() != 0o600 {
			t.Errorf("%s: %v", f, fi.Mode())
		}
	}
}

func dlWriteList(t *testing.T, name string, items ...dlItem) {
	t.Helper()
	b, _ := json.Marshal(dlDisk{Config: dlConfig{Dir: filepath.Join(H.Root, "mine"), MaxActive: 7}, Items: items, Seq: 40})
	os.MkdirAll(filepath.Dir(dlFile()), 0o755)
	if err := os.WriteFile(filepath.Join(filepath.Dir(dlFile()), name), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func listIDs(m *dlManager) string {
	var ids []string
	for _, v := range m.views() {
		ids = append(ids, v.ID)
	}
	return strings.Join(ids, " ")
}

func TestDamagedListIsReadFromTheCopy(t *testing.T) {
	m := newTestMgr(t, env1())
	var notes []string
	old := H.Notify
	H.Notify = func(a, b string) { notes = append(notes, a) }
	defer func() { H.Notify = old }()
	dlWriteList(t, "downloads.json.bak", dlItem{ID: "d1", URL: "http://x.example/a", State: "paused"})
	os.WriteFile(dlFile(), nil, 0o600)
	m.reset()
	m.load()
	if ids := listIDs(m); ids != "d1" || m.config().MaxActive != 7 {
		t.Fatalf("items %q, config %+v", ids, m.config())
	}
	if len(notes) != 1 || !strings.Contains(notes[0], "damaged") {
		t.Errorf("notes: %q", notes)
	}
}

func TestListThatCannotBeReadIsNotReplaced(t *testing.T) {
	m := newTestMgr(t, env1())
	// a folder in its place fails to be read, like a file another program holds
	if err := os.MkdirAll(filepath.Join(dlFile(), "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	m.reset()
	m.load()
	no := false
	it, err := m.add(dlAdd{URL: "http://x.example/new", Start: &no})
	if err != nil {
		t.Fatal(err)
	}
	m.save()
	if _, err := os.Stat(filepath.Join(dlFile(), "x")); err != nil {
		t.Fatal("it was replaced")
	}
	os.RemoveAll(dlFile())
	dlWriteList(t, "downloads.json", dlItem{ID: "d1", URL: "http://x.example/a", State: "paused"}, dlItem{ID: "d2", URL: "http://x.example/b", State: "done"})
	end := time.Now().Add(15 * time.Second) // the loop tries again by itself
	for time.Now().Before(end) && listIDs(m) != "d1 d2 "+it.ID {
		time.Sleep(50 * time.Millisecond)
	}
	if ids := listIDs(m); ids != "d1 d2 "+it.ID || m.config().MaxActive != 7 {
		t.Fatalf("items %q, config %+v", ids, m.config())
	}
	m.save()
	if b, _ := os.ReadFile(dlFile()); !strings.Contains(string(b), "/a") || !strings.Contains(string(b), "/new") {
		t.Errorf("saved: %s", b)
	}
}

func TestListThatCannotBeSavedIsSavedLater(t *testing.T) {
	m := newTestMgr(t, env1())
	no := false
	if _, err := m.add(dlAdd{URL: "http://x.example/one", Start: &no}); err != nil {
		t.Fatal(err)
	}
	m.save()
	before, _ := os.ReadFile(dlFile())
	block := filepath.Join(dlFile()+".tmp", "x") // the new version cannot be written, like on a full disk
	os.MkdirAll(block, 0o755)
	if _, err := m.add(dlAdd{URL: "http://x.example/two", Start: &no}); err != nil {
		t.Fatal(err)
	}
	m.save()
	if b, _ := os.ReadFile(dlFile()); string(b) != string(before) || len(b) == 0 {
		t.Fatalf("the good file was changed: %q", b)
	}
	os.RemoveAll(dlFile() + ".tmp")
	end := time.Now().Add(15 * time.Second)
	for time.Now().Before(end) {
		if b, _ := os.ReadFile(dlFile()); strings.Contains(string(b), "/two") {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Error("the list was never saved again")
}

func TestRemovedSecretsAreNotLeftInTheCopy(t *testing.T) {
	m := newTestMgr(t, env1())
	no := false
	it, err := m.add(dlAdd{URL: "http://x.example/one", Start: &no, Header: map[string]string{"Cookie": "sid=SECRET1"}})
	if err != nil {
		t.Fatal(err)
	}
	m.save()
	if b, _ := os.ReadFile(dlFile()); !strings.Contains(string(b), "SECRET1") {
		t.Fatal("the test expects the cookie in the list")
	}
	if err := m.remove(it.ID, false); err != nil {
		t.Fatal(err)
	}
	m.save()
	l := &dlLogins{}
	for _, h := range []string{"a.example", "b.example"} {
		if err := l.set(h, "u-"+h, "p"); err != nil {
			t.Skip(err)
		}
	}
	if err := l.remove("a.example"); err != nil {
		t.Fatal(err)
	}
	for f, secret := range map[string]string{dlFile(): "SECRET1", loginsFile(): "u-a.example"} {
		for _, x := range []string{"", ".bak", ".tmp"} {
			if b, _ := os.ReadFile(f + x); strings.Contains(string(b), secret) {
				t.Errorf("%s is still in %s", secret, filepath.Base(f+x))
			}
		}
	}
	os.WriteFile(loginsFile(), []byte("{"), 0o600)
	if l = (&dlLogins{}); len(l.list()) != 1 {
		t.Error("the logins were lost with a damaged file")
	}
}

func TestPairedBrowsersSurviveADamagedFile(t *testing.T) {
	newTestMgr(t, env1())
	s := &extStore{MinMB: 5}
	s.load()
	s.mu.Lock()
	s.Browsers = []extBrowser{{ID: "b1", Name: "One"}}
	s.saveLocked()
	s.Browsers = append(s.Browsers, extBrowser{ID: "b2", Name: "Two"})
	s.saveLocked()
	s.mu.Unlock()
	os.WriteFile(extFile(), []byte("{\"browsers\":[{"), 0o600)
	s2 := &extStore{MinMB: 5}
	s2.load()
	if len(s2.Browsers) != 1 || s2.MinMB != 5 {
		t.Fatalf("%+v", s2.Browsers)
	}
	s2.revoke("b1")
	os.WriteFile(extFile(), nil, 0o600)
	s3 := &extStore{MinMB: 5}
	s3.load()
	if len(s3.Browsers) != 0 {
		t.Error("a removed browser came back")
	}
}
