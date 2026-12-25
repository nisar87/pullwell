package dm

// IDM-style features around the download list: named queues with their own hours, folders by site and type,
// what to do when a file exists, links with a user name, mirrors, a changed link, a per-download log,
// link patterns, a page link grabber, export / import and a command to run after a download.

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---- queues ----------------------------------------------------------------------------------------------------------

// dlQueue is a named group of downloads with its own hours. A download with no queue belongs to the main queue,
// which follows the general settings.
type dlQueue struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	MaxActive int      `json:"maxActive"` // at the same time from this queue (0 = only the general limit)
	Window    dlWindow `json:"window"`    // run only between these hours
	Days      []int    `json:"days"`      // days it runs: 0 = Sunday ... 6 = Saturday (empty = every day)
	Paused    bool     `json:"paused"`
}

type dlSiteRule struct {
	Site string `json:"site"` // example.com also matches www.example.com
	Dir  string `json:"dir"`
}

type dlLogLine struct {
	T int64  `json:"t"`
	S string `json:"s"`
}

var dlCategories = []string{"Programs", "Archives", "Videos", "Music", "Documents", "Images", "Other"}

var dlDayNames = []string{"Sunday", "Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday"}

func (c *dlConfig) queue(id string) *dlQueue {
	if id == "" {
		return nil
	}
	for i := range c.Queues {
		if c.Queues[i].ID == id {
			return &c.Queues[i]
		}
	}
	return nil
}

// queueBlock says why the queue of e may not run right now ("" = it may). Call with m.mu held.
func (m *dlManager) queueBlock(e *dlEntry, now time.Time) string {
	q := m.cfg.queue(e.Queue)
	if q == nil {
		return ""
	}
	if q.Paused {
		return "Queue \"" + q.Name + "\" is paused"
	}
	if len(q.Days) > 0 {
		ok := false
		for _, d := range q.Days {
			if d == int(now.Weekday()) {
				ok = true
			}
		}
		if !ok {
			return "Queue \"" + q.Name + "\" does not run on " + dlDayNames[now.Weekday()]
		}
	}
	if q.Window.Enabled && !inWindow(now, q.Window.From, q.Window.To) {
		return "Waiting for the hours of queue \"" + q.Name + "\" (" + q.Window.From + " to " + q.Window.To + ")"
	}
	return ""
}

func dlFixQueues(in []dlQueue) []dlQueue {
	var out []dlQueue
	seen := map[string]bool{}
	for _, q := range in {
		q.Name = strings.TrimSpace(q.Name)
		if len(q.Name) > 40 {
			q.Name = q.Name[:40]
		}
		if q.Name == "" || len(out) >= 12 {
			continue
		}
		if q.ID == "" || seen[q.ID] || len(q.ID) > 24 {
			q.ID = "q" + randomHex(4)
		}
		seen[q.ID] = true
		if q.MaxActive < 0 || q.MaxActive > 10 {
			q.MaxActive = 0
		}
		if _, e := time.Parse("15:04", q.Window.From); e != nil {
			q.Window.Enabled, q.Window.From = false, "22:00"
		}
		if _, e := time.Parse("15:04", q.Window.To); e != nil {
			q.Window.Enabled, q.Window.To = false, "07:00"
		}
		var days []int
		have := map[int]bool{}
		for _, d := range q.Days {
			if d >= 0 && d <= 6 && !have[d] {
				have[d] = true
				days = append(days, d)
			}
		}
		sort.Ints(days)
		q.Days = days
		out = append(out, q)
	}
	return out
}

func dlFixRules(in []dlSiteRule) []dlSiteRule {
	var out []dlSiteRule
	for _, r := range in {
		s := strings.ToLower(strings.TrimSpace(r.Site))
		s = strings.TrimPrefix(strings.TrimPrefix(s, "https://"), "http://")
		s, _, _ = strings.Cut(s, "/")
		s = strings.TrimPrefix(s, "www.")
		if s == "" || strings.TrimSpace(r.Dir) == "" || len(out) >= 30 {
			continue
		}
		out = append(out, dlSiteRule{Site: s, Dir: strings.TrimSpace(r.Dir)})
	}
	return out
}

// dlRuleDir finds the folder for a site (the first matching rule), or "".
func (c *dlConfig) ruleDir(link string) string {
	u, err := url.Parse(link)
	if err != nil {
		return ""
	}
	h := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	for _, r := range c.SiteRules {
		if h == r.Site || strings.HasSuffix(h, "."+r.Site) {
			return r.Dir
		}
	}
	return ""
}

