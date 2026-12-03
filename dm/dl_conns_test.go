package dm

import (
	"testing"
	"time"
)

// A person who asks for 16 connections gets 16 at once, not 8 that may grow.
func TestDLConnectionsChosenAreOpenedAtOnce(t *testing.T) {
	size := int64(64 * MiB)
	for _, c := range []struct {
		name  string
		spec  dlSpec
		least int
		most  int
	}{
		{"fixed 16", dlSpec{MaxPerLine: 16, Fixed: true}, 16, 16},
		{"the general setting 12", dlSpec{MaxPerLine: 12}, 12, 12},
		{"the usual 8", dlSpec{MaxPerLine: 8}, 8, 8},
		{"fixed 3", dlSpec{MaxPerLine: 3, Fixed: true}, 3, 3},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := newSim(size)
			s.perConn = 3 * MiB
			defer s.Close()
			tk, _, err := runDl(t, newSimEnv(newSimLine("A", "127.0.0.1", 0)), s.URL+"/file.bin", c.spec)
			mustOK(t, tk, err, size)
			if p := s.peakConns(); p < c.least || p > c.most {
				t.Fatalf("%d connections at the most, wanted %d to %d", p, c.least, c.most)
			}
		})
	}
}

// Changing the number while the download runs takes effect at once.
func TestDLConnectionsChangeWhileRunning(t *testing.T) {
	size := int64(96 * MiB)
	s := newSim(size)
	s.perConn = 2 * MiB
	defer s.Close()
	env := newSimEnv(newSimLine("A", "127.0.0.1", 0))
	path := t.TempDir() + "/out.bin"
	tk := newDlTask(dlSpec{URL: s.URL + "/file.bin", Path: path, MaxPerLine: 4, Fixed: true}, env)
	done := make(chan error, 1)
	go func() { done <- tk.Run(t.Context()) }()
	time.Sleep(1500 * time.Millisecond)
	if p := s.peakConns(); p != 4 {
		t.Fatalf("before the change: %d connections, wanted 4", p)
	}
	tk.SetConns(16, 8)
	deadline := time.Now().Add(20 * time.Second)
	for s.peakConns() < 16 && time.Now().Before(deadline) {
		time.Sleep(100 * time.Millisecond)
	}
	if p := s.peakConns(); p != 16 {
		t.Fatalf("after the change: %d connections, wanted 16", p)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
