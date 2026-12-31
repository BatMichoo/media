package handlers

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BatMichoo/media/internal/downloads"
	"github.com/BatMichoo/media/internal/jellyfin"
	"github.com/BatMichoo/media/internal/model"
	"github.com/BatMichoo/media/internal/watching"
	"github.com/PuerkitoBio/goquery"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

type fakeCatalog struct {
	ready    bool
	fail     bool
	counts   map[string]int           // kind -> library count
	byPath   map[string]jellyfin.Item // library path (relative) -> item
	added    []string                 // paths Jellyfin was told about
	countN   int                      // Count calls
	latest   map[string][]jellyfin.Item
	items    map[string]jellyfin.Item
	seasons  map[string][]jellyfin.Item
	episodes map[string][]jellyfin.Item
	parts    map[string][]jellyfin.Item
	extras   map[string][]jellyfin.Item
	started  chan string // when set, each Latest call says its kind here
}

func newCatalog() *fakeCatalog {
	return &fakeCatalog{ready: true, latest: map[string][]jellyfin.Item{}, items: map[string]jellyfin.Item{},
		seasons: map[string][]jellyfin.Item{}, episodes: map[string][]jellyfin.Item{},
		parts: map[string][]jellyfin.Item{}, extras: map[string][]jellyfin.Item{}}
}

var errDown = errors.New("jellyfin down")

func (c *fakeCatalog) Ready() bool { return c.ready }
func (c *fakeCatalog) MediaAdded(_ context.Context, paths []string) error {
	c.added = append(c.added, paths...)
	return nil
}
func (c *fakeCatalog) FindByPath(_ context.Context, path string) (jellyfin.Item, error) {
	for rel, it := range c.byPath {
		if strings.HasSuffix(path, "/"+rel) {
			return it, nil
		}
	}
	return jellyfin.Item{}, jellyfin.ErrNotFound
}
func (c *fakeCatalog) Count(_ context.Context, kind string) (int, error) {
	c.countN++
	if c.fail {
		return 0, errors.New("jellyfin down")
	}
	return c.counts[kind], nil
}
func (c *fakeCatalog) Latest(_ context.Context, kind string, limit int) ([]jellyfin.Item, error) {
	if c.started != nil {
		c.started <- kind
	}
	if c.fail {
		return nil, errDown
	}
	l := c.latest[kind]
	if limit > 0 && len(l) > limit {
		l = l[:limit]
	}
	return l, nil
}
func (c *fakeCatalog) Item(_ context.Context, id string) (jellyfin.Item, error) {
	if c.fail {
		return jellyfin.Item{}, errDown
	}
	it, ok := c.items[id]
	if !ok {
		return it, fmt.Errorf("%s: %w", id, jellyfin.ErrNotFound)
	}
	return it, nil
}
func (c *fakeCatalog) Seasons(_ context.Context, id string) ([]jellyfin.Item, error) {
	return c.seasons[id], nil
}
func (c *fakeCatalog) Episodes(_ context.Context, id string) ([]jellyfin.Item, error) {
	return c.episodes[id], nil
}
func (c *fakeCatalog) Parts(_ context.Context, id string) ([]jellyfin.Item, error) {
	if p, ok := c.parts[id]; ok {
		return p, nil
	}
	it, err := c.Item(context.Background(), id)
	return []jellyfin.Item{it}, err
}
func (c *fakeCatalog) Extras(_ context.Context, id string) ([]jellyfin.Item, error) {
	return c.extras[id], nil
}

type removeCall struct {
	hash        string
	deleteFiles bool
}

type fakeDownloads struct {
	list      []downloads.Download
	listErr   error
	added     []downloads.AddInput
	addErr    error
	addErrFor map[string]error // by the .torrent file's bytes
	removed   []removeCall
	owners    map[string][2]int // folder: mine, others
	ownersErr error
	deleted   []string // folders DeleteOwn was asked of
	edited    []string
	editErr   error
	addedUser model.User
	paused    []string // "pause h" or "resume h", in order
	libSubs   []libSubCall
	libSubErr error
	// Watching while downloading.
	watchPaths []string
	progress   downloads.FileProgress
	owner      map[string]string // library path -> download still downloading
}

func (f *fakeDownloads) WatchNow(_ context.Context, hash string) ([]string, error) {
	if err := f.pauseCall("watch", hash); err != nil {
		return nil, err
	}
	return f.watchPaths, nil
}
func (f *fakeDownloads) FileProgress(_ context.Context, hash, path string) (downloads.FileProgress, error) {
	if err := f.pauseCall("file", hash); err != nil {
		return downloads.FileProgress{}, err
	}
	return f.progress, nil
}
func (f *fakeDownloads) DownloadingAt(_ context.Context, path string) (string, bool) {
	h, ok := f.owner[path]
	return h, ok
}