// ---- the log of one download -----------------------------------------------------------------------------------------

// elog adds a line to the log of one download. Call with m.mu held.
func (m *dlManager) elog(e *dlEntry, format string, a ...any) {
	e.Log = append(e.Log, dlLogLine{T: time.Now().Unix(), S: fmt.Sprintf(format, a...)})
	if len(e.Log) > 60 {
		e.Log = append([]dlLogLine{}, e.Log[len(e.Log)-60:]...)
	}
}

// ---- mirrors and a changed link ------------------------------------------------------------------------------------------

// rotateMirror switches to the next address of the same file. Call with m.mu held. It reports whether it did.
func (m *dlManager) rotateMirror(e *dlEntry) bool {
	if len(e.Mirrors) == 0 || e.mirrorTries >= 2*(len(e.Mirrors)+1) {
		return false
	}
	next := e.Mirrors[0]
	e.Mirrors = append(append([]string{}, e.Mirrors[1:]...), e.URL)
	m.elog(e, "Switching to the mirror %s", dlHostOf(next)) // the problem has its own line
	e.Header = dlBindLogin(e.URL, e.Header)                 // (saved by an older version) the login stays with the address it was given for
	e.URL = next
	m.followLogin(e) // each address has its own saved login
	e.mirrorTries++
	e.Retries, e.RetryAt, e.Err, e.Detail = 0, 0, "", ""
	e.State, e.Note = "queued", "Trying another address"
	return true
}

// dlShortAddr is an address as a message can show it: not too long, and without a password in it.
func dlShortAddr(s string) string {
	pre, rest, ok := strings.Cut(s, "://")
	if !ok {
		pre, rest = "", s
	} else {
		pre += "://"
	}
	end := strings.IndexAny(rest, "/?#")
	if end < 0 {
		end = len(rest)
	}
	if i := strings.LastIndexByte(rest[:end], '@'); i >= 0 {
		rest = rest[i+1:]
	}
	if r := []rune(pre + rest); len(r) > 120 {
		return string(r[:119]) + "…"
	}
	return pre + rest
}

func dlCleanMirrors(in []string, self string) ([]string, error) {
	var out []string
	seen := map[string]bool{self: true}
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		l, err := dlCleanFileURL(s)
		if err != nil {
			return nil, errors.New("This mirror address cannot be used: " + dlShortAddr(s))
		}
		l, _ = dlSplitAuth(l)
		if !seen[l] && len(out) < 8 {
			seen[l] = true
			out = append(out, l)
		}
	}
	return out, nil
}

func (m *dlManager) setMirrors(id string, urls []string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.find(id)
	if e == nil {
		return errors.New("Download not found.")
	}
	ms, err := dlCleanMirrors(urls, e.URL)
	if err != nil {
		return err
	}
	e.Mirrors = ms
	m.elog(e, "Mirrors: %d", len(ms))
	m.dirty = true
	return nil
}

// relink gives a download a new address (the old one expired) and keeps what was already downloaded.
func (m *dlManager) relink(id, link string, hdr map[string]string) error {
	l, err := dlCleanFileURL(link)
	if err != nil {
		return err
	}
	l, auth := dlSplitAuth(l)
	if auth != "" {
		h := map[string]string{}
		for k, v := range hdr {
			h[k] = v
		}
		h["Authorization"] = auth
		delete(h, authScopeKey)
		hdr = h
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.find(id)
	if e == nil {
		return errors.New("Download not found.")
	}
	if e.State == "done" {
		return errors.New("This download is already finished.")
	}
	if e.running {
		return errors.New("Pause the download first, then change its link.")
	}
	m.elog(e, "Link changed to %s", dlHostOf(l))
	m.scrub = true // the old link, and a login that does not go along, may be secret
	if hdr != nil {
		e.Header = dlBindLogin(l, dlCleanHeader(hdr))
	} else {
		e.Header = dlBindLogin(e.URL, e.Header) // the old cookies and login stay with the old address
	}
	e.URL = l
	if hdr != nil {
		e.SavedAuth = false
	}
	e.dropForeignLogins()
	e.useSavedLogin()
	e.freshTries()
	e.Err, e.Detail = "", ""
	if e.State == "error" {
		e.State = "queued"
	}
	m.dirty = true
	return nil
}

func (m *dlManager) edit(id string, f func(e *dlEntry) error) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.find(id)
	if e == nil {
		return errors.New("Download not found.")
	}
	if err := f(e); err != nil {
		return err
	}
	m.dirty = true
	return nil
}

