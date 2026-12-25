package dm

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ---- keeping what is already downloaded ----------------------------------------------------------------------------
//
// An unfinished file that holds data is never emptied because the server answers something else than last time: the
// download stops with the reason, and only "Start over" (dlManager.startOver) throws the data away.
//
// Whether the server still has the same file is decided like this:
//   - another size: it changed;
//   - the same size and the same ETag (or, when a side has no ETag, the same date): it is the same file;
//   - the same size, but the ETag or date differ or are missing: the servers of a CDN and mirrors often disagree about
//     these, so a few pieces that are already here are fetched again and compared with the disk.

var (
	errDlExpired = errors.New("the website sent a web page instead of the file")
	errDlNoRange = errors.New("the website does not let this download continue")
)

func dlPage(mime string) bool { return mime == "text/html" || mime == "application/xhtml+xml" }

func dlPageName(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".html", ".htm", ".xhtml":
		return true
	}
	return false
}

func dlSameETag(a, b string) bool {
	return a != "" && strings.TrimPrefix(a, "W/") == strings.TrimPrefix(b, "W/")
}

// held reads the progress record of the unfinished file. nil: there is nothing that could be continued.
func (t *dlTask) held() (*dlState, error) {
	b, err := os.ReadFile(dlStatePath(t.spec.Path))
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil { // locked for a moment (a virus scanner): not a reason to start again
		return nil, fmt.Errorf("could not read the progress of this download: %w", err)
	}
	fi, err := os.Stat(dlPartPath(t.spec.Path))
	if err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("could not read the progress of this download: %w", err)
	}
	var st dlState
	if err != nil || json.Unmarshal(b, &st) != nil || st.V != 1 || st.Size <= 0 || fi.Size() != st.Size ||
		st.PieceSize < dlMinPiece || st.PieceSize > 1<<40 || st.PieceSize%65536 != 0 {
		return nil, nil
	}
	n := (st.Size + st.PieceSize - 1) / st.PieceSize
	if n > 5000 || int64(len(st.Have)) != n {
		return nil, nil
	}
	any := false
	for i := range st.Have {
		if st.Have[i] < 0 || st.Have[i] > min(st.PieceSize, st.Size-int64(i)*st.PieceSize) {
			st.Have[i] = 0
		}
		any = any || st.Have[i] > 0
	}
	if !any {
		return nil, nil
	}
	return &st, nil
}

// checkAnswer compares the server's answer with what is on the disk, before anything is changed there. It returns the
// progress to continue from (nil: start at the beginning), or why the download must stop.
func (t *dlTask) checkAnswer() (*dlState, error) {
	st, err := t.held()
	if err != nil {
		return nil, err
	}
	page := dlPage(t.info.Type) && !dlPage(t.spec.Type) && !dlPageName(t.spec.Path)
	if st == nil {
		parts := hlsHeld(hlsDir(t.spec.Path))
		if page {
			fi, e := os.Stat(dlPartPath(t.spec.Path))
			if t.spec.Type != "" || parts || (e == nil && fi.Size() > 0) {
				return nil, errDlExpired
			}
		}
		if parts { // it was a video stream
			return nil, errDlChanged
		}
		return nil, nil
	}
	if t.info.Size != st.Size || !t.info.Ranges {
		switch {
		case page:
			return nil, errDlExpired
		case t.info.Size >= 0 && t.info.Size != st.Size:
			return nil, errDlChanged
		}
		return nil, errDlNoRange
	}
	if dlSameETag(st.ETag, t.info.ETag) || ((st.ETag == "" || t.info.ETag == "") && st.LastMod != "" && st.LastMod == t.info.LastMod) {
		return st, nil
	}
	same, err := t.sameContent(st)
	if err != nil {
		return nil, err
	}
	if !same {
		return nil, errDlChanged
	}
	return st, nil
}

// sameContent fetches up to six short stretches of what is already on the disk again and compares them.
func (t *dlTask) sameContent(st *dlState) (bool, error) {
	f, err := os.Open(dlPartPath(t.spec.Path))
	if err != nil {
		return false, fmt.Errorf("could not read the progress of this download: %w", err)
	}
	defer f.Close()
	var have []int
	for i, h := range st.Have {
		if h > 0 {
			have = append(have, i)
		}
	}
	n := min(6, len(have))
	last := errors.New("no connection is available right now")
	for _, l := range t.usableLines() {
		r := &dlRun{line: l, client: dlLineClient(l, t.private)}
		same := true
		for k := 0; k < n && same; k++ {
			i := have[k*(len(have)-1)/max(n-1, 1)]
			end := int64(i)*st.PieceSize + st.Have[i]
			disk := make([]byte, min(32<<10, st.Have[i]))
			if _, err := f.ReadAt(disk, end-int64(len(disk))); err != nil {
				return false, fmt.Errorf("could not read the progress of this download: %w", err)
			}
			var web []byte
			if web, last = t.readRange(r, end-int64(len(disk)), len(disk)); last != nil {
				break
			}
			same = bytes.Equal(web, disk)
		}
		r.client.CloseIdleConnections()
		if last == nil {
			return same, nil
		}
		if t.ctx.Err() != nil {
			return false, t.ctx.Err()
		}
		if errors.Is(last, errDlChanged) || errors.Is(last, errDlNoRange) {
			break
		}
	}
	return false, last
}

