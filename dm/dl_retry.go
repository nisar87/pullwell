package dm

import (
	"errors"
	"io"
	"net"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

// ---- trying again ---------------------------------------------------------------------------------------------------
//
// A download that got further since the last problem starts counting its tries from the beginning. Without progress, a
// server that refuses is asked dlMaxRetries times more; when the network is the problem, it goes on for dlGiveUp.

const (
	dlMaxRetries   = 6
	dlRealProgress = 1 << 20         // less than this is not progress: a server that lets only a few bytes through must not be asked without end
	dlMaxBackoff   = 5 * time.Minute // between two tries
	dlGiveUp       = 24 * time.Hour  // of trying without progress
	dlLongWait     = time.Minute     // a longer Retry-After ends the run, so that another download gets the place
	dlStuckAfter   = 315             // seconds without progress (5+10+20+40+80+160): "shut down when finished" does not wait for it any more
)

func (e *dlEntry) freshTries() { e.Retries, e.RetryAt, e.Waited, e.mirrorTries = 0, 0, 0, 0 }

// dlStartOrder is the order in which waiting downloads get a free place: as in the list, but those that got nowhere for
// a while come after the others, the ones tried least first. Otherwise a few dozen links to a website that never
// answers would take every place in turn, for as long as they are tried.
func dlStartOrder(items []*dlEntry) []*dlEntry {
	rank := func(e *dlEntry) int {
		if e.Waited < 30 { // new, or it was getting further until just now
			return 0
		}
		return e.Retries
	}
	out := slices.Clone(items)
	slices.SortStableFunc(out, func(a, b *dlEntry) int { return rank(a) - rank(b) })
	return out
}

// countProgress looks at what the run that just ended brought.
func (e *dlEntry) countProgress() {
	if e.Done >= e.Mark+dlRealProgress {
		e.Mark = e.Done
		e.freshTries()
	} else {
		// the run itself is part of the time; not more than a few minutes of it, the PC may have slept
		e.Waited += int64(min(max(time.Since(e.started), 0), dlMaxBackoff) / time.Second)
	}
}

// nextTry says how long to wait before the next try after err (0: stop). gaveUp: the 24 hours are over.
func (e *dlEntry) nextTry(err error, received bool) (wait time.Duration, gaveUp bool) {
	wait = min(5*time.Second<<uint(min(e.Retries, 10)), dlMaxBackoff)
	// a site that cannot resume sends everything again each time: that is not repeated all day
	if dlNetClass(err) != "" && !(e.NoResume && received) {
		if time.Duration(e.Waited)*time.Second >= dlGiveUp {
			return 0, true
		}
		return wait, false
	}
	if e.Retries >= dlMaxRetries {
		return 0, false
	}
	var he dlHTTPErr
	if errors.As(err, &he) {
		wait = max(wait, he.Retry)
	}
	return wait, false
}

func dlRetryNote(at int64, now time.Time) string {
	t := time.Unix(at, 0)
	if t.Sub(now) < 90*time.Second {
		return "Trying again soon"
	}
	return "Trying again at " + t.Format("15:04")
}

// dlPartErr: one piece failed too often. The reason stays readable for errors.As (the server's Retry-After, the kind of network problem).
type dlPartErr struct{ err error }

func (e dlPartErr) Error() string {
	return "part of the file could not be downloaded: " + dlFmtErr(e.err)
}

func (e dlPartErr) Unwrap() error {
	var he dlHTTPErr
	if errors.As(e.err, &he) && he.Code < 500 && he.Code != 429 {
		return nil // an odd answer to one piece is no verdict about the file: it is tried again
	}
	return e.err
}

// dlNetClass names a problem of the network ("" = it is something else, for example an answer of the server).
func dlNetClass(err error) string {
	var he dlHTTPErr
	if err == nil || errors.As(err, &he) {
		return ""
	}
	var no syscall.Errno
	if errors.As(err, &no) {
		if c := dlErrnoClass(no, runtime.GOOS); c != "" {
			return c
		}
	}
	var de *net.DNSError
	if errors.As(err, &de) {
		return "dns"
	}
	if errors.Is(err, io.ErrUnexpectedEOF) {
		return "reset"
	}
	low := strings.ToLower(err.Error())
	if strings.Contains(low, "x509") || strings.Contains(low, "certificate") {
		return ""
	}
	for _, c := range [][2]string{
		{"no connection is available", "no-connection"},
		{"no such host", "dns"}, {"server misbehaving", "dns"},
		{"connection refused", "refused"},
		{"timeout", "timeout"}, {"deadline exceeded", "timeout"}, {"stopped sending", "timeout"},
		{"connection reset", "reset"}, {"unexpected eof", "reset"}, {"broken pipe", "reset"},
		{"network is unreachable", "unreachable"}, {"no route", "unreachable"},
	} {
		if strings.Contains(low, c[0]) {
			return c[1]
		}
	}
	var ue interface{ Timeout() bool }
	if errors.As(err, &ue) && ue.Timeout() {
		return "timeout"
	}
	var oe *net.OpError
	if errors.As(err, &oe) && errors.Is(oe.Err, io.EOF) || errors.Is(err, io.EOF) {
		return "reset"
	}
	return ""
}

// dlErrnoClass: Windows reports its own numbers (WSAE...), with a text in the language of the PC.
func dlErrnoClass(no syscall.Errno, goos string) string {
	if goos == "windows" {
		switch uintptr(no) {
		case 10061:
			return "refused"
		case 10052, 10053, 10054, 10058:
			return "reset"
		case 10060:
			return "timeout"
		case 10050, 10051, 10064, 10065, 10049:
			return "unreachable"
		case 11001, 11002, 11003, 11004:
			return "dns"
		}
		return ""
	}
	switch no {
	case syscall.ECONNREFUSED:
		return "refused"
	case syscall.ECONNRESET, syscall.EPIPE, syscall.ECONNABORTED:
		return "reset"
	case syscall.ETIMEDOUT:
		return "timeout"
	case syscall.ENETUNREACH, syscall.EHOSTUNREACH, syscall.ENETDOWN, syscall.EADDRNOTAVAIL:
		return "unreachable"
	}
	return ""
}

// idleSoon waits up to a minute for the moment when no piece of the file has been coming in for three seconds.
func (t *dlTask) idleSoon() bool {
	since := time.Now()
	for end := since.Add(dlLongWait); time.Now().Before(end); {
		select {
		case <-t.ctx.Done():
			return false
		case <-time.After(250 * time.Millisecond):
		}
		t.mu.Lock()
		for _, p := range t.pieces {
			if len(p.atts) > 0 {
				since = time.Now()
			}
		}
		t.mu.Unlock()
		if time.Since(since) >= 3*time.Second {
			return true
		}
	}
	return false
}