func (m *dlManager) setQueue(id, queue string) error {
	return m.edit(id, func(e *dlEntry) error {
		if queue != "" && m.cfg.queue(queue) == nil {
			return errors.New("That queue does not exist.")
		}
		e.Queue = queue
		m.elog(e, "Moved to queue %q", queueName(&m.cfg, queue))
		return nil
	})
}

func queueName(c *dlConfig, id string) string {
	if q := c.queue(id); q != nil {
		return q.Name
	}
	return "Main queue"
}

func (m *dlManager) setConns(id string, n int) error {
	return m.edit(id, func(e *dlEntry) error {
		if n < 0 || n > 16 {
			return errors.New("1 to 16 connections per line (0 = automatic)")
		}
		e.Conns = n
		m.elog(e, "Connections: %d", n)
		if t, ok := e.task.(interface{ SetConns(n, auto int) }); ok { // running: it takes effect now
			t.SetConns(n, m.cfg.MaxPerLine)
		}
		return nil
	})
}

// basicAuth makes the header for a link that needs a user name and password.
func dlBasicAuth(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// ---- link patterns: https://site/img[001-120].jpg ----------------------------------------------------------------------

var dlPatRe = regexp.MustCompile(`\[([0-9]+)-([0-9]+)(?::([0-9]+))?\]|\[([a-zA-Z])-([a-zA-Z])\]`)

// dlExpand turns a link with [1-20], [001-120], [1-100:5] or [a-f] into the list of links (at most 500).
func dlExpand(link string) ([]string, error) {
	out := []string{link}
	for guard := 0; guard < 4; guard++ {
		var next []string
		changed := false
		for _, s := range out {
			loc := dlPatRe.FindStringSubmatchIndex(s)
			if loc == nil {
				next = append(next, s)
				continue
			}
			changed = true
			vals, err := dlPatValues(s, loc)
			if err != nil {
				return nil, err
			}
			for _, v := range vals {
				next = append(next, s[:loc[0]]+v+s[loc[1]:])
				if len(next) > 500 {
					return nil, errors.New("The pattern makes more than 500 links.")
				}
			}
		}
		out = next
		if !changed {
			break
		}
	}
	return out, nil
}

func dlPatValues(s string, loc []int) ([]string, error) {
	g := func(i int) string {
		if loc[2*i] < 0 {
			return ""
		}
		return s[loc[2*i]:loc[2*i+1]]
	}
	var vals []string
	if g(4) != "" { // letters
		a, b := g(4)[0], g(5)[0]
		if a > b {
			a, b = b, a
		}
		for c := a; c <= b; c++ {
			vals = append(vals, string(rune(c)))
		}
		return vals, nil
	}
	bad := errors.New("The pattern " + s[loc[0]:loc[1]] + " is not valid (or makes more than 500 links).")
	lo, e1 := strconv.ParseInt(g(1), 10, 64)
	hi, e2 := strconv.ParseInt(g(2), 10, 64)
	step := int64(1)
	var e3 error
	if g(3) != "" {
		step, e3 = strconv.ParseInt(g(3), 10, 64)
	}
	// numbers too big to parse are refused (they used to become the largest number, and counting up from there wrapped around forever)
	if e1 != nil || e2 != nil || e3 != nil || step < 1 || hi < lo || (hi-lo)/step >= 500 {
		return nil, bad
	}
	width := 0
	if len(g(1)) > 1 && g(1)[0] == '0' {
		width = len(g(1))
	}
	n := (hi - lo) / step // at most 499: counting by number of steps cannot overflow
	for i := int64(0); i <= n; i++ {
		vals = append(vals, fmt.Sprintf("%0*d", width, lo+i*step))
	}
	return vals, nil
}

// ---- export and import -----------------------------------------------------------------------------------------------

type dlExportItem struct {
	URL      string   `json:"url"`
	Name     string   `json:"name,omitempty"`
	Dir      string   `json:"dir,omitempty"`
	Queue    string   `json:"queue,omitempty"`
	Mirrors  []string `json:"mirrors,omitempty"`
	Hash     string   `json:"hash,omitempty"`
	Finished bool     `json:"finished,omitempty"`
	At       int64    `json:"finishedAt,omitempty"`
	Size     int64    `json:"size,omitempty"` // of a finished file
}

type dlExportFile struct {
	App     string         `json:"app"`
	Version int            `json:"version"`
	Queues  []dlQueue      `json:"queues,omitempty"`
	Items   []dlExportItem `json:"items"`
}

// exportList is the whole list as a file the person can keep or move to another PC (no passwords or cookies).
func (m *dlManager) exportList() dlExportFile {
	m.mu.Lock()
	defer m.mu.Unlock()
	f := dlExportFile{App: strings.ToLower(hName()) + "-downloads", Version: 1, Queues: append([]dlQueue{}, m.cfg.Queues...)}
	for _, e := range m.items {
		it := dlExportItem{URL: e.URL, Name: e.Name, Queue: e.Queue, Mirrors: e.Mirrors, Hash: e.Hash, Finished: e.State == "done"}
		if e.Dir != "" {
			it.Dir = e.Dir
		}
		if it.Finished {
			it.At, it.Size = e.Finished, max(e.Size, 0)
		}
		f.Items = append(f.Items, it)
	}
	return f
}

// parseImport reads either the export file or a plain list of links (one per line; lines starting with # are skipped).
func dlParseImport(text string) ([]dlExportItem, []dlQueue, error) {
	text = strings.TrimSpace(strings.TrimPrefix(text, "\xef\xbb\xbf"))
	if text == "" {
		return nil, nil, errors.New("The file is empty.")
	}
	if strings.HasPrefix(text, "{") {
		var f dlExportFile
		// also "netmerge-downloads": lists saved by NetMerge, so a list can be moved over from there
		if err := json.Unmarshal([]byte(text), &f); err != nil || (f.App != strings.ToLower(hName())+"-downloads" && f.App != "netmerge-downloads") {
			return nil, nil, errors.New("That is not a download list.")
		}
		return f.Items, f.Queues, nil
	}
	var items []dlExportItem
	for _, ln := range strings.Split(text, "\n") {
		ln = strings.TrimSpace(ln)
		if ln == "" || strings.HasPrefix(ln, "#") {
			continue
		}
		if l := strings.ToLower(ln); strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "ftp://") || strings.HasPrefix(l, "magnet:?") {
			items = append(items, dlExportItem{URL: ln})
		}
	}
	if len(items) == 0 {
		return nil, nil, errors.New("No links found in that file.")
	}
	return items, nil, nil
}

