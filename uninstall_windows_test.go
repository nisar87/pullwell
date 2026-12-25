package main

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func uninstallFixture(t *testing.T) (exe, prev, data string, held *os.File) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "My programs (x86) & more")
	exe, prev, data = filepath.Join(dir, "App.exe"), filepath.Join(dir, "App-previous.exe"), filepath.Join(dir, "data")
	if err := os.MkdirAll(filepath.Join(data, "window", "Cache"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{exe, prev, filepath.Join(data, "app.log"), filepath.Join(dir, "other.txt")} {
		if err := os.WriteFile(f, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	held, err := os.Create(filepath.Join(data, "window", "Cache", "held")) // cannot be deleted while it is open
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Close() })
	c := hiddenCmd(filepath.Join(os.Getenv("SystemRoot"), "System32", "cmd.exe"))
	c.SysProcAttr.CmdLine = uninstallCmd(exe, prev, data)
	if err := c.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.Process.Kill(); _ = c.Wait() })
	return exe, prev, data, held
}

func goneWithin(d time.Duration, f string) bool {
	for end := time.Now().Add(d); time.Now().Before(end); time.Sleep(200 * time.Millisecond) {
		if _, err := os.Stat(f); os.IsNotExist(err) {
			return true
		}
	}
	return false
}

// A file held for longer than the old 24 seconds does not leave the data folder behind.
func TestUninstallWaitsForAHeldFile(t *testing.T) {
	t.Parallel()
	exe, prev, data, held := uninstallFixture(t)
	if !goneWithin(20*time.Second, exe) || !goneWithin(10*time.Second, prev) {
		t.Fatal("the program files are still there")
	}
	time.Sleep(28 * time.Second)
	if _, err := os.Stat(data); err != nil {
		t.Fatal("the held file did not keep the folder: this test shows nothing")
	}
	held.Close()
	if !goneWithin(20*time.Second, data) {
		t.Fatal("the data folder is still there")
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(exe), "other.txt")); err != nil {
		t.Fatal("a file that is not the program's was deleted")
	}
}

// Installed again while the old folder was still held: the new copy and its data stay.
func TestUninstallLeavesANewCopyAlone(t *testing.T) {
	t.Parallel()
	exe, prev, data, held := uninstallFixture(t)
	if !goneWithin(20*time.Second, exe) || !goneWithin(10*time.Second, prev) {
		t.Fatal("the program files are still there")
	}
	time.Sleep(time.Second)
	if err := os.WriteFile(exe, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(5 * time.Second)
	held.Close()
	time.Sleep(10 * time.Second)
	for _, f := range []string{exe, data} {
		if _, err := os.Stat(f); err != nil {
			t.Fatal(err)
		}
	}
}
