package handlers

import (
	"encoding/json"
	"net/url"
	"testing"

	"github.com/BatMichoo/media/internal/downloads"
	"github.com/BatMichoo/media/internal/jellyfin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const earlyPath = "library/Movies/Dune (2021)/Dune (2021).mkv"

func TestWatchNowButton(t *testing.T) {
	a := newApp(t)
	a.dl.list = []downloads.Download{
		live(downloads.Download{Hash: "a1", Title: "A", InOrder: true, CanWatch: true, Seeders: -1}),
		live(downloads.Download{Hash: "b2", Title: "B", InOrder: true, Seeders: -1}),
	}
	_, doc := a.get(t, "/downloads")
	rows := doc.Find(".download")
	f := rows.Eq(0).Find(`form[action="/downloads/a1/watch"][method="post"] button.watch-now`)
	require.Equal(t, 1, f.Length())
	assert.NotContains(t, f.Text(), "watch_now")
	assert.Equal(t, 0, rows.Eq(1).Find(".watch-now").Length(), "not enough there yet")
}

func TestPostWatchNowOpensThePlayer(t *testing.T) {
	a := newApp(t)
	a.dl.list = []downloads.Download{{Hash: "a1", State: "downloading"}}
	a.dl.watchPaths = []string{earlyPath}
	a.cat.byPath = map[string]jellyfin.Item{earlyPath: {ID: "m1", Type: jellyfin.TypeMovie, Path: "/data/" + earlyPath}}
	w, _ := a.post(t, "/downloads/a1/watch", url.Values{})
	assert.Equal(t, 303, w.Code)
	assert.Equal(t, "/watch/m1", w.Header().Get("Location"))
	assert.Equal(t, []string{"/data/" + earlyPath}, a.cat.added, "Jellyfin told about the file")
}

func TestPostWatchNowWhileJellyfinIsSlow(t *testing.T) {
	a := newApp(t)
	watchNowWait = 0
	t.Cleanup(func() { watchNowWait = defaultWatchNowWait })
	a.dl.list = []downloads.Download{{Hash: "a1", State: "downloading"}}
	a.dl.watchPaths = []string{earlyPath}
	w, _ := a.post(t, "/downloads/a1/watch", url.Values{})
	assert.Equal(t, 303, w.Code)
	assert.Equal(t, "/downloads?watch=wait", w.Header().Get("Location"))
	_, doc := a.get(t, "/downloads?watch=wait")
	assert.Equal(t, 1, doc.Find(".watch-wait").Length())
}

func TestDownloadFileProgress(t *testing.T) {
	a := newApp(t)
	a.dl.list = []downloads.Download{{Hash: "a1", State: "downloading"}}
	a.dl.progress = downloads.FileProgress{Done: 500, Length: 2000}
	w, _ := a.get(t, "/downloads/a1/file?path="+url.QueryEscape(earlyPath))
	require.Equal(t, 200, w.Code)
	var m map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &m))
	assert.Equal(t, map[string]any{"done": 500.0, "length": 2000.0, "finished": false}, m)
}

func TestWatchPageKnowsItsStillDownloading(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	m.Path = "/data/" + earlyPath
	a.cat.items[m.ID] = m
	a.dl.owner = map[string]string{earlyPath: "a1"}
	_, doc := a.get(t, "/watch/"+m.ID)
	p := doc.Find("#player")
	h, _ := p.Attr("data-download")
	path, _ := p.Attr("data-download-path")
	assert.Equal(t, "a1", h)
	assert.Equal(t, earlyPath, path)

	a.dl.owner = nil
	_, doc = a.get(t, "/watch/"+m.ID)
	_, has := doc.Find("#player").Attr("data-download")
	assert.False(t, has, "a finished (or hand-placed) video plays as usual")
}