// ---- the page link grabber -------------------------------------------------------------------------------------------

type dlGrabbed struct {
	URL  string `json:"url"`
	Name string `json:"name"`
	Ext  string `json:"ext"`
}

var dlLinkRe = regexp.MustCompile(`(?is)<(?:a|source|img|video|audio|link|embed)\b[^>]*?\b(?:href|src)\s*=\s*(?:"([^"]*)"|'([^']*)'|([^\s>]+))`)

var dlNotFiles = map[string]bool{"": true, "html": true, "htm": true, "php": true, "asp": true, "aspx": true, "jsp": true, "css": true, "js": true, "json": true, "xml": true, "ico": true, "map": true}

// dlGrabLinks finds the links on a page. types are extensions without a dot ("zip", "mp4"); empty means every link
// that looks like a file.
func dlGrabLinks(base string, body []byte, types []string) []dlGrabbed {
	bu, err := url.Parse(base)
	if err != nil {
		return nil
	}
	want := map[string]bool{}
	for _, t := range types {
		t = strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "."))
		if t != "" {
			want[t] = true
		}
	}
	seen := map[string]bool{}
	var out []dlGrabbed
	for _, m := range dlLinkRe.FindAllStringSubmatch(string(body), -1) {
		raw := strings.TrimSpace(m[1] + m[2] + m[3])
		if raw == "" || strings.HasPrefix(raw, "#") || strings.HasPrefix(strings.ToLower(raw), "javascript:") || strings.HasPrefix(strings.ToLower(raw), "mailto:") || strings.HasPrefix(raw, "data:") {
			continue
		}
		raw = strings.ReplaceAll(raw, "&amp;", "&")
		if strings.HasPrefix(strings.ToLower(raw), "magnet:?") {
			if len(want) > 0 && !want["magnet"] {
				continue
			}
			if seen[raw] || len(raw) > 4000 {
				continue
			}
			seen[raw] = true
			name := "magnet link"
			if mu, err := url.Parse(raw); err == nil && mu.Query().Get("dn") != "" {
				name = mu.Query().Get("dn")
			}
			out = append(out, dlGrabbed{URL: raw, Name: name, Ext: "magnet"})
			continue
		}
		u, err := bu.Parse(raw)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			continue
		}
		u.Fragment = ""
		name := path.Base(u.Path)
		ext := strings.ToLower(strings.TrimPrefix(path.Ext(name), "."))
		if len(want) > 0 {
			if !want[ext] {
				continue
			}
		} else if dlNotFiles[ext] || (len(ext) > 6 && ext != "torrent") {
			continue
		}
		l := u.String()
		if seen[l] {
			continue
		}
		seen[l] = true
		if name == "" || name == "/" || name == "." {
			name = u.Hostname()
		}
		out = append(out, dlGrabbed{URL: l, Name: name, Ext: ext})
		if len(out) >= 500 {
			break
		}
	}
	return out
}

