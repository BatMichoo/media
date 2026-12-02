package downloads

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/BatMichoo/media/internal/model"
	"github.com/BatMichoo/media/internal/transmission"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const duneVideo = "library/Movies/Dune (2021)/Dune (2021).mkv"

// downloading puts a torrent at fraction done of its (one) video, in order,
// with a subtitle file beside it.
func (e *env) downloading(t *testing.T, hash string, done int64, videoName string) {
	t.Helper()
	v := e.file(t, hash, videoName)
	v.Done, v.Wanted = done, true
	s := e.file(t, hash, "Dune.2021.srt")
	e.t.set(transmission.Torrent{Hash: hash, Name: "Torrent " + hash, PercentDone: float64(done) / float64(v.Length),
		Sequential: true, Files: []transmission.File{v, s}})
}

func TestCanWatchOnceEnoughIsThere(t *testing.T) {
	e := newEnv(t)
	e.addMovie(t, "h1", "Dune", 2021)
	e.downloading(t, "h1", 10<<20, "Dune.2021.mkv") // 10 MB of 2 GB
	assert.False(t, e.get(t, "h1").CanWatch, "not enough yet")
	e.downloading(t, "h1", 200<<20, "Dune.2021.mkv")
	assert.True(t, e.get(t, "h1").CanWatch)
	require.NoError(t, e.s.AnyOrder(context.Background(), "h1"))
	assert.False(t, e.get(t, "h1").CanWatch, "only in order: any order has holes")
}

func TestWatchNowLinksTheVideoEarly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addMovie(t, "h1", "Dune", 2021)
	e.downloading(t, "h1", 200<<20, "Dune.2021.mkv")
	paths, err := e.s.WatchNow(ctx, "h1")
	require.NoError(t, err)
	assert.Equal(t, []string{duneVideo}, paths)
	assert.True(t, e.exists(duneVideo), "linked into the library")
	assert.False(t, e.exists("library/Movies/Dune (2021)/Dune (2021).srt"), "only videos: the rest may not be there yet")
	assert.EqualValues(t, model.StateDownloading, e.get(t, "h1").State)

	// Finished: filed as usual, the early link counts as its own.
	v := e.file(t, "h1", "Dune.2021.mkv")
	e.finish(t, "h1", v, e.file(t, "h1", "Dune.2021.srt"))
	require.NoError(t, e.s.Poll(ctx))
	d := e.get(t, "h1")
	assert.EqualValues(t, model.StateFiled, d.State)
	assert.Empty(t, d.ReasonKey, "not 'already in the library'")
	assert.True(t, e.exists("library/Movies/Dune (2021)/Dune (2021).srt"))
}

func TestWatchNowWithAPartFile(t *testing.T) {
	// Downloads started before Transmission kept unfinished names still
	// write to "<name>.part" until they finish; the link is that file, and
	// stays the same file when Transmission renames it.
	e := newEnv(t)
	ctx := context.Background()
	e.addMovie(t, "h1", "Dune", 2021)
	e.downloading(t, "h1", 200<<20, "Dune.2021.mkv")
	final := filepath.Join(e.dir, "downloads", "h1", "Dune.2021.mkv")
	require.NoError(t, os.Rename(final, final+".part"))
	_, err := e.s.WatchNow(ctx, "h1")
	require.NoError(t, err)
	require.NoError(t, os.Rename(final+".part", final))
	e.finish(t, "h1", transmission.File{Name: "Dune.2021.mkv", Length: 2 * GB}, transmission.File{Name: "Dune.2021.srt", Length: 2 * GB})
	require.NoError(t, e.s.Poll(ctx))
	d := e.get(t, "h1")
	assert.EqualValues(t, model.StateFiled, d.State)
	assert.Empty(t, d.ReasonKey)
}