func (t *dlTask) readRange(r *dlRun, from int64, n int) ([]byte, error) {
	ctx, cancel := context.WithTimeout(t.ctx, 30*time.Second)
	defer cancel()
	var body io.ReadCloser
	if dlIsFTP(t.info.FinalURL) {
		b, err := t.ftpOpenRange(ctx, r, from, int64(n))
		if err != nil {
			return nil, err
		}
		body = b
	} else {
		resp, err := t.ask(ctx, r.client, t.info.FinalURL, 206, func(req *http.Request) {
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", from, from+int64(n)-1))
		})
		if err != nil {
			return nil, err
		}
		body = resp.Body
		s, _, total, ok := dlParseRange(resp.Header.Get("Content-Range"))
		switch {
		case resp.StatusCode == 200:
			err = errDlNoRange
		case resp.StatusCode != 206:
			err = dlHTTPErr{Code: resp.StatusCode, Retry: dlRetryAfter(resp), Server: resp.Header.Get("Server")}
		case !ok || s != from:
			err = errors.New("the server answered with the wrong part of the file")
		case total > 0 && total != t.info.Size:
			err = errDlChanged
		}
		if err != nil {
			_ = body.Close()
			return nil, err
		}
	}
	defer body.Close()
	b := make([]byte, n)
	_, err := io.ReadFull(body, b)
	return b, err
}

// hlsHeld says whether finished parts of a stream are in dir.
func hlsHeld(dir string) bool { return len(hlsParts(dir)) > 0 }

func hlsParts(dir string) []int {
	var out []int
	ents, _ := os.ReadDir(dir)
	for _, e := range ents {
		var i int
		if fi, err := e.Info(); err != nil || !fi.Mode().IsRegular() || fi.Size() == 0 {
			continue
		}
		if _, err := fmt.Sscanf(e.Name(), "%d", &i); err == nil && i >= 0 && e.Name() == filepath.Base(hlsSegPath(dir, i)) {
			out = append(out, i)
		}
	}
	return out
}

// sameParts is sameContent for a stream whose playlist names other addresses than before (many sites put a new
// signature into them each time): up to three finished parts are fetched again and compared.
func (j *hlsJob) sameParts() (bool, error) {
	var have []int
	for _, i := range hlsParts(j.dir) {
		if i < len(j.md.segs) {
			have = append(have, i)
		}
	}
	if len(have) == 0 {
		return false, nil
	}
	dir := filepath.Join(j.dir, "check")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, fmt.Errorf("cannot write to the download folder: %v", err)
	}
	defer os.RemoveAll(dir)
	c := &hlsJob{t: j.t, md: j.md, base: j.base, dir: dir, have: make([]bool, len(j.md.segs)), tries: make([]int, len(j.md.segs)), keys: j.keys}
	n := min(3, len(have))
	last := errors.New("no connection is available right now")
	for _, l := range j.t.usableLines() {
		r := &dlRun{line: l, client: dlLineClient(l, j.t.private), ctx: j.t.ctx}
		same := true
		for k := 0; k < n && same; k++ {
			i := have[k*(len(have)-1)/max(n-1, 1)]
			if last = c.fetchSeg(r, i); last != nil {
				break
			}
			old, err := os.ReadFile(hlsSegPath(j.dir, i))
			if err != nil {
				return false, fmt.Errorf("could not read the progress of this download: %w", err)
			}
			now, err := os.ReadFile(hlsSegPath(dir, i))
			if err != nil {
				return false, fmt.Errorf("could not read the progress of this download: %w", err)
			}
			same = bytes.Equal(old, now)
		}
		r.client.CloseIdleConnections()
		if last == nil {
			return same, nil
		}
		if j.t.ctx.Err() != nil {
			return false, j.t.ctx.Err()
		}
	}
	return false, last
}

// ---- start over ----------------------------------------------------------------------------------------------------

// dropPartial deletes the unfinished files of a download (not a torrent). Call with the lock held.
func (e *dlEntry) dropPartial() {
	_ = os.Remove(dlStatePath(e.Path))
	_ = os.Remove(dlPartPath(e.Path))
	_ = os.RemoveAll(hlsDir(e.Path))
	_ = os.Remove(hlsStatePath(e.Path))
	_ = os.RemoveAll(hlsDir(e.Path + ".audio"))
	_ = os.Remove(hlsStatePath(e.Path + ".audio"))
	for _, x := range []string{".aac", ".m4a"} {
		_ = os.Remove(e.Path + ".audio" + x)
		_ = os.Remove(e.Path + ".audio" + x + ".part")
	}
}

// startOver throws away what an unfinished download has and begins again from the same link.
func (m *dlManager) startOver(id string) error {
	return m.edit(id, func(e *dlEntry) error {
		switch {
		case e.running:
			return errors.New("pause the download first, then start it over")
		case e.State == "done":
			return errors.New("this download is already finished")
		case e.Kind == "torrent":
			return errors.New("a torrent checks its files by itself: press Resume")
		}
		if e.Path != "" {
			e.dropPartial()
			for _, p := range []string{dlStatePath(e.Path), hlsStatePath(e.Path)} {
				if _, err := os.Stat(p); err == nil {
					return errors.New("the unfinished file is in use by another program: try again in a moment")
				}
			}
		}
		m.elog(e, "Started over")
		e.State, e.Err, e.Detail, e.Note, e.Mime = "queued", "", "", "", ""
		e.Done, e.Size, e.Retries, e.RetryAt, e.NoResume, e.Bytes = 0, 0, 0, 0, false, nil
		e.prog, e.mirrorTries = dlProgress{}, 0
		return nil
	})
}