type libSubCall struct {
	Video, Kind string
	Uploads     []downloads.Upload
}

func (f *fakeDownloads) LibrarySubtitle(_ context.Context, video string, kind model.Kind, ups []downloads.Upload) error {
	if f.libSubErr != nil {
		return f.libSubErr
	}
	f.libSubs = append(f.libSubs, libSubCall{video, string(kind), ups})
	return nil
}

func (f *fakeDownloads) Pause(_ context.Context, hash string) error {
	return f.pauseCall("pause", hash)
}
func (f *fakeDownloads) Resume(_ context.Context, hash string) error {
	return f.pauseCall("resume", hash)
}
func (f *fakeDownloads) StartNow(_ context.Context, hash string) error {
	return f.pauseCall("start-now", hash)
}
func (f *fakeDownloads) AnyOrder(_ context.Context, hash string) error {
	return f.pauseCall("any-order", hash)
}
func (f *fakeDownloads) InOrder(_ context.Context, hash string) error {
	return f.pauseCall("in-order", hash)
}
func (f *fakeDownloads) Seed(_ context.Context, hash string, limit time.Duration) error {
	return f.pauseCall("seed "+limit.String(), hash)
}
func (f *fakeDownloads) pauseCall(what, hash string) error {
	for _, d := range f.list {
		if d.Hash == hash {
			f.paused = append(f.paused, what+" "+hash)
			return nil
		}
	}
	return downloads.ErrNotFound
}

func (f *fakeDownloads) Add(_ context.Context, u model.User, in downloads.AddInput) (downloads.Download, bool, error) {
	if f.addErr != nil {
		return downloads.Download{}, false, f.addErr
	}
	if err := f.addErrFor[string(in.File)]; err != nil {
		return downloads.Download{}, false, err
	}
	f.added = append(f.added, in)
	f.addedUser = u
	return downloads.Download{Hash: "h1", Title: in.Title}, false, nil
}
func (f *fakeDownloads) List(context.Context) ([]downloads.Download, error) { return f.list, f.listErr }
func (f *fakeDownloads) Get(_ context.Context, hash string) (downloads.Download, error) {
	for _, d := range f.list {
		if d.Hash == hash {
			return d, nil
		}
	}
	return downloads.Download{}, downloads.ErrNotFound
}
func (f *fakeDownloads) Remove(_ context.Context, hash string, del bool) error {
	f.removed = append(f.removed, removeCall{hash, del})
	return nil
}
func (f *fakeDownloads) Owners(_ context.Context, folder string, _ model.User) (int, int, error) {
	o := f.owners[folder]
	return o[0], o[1], f.ownersErr
}
func (f *fakeDownloads) DeleteOwn(_ context.Context, folder string, _ model.User) (int, int, error) {
	f.deleted = append(f.deleted, folder)
	o := f.owners[folder]
	return o[0], o[1], nil
}
func (f *fakeDownloads) Edit(_ context.Context, hash string, kind model.Kind, title string, year int) error {
	if f.editErr != nil {
		return f.editErr
	}
	f.edited = append(f.edited, fmt.Sprintf("%s %s %s %d", hash, kind, title, year))
	return nil
}

type fakeWatching struct {
	cont    []watching.Entry
	prog    map[string]watching.Progress
	saved   []watching.SaveInput
	reset   []string // items whose progress was reset
	prefs   watching.Prefs
	setSub  *string
	setAud  *string
	setSize *int
	// waitFor, when set, holds Continue until this many messages arrive
	// (or a second passes, and then it fails).
	waitFor chan string
	waitN   int
}

func (f *fakeWatching) Continue(context.Context, string, int) ([]watching.Entry, error) {
	for i := 0; i < f.waitN; i++ {
		select {
		case <-f.waitFor:
		case <-time.After(time.Second):
			return nil, errors.New("rows not asked for at once")
		}
	}
	return f.cont, nil
}
func (f *fakeWatching) Get(_ context.Context, _ string, id string) (watching.Progress, bool, error) {
	p, ok := f.prog[id]
	return p, ok, nil
}
func (f *fakeWatching) Many(_ context.Context, _ string, ids []string) (map[string]watching.Progress, error) {
	out := map[string]watching.Progress{}
	for _, id := range ids {
		if p, ok := f.prog[id]; ok {
			out[id] = p
		}
	}
	return out, nil
}
func (f *fakeWatching) Reset(_ context.Context, _ string, itemID string) error {
	f.reset = append(f.reset, itemID)
	return nil
}
func (f *fakeWatching) Save(_ context.Context, _ string, in watching.SaveInput) (watching.Progress, error) {
	f.saved = append(f.saved, in)
	return watching.Progress{}, nil
}
func (f *fakeWatching) Prefs(context.Context, string) (watching.Prefs, error) { return f.prefs, nil }
func (f *fakeWatching) SetPrefs(_ context.Context, _ string, sub, aud *string, size *int) error {
	f.setSub, f.setAud, f.setSize = sub, aud, size
	return nil
}