func (m *dlManager) grab(page string, types []string) (map[string]any, error) {
	link, err := dlCleanURL(page)
	if err != nil {
		return nil, err
	}
	lines := m.lines()
	if len(lines) == 0 {
		return nil, errors.New("No internet connection found.")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 25*time.Second)
	defer cancel()
	req, err := dlRequest(ctx, link, nil)
	if err != nil {
		return nil, err
	}
	resp, err := dlLineClient(lines[0], true).Do(req)
	if err != nil {
		msg, _ := dlFriendly(err)
		return nil, errors.New(msg)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, dlHTTPErr{Code: resp.StatusCode}
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, 3<<20))
	if err != nil {
		return nil, err
	}
	final := link
	if resp.Request != nil && resp.Request.URL != nil {
		final = resp.Request.URL.String()
	}
	list := dlGrabLinks(final, b, types)
	return map[string]any{"links": list, "page": final}, nil
}

// ---- run a command after a download ------------------------------------------------------------------------------------

// dlSplitCommand splits "tool.exe --scan "%f"" into words (double quotes group words); %f becomes the file.
func dlSplitCommand(cmd, file string) []string {
	var out []string
	var cur strings.Builder
	in, has := false, false
	for _, r := range cmd {
		switch {
		case r == '"':
			in, has = !in, true
		case (r == ' ' || r == '\t') && !in:
			if has || cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
				has = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if has || cur.Len() > 0 {
		out = append(out, cur.String())
	}
	for i := range out {
		out[i] = strings.ReplaceAll(out[i], "%f", file)
	}
	return out
}

func (m *dlManager) runAfter(e *dlEntry, cmd string) {
	if cmd == "" || H.Run == nil || e.Path == "" {
		return
	}
	args := dlSplitCommand(cmd, e.Path)
	if len(args) == 0 {
		return
	}
	id := e.ID
	goSafe("after", func() {
		err := H.Run(args)
		m.mu.Lock()
		defer m.mu.Unlock()
		if x := m.find(id); x != nil {
			if err != nil {
				m.elog(x, "The command after the download failed: %v", err)
			} else {
				m.elog(x, "The command after the download ran")
			}
			m.dirty = true
		}
	})
}

// dlPieceMap sums the progress of the pieces into at most n cells (0..100 each) for the segment bar.
func dlPieceMap(ps []*dlPiece, n int) []int {
	if len(ps) == 0 {
		return nil
	}
	if n > len(ps) {
		n = len(ps)
	}
	out := make([]int, n)
	for i := 0; i < n; i++ {
		a, b := i*len(ps)/n, (i+1)*len(ps)/n
		var have, size int64
		for _, p := range ps[a:b] {
			have += p.have
			size += p.size()
		}
		if size > 0 {
			out[i] = int(have * 100 / size)
		}
	}
	return out
}

var _ = os.Stat
var _ = filepath.Join

// importItems adds the entries of an export file (queues are created when missing, by name).
func (m *dlManager) importItems(items []dlExportItem, queues []dlQueue) (map[string]any, error) {
	if len(items) > 2000 {
		return nil, errors.New("Too many entries in that file (2000 at most).")
	}
	qmap := map[string]string{} // id in the file -> id here
	m.mu.Lock()
	for _, q := range queues {
		have := ""
		for _, x := range m.cfg.Queues {
			if strings.EqualFold(x.Name, q.Name) {
				have = x.ID
			}
		}
		if have == "" && len(m.cfg.Queues) < 12 {
			nq := dlFixQueues([]dlQueue{{Name: q.Name, MaxActive: q.MaxActive, Window: q.Window, Days: q.Days}})
			if len(nq) == 1 {
				m.cfg.Queues = append(m.cfg.Queues, nq[0])
				have = nq[0].ID
			}
		}
		qmap[q.ID] = have
	}
	m.dirty = true
	m.mu.Unlock()
	added, skipped := 0, 0
	for _, it := range items {
		a := dlAdd{URL: it.URL, Name: it.Name, Mirrors: it.Mirrors, Hash: it.Hash, Queue: qmap[it.Queue]}
		if it.Dir != "" {
			a.Dir = it.Dir
		}
		if it.Finished { // it stays a finished one: nothing is fetched
			f := false
			a.Start = &f
		}
		n, err := m.add(a)
		if err != nil {
			skipped++
			continue
		}
		if it.Finished {
			m.setFinished(n.ID, it)
		}
		added++
	}
	if added == 0 && skipped == 0 {
		return nil, errors.New("There are no downloads in that file.")
	}
	return map[string]any{"imported": added, "skipped": skipped, "items": m.views(), "config": m.config()}, nil
}

// setFinished makes a download that was just added from a list a finished one. The file is linked to it only when a file
// with that name and size is in the folder: "Delete file" must never touch another one.
func (m *dlManager) setFinished(id string, it dlExportItem) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e := m.find(id)
	if e == nil {
		return
	}
	e.State, e.Header, e.Finished = "done", nil, e.Added
	if it.At > 0 && it.At <= e.Added {
		e.Finished = it.At
	}
	if it.Size > 0 {
		e.Size, e.Done = it.Size, it.Size
	}
	p := filepath.Join(m.dirOf(e, e.Name), e.Name)
	fi, err := os.Stat(p)
	switch {
	case os.IsNotExist(err):
		e.Note = "The file is not in the download folder"
	case err == nil && fi.Mode().IsRegular() && it.Size > 0 && fi.Size() == it.Size && e.Kind != "torrent":
		e.Path = p
	}
	m.dirty = true
}

// startQueue sets every paused or waiting download of a queue running ("" = the main queue).
func (m *dlManager) startQueue(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.items {
		if e.Queue == id && (e.State == "paused" || e.State == "error") && !e.running {
			e.State, e.Err = "queued", ""
			e.freshTries()
			m.followLogin(e)
		}
	}
	m.dirty = true
}

// rename gives a download another file name: a finished file is renamed on disk (in its folder); one that has not
// started yet simply gets the name. A download in progress keeps its name until it is finished.
func (m *dlManager) rename(id, name string) error {
	clean := dlSafeName(strings.TrimSpace(name))
	if clean == "" || clean == "download" && strings.TrimSpace(name) != "download" {
		return errors.New("That is not a usable file name.")
	}
	return m.edit(id, func(e *dlEntry) error {
		if e.Kind == "torrent" {
			return errors.New("A torrent keeps the names inside it.")
		}
		if clean == e.Name {
			return nil
		}
		switch {
		case e.State == "done":
			if e.Path == "" {
				return errors.New("The file's place is not known.")
			}
			to := filepath.Join(filepath.Dir(e.Path), clean)
			if _, err := os.Lstat(to); err == nil {
				return fmt.Errorf("There is already a file called %q in that folder.", clean)
			}
			if err := os.Rename(e.Path, to); err != nil {
				if os.IsNotExist(err) {
					return errors.New("The file is not there any more (moved or deleted).")
				}
				return fmt.Errorf("Could not rename the file: %v", err)
			}
			m.elog(e, "Renamed to %s", clean)
			e.Path = to
		case e.running || e.Path != "":
			return errors.New("The download has started; rename it when it is finished.")
		default:
			m.elog(e, "Name set to %s", clean)
		}
		e.Name, e.Named = clean, true
		e.Category = e.cat(clean)
		return nil
	})
}

// openWhenDone opens a finished file the person asked to open. A program or script is not started by itself (it is
// only shown in its folder), and a file with a checksum is opened only when the checksum matched.
func (m *dlManager) openWhenDone(id string, hashed bool) {
	for i := 0; hashed && i < 600; i++ { // wait for the checksum (big files take a while)
		m.mu.Lock()
		e := m.find(id)
		v := ""
		if e != nil {
			v = e.Verify
		}
		m.mu.Unlock()
		if v != "checking" {
			if v != "ok" {
				return
			}
			break
		}
		time.Sleep(time.Second)
	}
	m.mu.Lock()
	e := m.find(id)
	path := ""
	if e != nil {
		path = e.Path
	}
	m.mu.Unlock()
	if path == "" {
		return
	}
	_ = m.openItem(id, dlRunsAsProgram(path))
}

// dlRunsAsProgram: file types Windows runs (or installs) when opened.
func dlRunsAsProgram(p string) bool {
	switch strings.ToLower(filepath.Ext(p)) {
	case ".exe", ".msi", ".msix", ".appx", ".bat", ".cmd", ".com", ".scr", ".ps1", ".vbs", ".js", ".jse", ".wsf", ".hta", ".lnk", ".reg", ".jar", ".cpl", ".pif":
		return true
	}
	return false
}

// checkFile compares a finished file with a checksum the person gives afterwards ("sha256:…" or bare hex).
func (m *dlManager) checkFile(id, want string) error {
	h, err := dlCleanHash(want)
	if err != nil || h == "" {
		return errors.New("Paste an MD5, SHA-1, SHA-256 or SHA-512 checksum.")
	}
	m.mu.Lock()
	e := m.find(id)
	if e == nil || e.State != "done" || e.Path == "" {
		m.mu.Unlock()
		return errors.New("Only a finished download can be checked.")
	}
	e.Hash, e.Verify = h, "checking"
	path := e.Path
	m.dirty = true
	m.mu.Unlock()
	goSafe("verify", func() { m.verify(id, path, h) })
	return nil
}

// moveTo moves a finished file into another folder (made if needed), keeping its name, or adding a number when
// that name is taken there.
func (m *dlManager) moveTo(id, dir string) error {
	dir = strings.TrimSpace(dir)
	if dir == "" || !filepath.IsAbs(dir) {
		return errors.New(`Type the full path of a folder, for example D:\Setup`)
	}
	m.mu.Lock()
	e := m.find(id)
	if e == nil || e.State != "done" || e.Path == "" || e.Kind == "torrent" {
		m.mu.Unlock()
		return errors.New("Only a finished file can be moved.")
	}
	from := e.Path
	m.mu.Unlock()
	if filepath.Clean(filepath.Dir(from)) == filepath.Clean(dir) {
		return nil
	}
	if _, err := os.Stat(from); err != nil {
		return errors.New("The file is not there any more (moved or deleted).")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("Could not make that folder: %v", err)
	}
	to := dlUniquePath(dir, filepath.Base(from), func(p string) bool { _, err := os.Lstat(p); return err == nil })
	if err := os.Rename(from, to); err != nil {
		// another drive: copy, then remove the original
		if cerr := dlCopyFile(from, to); cerr != nil {
			_ = os.Remove(to)
			return fmt.Errorf("Could not move the file: %v", cerr)
		}
		_ = os.Remove(from)
	}
	m.mu.Lock()
	if e := m.find(id); e != nil {
		e.Path, e.Name = to, filepath.Base(to)
		m.elog(e, "Moved to %s", dir)
		m.dirty = true
	}
	m.mu.Unlock()
	return nil
}

var dlRename = os.Rename // replaced in tests: a rename to another drive fails

var errDlMoving = errors.New("This download is being moved to another folder, try again in a moment.")

// setDir gives an unfinished download another folder. What was already downloaded moves along, so it continues from
// there; restarts says that it was not found (a removed drive, a deleted folder), so the download starts over.
func (m *dlManager) setDir(id, dir string) (restarts bool, err error) {
	if dir, err = dlCleanDir(dir); err != nil {
		return false, err
	}
	find := func() (*dlEntry, error) {
		e := m.find(id)
		switch {
		case e == nil:
			return nil, errors.New("Download not found.")
		case e.State == "done":
			return nil, errors.New("This download is already finished.")
		case e.running:
			return nil, errors.New("Pause the download first, then change its folder.")
		case e.moving:
			return nil, errDlMoving
		case e.Path != "":
			side := dlUnfinishedFiles(e.Path)
			if e.Kind == "torrent" {
				side = []string{e.Path}
			}
			for _, p := range side { // copying a folder into itself would never end
				if dlInside(dir, p) {
					return nil, errors.New("This folder is inside the download's own folder. Choose another folder.")
				}
			}
		}
		return e, nil
	}
	m.mu.Lock()
	_, err = find()
	m.mu.Unlock()
	if err != nil {
		return false, err
	}
	if err := dlTryDir(dir); err != nil { // without the lock: a network folder can take a while to answer
		return false, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	e, err := find()
	if err != nil {
		return false, err
	}
	if e.Path != "" && filepath.Dir(e.Path) != dir {
		exists := func(p string) bool { _, err := os.Lstat(p); return err == nil }
		side, data := dlUnfinishedFiles(e.Path), exists(dlPartPath(e.Path)) || exists(hlsDir(e.Path))
		if e.Kind == "torrent" {
			side, data = []string{e.Path, btStatePath(e.Path)}, exists(e.Path)
		}
		var have []string
		for _, p := range side {
			if exists(p) {
				have = append(have, p)
			}
		}
		if !data {
			restarts = e.Done > 0
			for _, p := range have { // notes about a part that is gone
				_ = os.RemoveAll(p)
			}
			e.Path, e.Done, e.Mark, e.prog = "", 0, 0, dlProgress{} // the place and the name are chosen again when it starts
		} else {
			to := dlUniquePath(dir, filepath.Base(e.Path), m.pathTaken(e))
			if err := m.moveUnfinished(e, have, to); err != nil {
				return false, err
			}
			e.Path, e.Name = to, filepath.Base(to)
		}
	}
	e.Dir = dir
	m.elog(e, "Folder changed to %s", dir)
	if restarts {
		m.elog(e, "The part already downloaded was not found, so it starts from the beginning")
	}
	e.freshTries()
	e.Err, e.Detail = "", ""
	if e.State == "error" {
		e.State = "queued"
		m.followLogin(e)
	}
	m.dirty = true
	return restarts, nil
}

// dlInside says whether dir is the folder p or somewhere inside it, also through links and other spellings.
func dlInside(dir, p string) bool {
	want, err := os.Stat(p)
	for d := filepath.Clean(dir); ; d = filepath.Dir(d) {
		if d == filepath.Clean(p) {
			return true
		}
		if fi, e := os.Stat(d); err == nil && e == nil && os.SameFile(fi, want) {
			return true
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	// a link further up: compare the real place of the nearest folder that is there
	real, e1 := filepath.EvalSymlinks(p)
	for d := filepath.Clean(dir); e1 == nil && filepath.Dir(d) != d; d = filepath.Dir(d) {
		if r, e2 := filepath.EvalSymlinks(d); e2 == nil {
			rel, e3 := filepath.Rel(real, r)
			return e3 == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
		}
	}
	return false
}

// dlTryDir makes a folder when needed and checks that a file can be written there.
func dlTryDir(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return fmt.Errorf("Cannot create that folder: %v", err)
	}
	f, err := os.CreateTemp(dir, ".nm-test-*")
	if err != nil {
		return fmt.Errorf("%s cannot write into that folder: %v", hName(), err)
	}
	f.Close()
	return os.Remove(f.Name())
}

// moveUnfinished moves the files of an unfinished download (all named after e.Path) so they are named after to: all of
// them, or none. It is called with the lock held, and lets go of it while it copies to another drive.
func (m *dlManager) moveUnfinished(e *dlEntry, files []string, to string) error {
	target := func(p string) string { return to + strings.TrimPrefix(p, e.Path) }
	for i, p := range files {
		if dlRename(p, target(p)) == nil {
			continue
		}
		for _, q := range files[:i] {
			_ = dlRename(target(q), q)
		}
		// another drive: copy everything, then remove the originals
		e.moving = true
		m.mu.Unlock()
		var err error
		for _, q := range files {
			if err = dlCopyTree(q, target(q)); err != nil {
				break
			}
		}
		for _, q := range files {
			if err != nil {
				q = target(q)
			}
			_ = os.RemoveAll(q)
		}
		m.mu.Lock()
		e.moving = false
		if err != nil {
			return fmt.Errorf("Could not move the part already downloaded: %v", err)
		}
		return nil
	}
	return nil
}

// dlCopyTree copies a file, or a folder with everything in it, and keeps the times (a torrent uses them to tell which
// files changed).
func dlCopyTree(from, to string) error {
	return filepath.Walk(from, func(p string, fi os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		q := to + strings.TrimPrefix(p, from)
		if fi.IsDir() {
			return os.MkdirAll(q, 0o755)
		}
		if err := dlCopyFile(p, q); err != nil {
			return err
		}
		return os.Chtimes(q, fi.ModTime(), fi.ModTime())
	})
}

func dlCopyFile(from, to string) error {
	in, err := os.Open(from)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(to, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