func TestWatchNowRefused(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addMovie(t, "h1", "Dune", 2021)
	e.downloading(t, "h1", 1<<20, "Dune.2021.mkv")
	_, err := e.s.WatchNow(ctx, "h1")
	assert.ErrorIs(t, err, ErrNotWatchable)
	_, err = e.s.WatchNow(ctx, "nope")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestFileProgress(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addMovie(t, "h1", "Dune", 2021)
	e.downloading(t, "h1", 200<<20, "Dune.2021.mkv")
	_, err := e.s.WatchNow(ctx, "h1")
	require.NoError(t, err)
	p, err := e.s.FileProgress(ctx, "h1", duneVideo)
	require.NoError(t, err)
	assert.Equal(t, FileProgress{Done: 200 << 20, Length: 2 * GB}, p)
	_, err = e.s.FileProgress(ctx, "h1", "library/Movies/Other/Other.mkv")
	assert.ErrorIs(t, err, ErrNotFound)
}

func TestPollShowsAWatchableDownload(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addMovie(t, "h1", "Dune", 2021)
	e.downloading(t, "h1", 10<<20, "Dune.2021.mkv")
	require.NoError(t, e.s.Poll(ctx))
	assert.False(t, e.exists(duneVideo), "not enough there yet")

	e.downloading(t, "h1", 200<<20, "Dune.2021.mkv")
	require.NoError(t, e.s.Poll(ctx))
	assert.True(t, e.exists(duneVideo), "in Movies without Watch now")
	require.NoError(t, e.s.Poll(ctx))
	assert.Equal(t, 0, e.lib.refreshes, "Jellyfin isn't told about a video still downloading")

	paths, err := e.s.WatchNow(ctx, "h1")
	require.NoError(t, err)
	assert.Equal(t, []string{duneVideo}, paths, "Watch now still finds it")

	e.finish(t, "h1", e.file(t, "h1", "Dune.2021.mkv"))
	require.NoError(t, e.s.Poll(ctx))
	assert.EqualValues(t, "filed", e.get(t, "h1").State)
	assert.Equal(t, 1, e.lib.refreshes, "Jellyfin told once it's done")
}

func TestPollLinksOnlyTheReadyEpisodes(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addSeries(t, "h1", "Severance")
	ep1 := e.file(t, "h1", "Severance.S01E01.mkv")
	ep2 := e.file(t, "h1", "Severance.S01E02.mkv")
	ep1.Done, ep1.Wanted = 200<<20, true
	ep2.Done, ep2.Wanted = 0, true
	e.t.set(transmission.Torrent{Hash: "h1", Name: "Torrent h1", PercentDone: 0.05, Sequential: true,
		Files: []transmission.File{ep1, ep2}})
	require.NoError(t, e.s.Poll(ctx))
	links := e.linkRows(t, "h1")
	require.Len(t, links, 1)
	assert.Contains(t, links[0], "E01")
}

func TestEditMovesEarlyLinks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addMovie(t, "h1", "Dun", 2021)
	e.downloading(t, "h1", 200<<20, "Dune.2021.mkv")
	require.NoError(t, e.s.Poll(ctx))
	require.True(t, e.exists("library/Movies/Dun (2021)/Dun (2021).mkv"))

	require.NoError(t, e.s.Edit(ctx, "h1", model.KindMovie, "Dune", 2021))
	assert.False(t, e.exists("library/Movies/Dun (2021)"), "old name gone")
	assert.EqualValues(t, model.StateDownloading, e.get(t, "h1").State)
	require.NoError(t, e.s.Poll(ctx))
	assert.True(t, e.exists(duneVideo), "linked again under the new name")
	assert.Equal(t, []string{duneVideo}, e.linkRows(t, "h1"))
}

func TestRemoveUnlinksEarlyLinks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addMovie(t, "h1", "Dune", 2021)
	e.downloading(t, "h1", 200<<20, "Dune.2021.mkv")
	require.NoError(t, e.s.Poll(ctx))
	require.True(t, e.exists(duneVideo))
	require.NoError(t, e.s.Remove(ctx, "h1", false))
	assert.False(t, e.exists(duneVideo), "a half video never finishes: out of the library")
}