type app struct {
	cat  *fakeCatalog
	dl   *fakeDownloads
	w    *fakeWatching
	play *fakePlayer
	lib  *fakeLibrary
	link error
	r    *gin.Engine
}

func newApp(t *testing.T) *app {
	t.Helper()
	a := &app{cat: newCatalog(), dl: &fakeDownloads{}, w: &fakeWatching{prog: map[string]watching.Progress{}}, play: &fakePlayer{}, lib: &fakeLibrary{}}
	r, err := NewWebRouter(Deps{
		DB: pinger{}, Catalog: a.cat, Downloads: a.dl, Watching: a.w, Player: a.play, Library: a.lib, DataDir: "/data",
		Upstream:  &fakeUpstream{reply: func(string) *http.Response { return resp(200, nil, "") }},
		LanDomain: "homeserver.lan", AuthURL: "https://auth.homeserver.lan", HomeServerURL: "https://homeserver.lan/",
		LinkProblem: func() error { return a.link },
	})
	require.NoError(t, err)
	a.r = r
	return a
}

const origin = "https://media.homeserver.lan"

func (a *app) get(t *testing.T, url string, headers ...string) (*httptest.ResponseRecorder, *goquery.Document) {
	t.Helper()
	req := httptest.NewRequest("GET", url, nil)
	req.Header.Set("X-User-Id", testUser)
	req.Header.Set("X-User-Name", "Alice")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	a.r.ServeHTTP(w, req)
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(w.Body.String()))
	require.NoError(t, err)
	return w, doc
}

func (a *app) post(t *testing.T, url string, form url.Values, headers ...string) (*httptest.ResponseRecorder, *goquery.Document) {
	t.Helper()
	req := httptest.NewRequest("POST", url, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("X-User-Id", testUser)
	req.Header.Set("Origin", origin)
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	a.r.ServeHTTP(w, req)
	doc, err := goquery.NewDocumentFromReader(strings.NewReader(w.Body.String()))
	require.NoError(t, err)
	return w, doc
}

// id makes a 32-hex Jellyfin id from a short name.
func id(s string) string {
	return fmt.Sprintf("%032x", []byte(s))[:32]
}

type fakePlayer struct {
	src     jellyfin.Source
	err     error
	calls   []playCall
	streams int // Streams calls
	later   []jellyfin.Tracks
	reports []string
	tc      *jellyfin.Transcode // nil: nothing being converted
	tcErr   error
	tcAsked []string
}

type playCall struct {
	item     string
	caps     jellyfin.Caps
	aud, sub *int
	start    float64
	direct   bool // direct play allowed
	source   string
}

func (p *fakePlayer) Streams(_ context.Context, item string) (jellyfin.Tracks, error) {
	p.streams++
	if len(p.later) > 0 { // tracks changing between reads: each read the next, the last kept
		t := p.later[0]
		if len(p.later) > 1 {
			p.later = p.later[1:]
		}
		return t, p.err
	}
	return jellyfin.Tracks{MediaSourceID: p.src.MediaSourceID, Subtitles: p.src.Subtitles, Audio: p.src.Audio}, p.err
}

func (p *fakePlayer) Play(_ context.Context, item string, caps jellyfin.Caps, o jellyfin.PlayOptions) (jellyfin.Source, error) {
	p.calls = append(p.calls, playCall{item, caps, o.Audio, o.Sub, o.Start, o.DirectPlay, o.MediaSourceID})
	return p.src, p.err
}

func (p *fakePlayer) Transcode(_ context.Context, item, ms string) (jellyfin.Transcode, bool, error) {
	p.tcAsked = append(p.tcAsked, item+" "+ms)
	if p.tc == nil {
		return jellyfin.Transcode{}, false, p.tcErr
	}
	return *p.tc, true, p.tcErr
}

func (p *fakePlayer) Report(_ context.Context, event, item, ms, ps string, pos float64) error {
	p.reports = append(p.reports, fmt.Sprintf("%s %s %s %s %.0f", event, item, ms, ps, pos))
	return nil
}
