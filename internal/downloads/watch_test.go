package downloads

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/BatMichoo/media/internal/model"
	"github.com/BatMichoo/media/internal/transmission"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const duneVideo = "library/Movies/Dune (2021)/Dune (2021).mkv"

// A video big enough for Watch now (over 5 GB), with enough of it there
// (a twentieth), and the .nfo's bit rate (2.5 MB/s).
const (
	bigVideo = 6 * GB
	enough   = 400 << 20
	nfoText  = "General\nOverall bit rate : 20.0 Mb/s\n"
)

// downloading puts a torrent at done bytes of its (one) video, in order,
// with a subtitle and a finished .nfo beside it, after a minute at more
// than the video's bit rate.
func (e *env) downloading(t *testing.T, hash string, done int64, videoName string) {
	t.Helper()
	v := e.file(t, hash, videoName)
	v.Length, v.Done, v.Wanted = bigVideo, done, true
	s := e.file(t, hash, "Dune.2021.srt")
	e.steady(t, transmission.Torrent{Hash: hash, Name: "Torrent " + hash, Sequential: true,
		Files: []transmission.File{v, s, e.nfo(t, hash, "Dune.2021.nfo", nfoText)}})
}

// nfo writes a finished .nfo.
func (e *env) nfo(t *testing.T, hash, rel, text string) transmission.File {
	t.Helper()
	e.file(t, hash, rel)
	require.NoError(t, os.WriteFile(filepath.Join(e.dir, "downloads", hash, rel), []byte(text), 0o644))
	return transmission.File{Name: rel, Length: int64(len(text)), Done: int64(len(text)), Wanted: true, First: true}
}

// steady sets tor (its sizes from its files) as it is now, after the
// downloads page saw it a minute ago with up to 300 MB less: 5 MB/s at most.
func (e *env) steady(t *testing.T, tor transmission.Torrent) {
	t.Helper()
	var size, done int64
	for _, f := range tor.Files {
		if f.Wanted {
			size, done = size+f.Length, done+f.Done
		}
	}
	before := tor
	before.Size, before.Left = size, size-max(done-300<<20, 0)
	e.t.set(before)
	_, err := e.s.List(context.Background())
	require.NoError(t, err)
	e.now = e.now.Add(speedWindow + time.Second)
	tor.Size, tor.Left, tor.PercentDone = size, size-done, float64(done)/float64(size)
	e.t.set(tor)
}

func TestCanWatchOnceEnoughIsThere(t *testing.T) {
	e := newEnv(t)
	e.addMovie(t, "h1", "Dune", 2021)
	e.downloading(t, "h1", 10<<20, "Dune.2021.mkv") // 10 MB of 2 GB
	assert.False(t, e.get(t, "h1").CanWatch, "not enough yet")
	e.downloading(t, "h1", enough, "Dune.2021.mkv")
	assert.True(t, e.get(t, "h1").CanWatch)
	require.NoError(t, e.s.AnyOrder(context.Background(), "h1"))
	assert.False(t, e.get(t, "h1").CanWatch, "only in order: any order has holes")
}

func TestWatchNowLinksTheVideoEarly(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addMovie(t, "h1", "Dune", 2021)
	e.downloading(t, "h1", enough, "Dune.2021.mkv")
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
	e.downloading(t, "h1", enough, "Dune.2021.mkv")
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
	e.downloading(t, "h1", enough, "Dune.2021.mkv")
	_, err := e.s.WatchNow(ctx, "h1")
	require.NoError(t, err)
	p, err := e.s.FileProgress(ctx, "h1", duneVideo)
	require.NoError(t, err)
	assert.Equal(t, FileProgress{Done: enough, Length: bigVideo}, p)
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

	e.downloading(t, "h1", enough, "Dune.2021.mkv")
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
	ep1.Length, ep1.Done, ep1.Wanted = bigVideo, enough, true
	ep2.Length, ep2.Done, ep2.Wanted = bigVideo, 0, true
	e.steady(t, transmission.Torrent{Hash: "h1", Name: "Torrent h1", Sequential: true,
		Files: []transmission.File{ep1, ep2, e.nfo(t, "h1", "Severance.nfo", nfoText)}})
	require.NoError(t, e.s.Poll(ctx))
	links := e.linkRows(t, "h1")
	require.Len(t, links, 1)
	assert.Contains(t, links[0], "E01")
}

func TestEditMovesEarlyLinks(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addMovie(t, "h1", "Dun", 2021)
	e.downloading(t, "h1", enough, "Dune.2021.mkv")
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
	e.downloading(t, "h1", enough, "Dune.2021.mkv")
	require.NoError(t, e.s.Poll(ctx))
	require.True(t, e.exists(duneVideo))
	require.NoError(t, e.s.Remove(ctx, "h1", false))
	assert.False(t, e.exists(duneVideo), "a half video never finishes: out of the library")
}

func TestWatchNowNeedsABigVideo(t *testing.T) {
	e := newEnv(t)
	e.addMovie(t, "h1", "Dune", 2021)
	v := e.file(t, "h1", "Dune.2021.mkv")
	v.Length, v.Done, v.Wanted = 4*GB, enough, true
	e.steady(t, transmission.Torrent{Hash: "h1", Name: "Torrent h1", Sequential: true,
		Files: []transmission.File{v, e.nfo(t, "h1", "Dune.2021.nfo", nfoText)}})
	assert.False(t, e.get(t, "h1").CanWatch, "4 GB: soon there in full anyway")
}

func TestWatchNowNeedsTheSpeed(t *testing.T) {
	e := newEnv(t)
	e.addMovie(t, "h1", "Dune", 2021)
	v := e.file(t, "h1", "Dune.2021.mkv")
	v.Length, v.Done, v.Wanted = bigVideo, enough, true
	// 100 Mb/s is 12.5 MB/s; it came at 5 MB/s.
	e.steady(t, transmission.Torrent{Hash: "h1", Name: "Torrent h1", Sequential: true,
		Files: []transmission.File{v, e.nfo(t, "h1", "Dune.2021.nfo", "Overall bit rate : 100 Mb/s\n")}})
	assert.False(t, e.get(t, "h1").CanWatch, "slower than the video plays")
}

func TestWatchNowWaitsAMinute(t *testing.T) {
	e := newEnv(t)
	e.addMovie(t, "h1", "Dune", 2021)
	v := e.file(t, "h1", "Dune.2021.mkv")
	v.Length, v.Done, v.Wanted = bigVideo, enough, true
	tor := transmission.Torrent{Hash: "h1", Name: "Torrent h1", Sequential: true, Size: bigVideo, Left: bigVideo - enough,
		Files: []transmission.File{v, e.nfo(t, "h1", "Dune.2021.nfo", nfoText)}}
	e.t.set(tor)
	assert.False(t, e.get(t, "h1").CanWatch, "no speed known yet")
	e.now = e.now.Add(30 * time.Second)
	tor.Left -= 150 << 20
	tor.Files[0].Done += 150 << 20
	e.t.set(tor)
	assert.False(t, e.get(t, "h1").CanWatch, "half a minute isn't enough")
	e.now = e.now.Add(30 * time.Second)
	tor.Left -= 150 << 20
	tor.Files[0].Done += 150 << 20
	e.t.set(tor)
	assert.True(t, e.get(t, "h1").CanWatch, "300 MB in a minute beats 20 Mb/s")
}

func TestWatchNowNeedsTheNfo(t *testing.T) {
	video := func(e *env) transmission.File {
		v := e.file(t, "h1", "Dune.2021.mkv")
		v.Length, v.Done, v.Wanted = bigVideo, enough, true
		return v
	}
	t.Run("none", func(t *testing.T) {
		e := newEnv(t)
		e.addMovie(t, "h1", "Dune", 2021)
		e.steady(t, transmission.Torrent{Hash: "h1", Name: "Torrent h1", Sequential: true, Files: []transmission.File{video(e)}})
		assert.False(t, e.get(t, "h1").CanWatch, "no bit rate, no telling")
	})
	t.Run("not there yet", func(t *testing.T) {
		e := newEnv(t)
		e.addMovie(t, "h1", "Dune", 2021)
		n := e.nfo(t, "h1", "Dune.2021.nfo", nfoText)
		n.Done = 0
		e.steady(t, transmission.Torrent{Hash: "h1", Name: "Torrent h1", Sequential: true, Files: []transmission.File{video(e), n}})
		assert.False(t, e.get(t, "h1").CanWatch)
	})
	t.Run("says nothing", func(t *testing.T) {
		e := newEnv(t)
		e.addMovie(t, "h1", "Dune", 2021)
		e.steady(t, transmission.Torrent{Hash: "h1", Name: "Torrent h1", Sequential: true,
			Files: []transmission.File{video(e), e.nfo(t, "h1", "Dune.2021.nfo", "Greetz to all\n")}})
		assert.False(t, e.get(t, "h1").CanWatch)
	})
	t.Run("running time only", func(t *testing.T) {
		e := newEnv(t)
		e.addMovie(t, "h1", "Dune", 2021)
		// 6 GiB in 2 h 35 min is about 5.5 Mb/s.
		e.steady(t, transmission.Torrent{Hash: "h1", Name: "Torrent h1", Sequential: true,
			Files: []transmission.File{video(e), e.nfo(t, "h1", "Dune.2021.nfo", "RUNTIME ....: 2h 35mn\n")}})
		assert.True(t, e.get(t, "h1").CanWatch)
	})
}

func TestNfoDownloadsFirst(t *testing.T) {
	e := newEnv(t)
	e.t.nextFiles = []transmission.File{{Name: "D/Dune.mkv", Length: bigVideo}, {Name: "D/Dune.nfo", Length: 900},
		{Name: "D/readme.txt", Length: 10}}
	e.addMovie(t, "h1", "Dune", 2021)
	assert.Equal(t, []string{"h1 +[1] -[]"}, e.t.firstSet, "the .nfo, before the video")
	require.NoError(t, e.s.Poll(context.Background()))
	assert.Len(t, e.t.firstSet, 1, "asked once")
}

func TestSpeedOverTheLastMinute(t *testing.T) {
	w := newWatchState()
	t0 := time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC)
	_, ok := w.speed("h", 0, t0)
	assert.False(t, ok)
	_, ok = w.speed("h", 100, t0.Add(30*time.Second))
	assert.False(t, ok, "not a minute yet")
	v, ok := w.speed("h", 600, t0.Add(60*time.Second))
	assert.True(t, ok)
	assert.EqualValues(t, 10, v, "600 bytes in 60 s")
	v, ok = w.speed("h", 700, t0.Add(90*time.Second))
	assert.True(t, ok)
	assert.EqualValues(t, 10, v, "from the newest note a minute old: (700-100)/60")
	_, ok = w.speed("h", 50, t0.Add(100*time.Second))
	assert.False(t, ok, "fewer bytes: started over")
}

func TestEpisodesOneAtATimeInOrder(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addSeries(t, "h1", "Severance")
	// The torrent lists them out of order.
	ep2, ep1, ep3 := e.file(t, "h1", "S/Severance.S01E02.mkv"), e.file(t, "h1", "S/Severance.S01E01.mkv"), e.file(t, "h1", "S/Severance.S01E03.mkv")
	for _, f := range []*transmission.File{&ep2, &ep1, &ep3} {
		f.Wanted = true
	}
	tor := transmission.Torrent{Hash: "h1", Name: "Torrent h1", Sequential: true, PercentDone: 0.1,
		Files: []transmission.File{ep2, ep1, ep3}}
	e.t.set(tor)
	require.NoError(t, e.s.Poll(ctx))
	assert.Equal(t, []string{"h1 +[1] -[]"}, e.t.firstSet, "E01 first")
	require.NoError(t, e.s.Poll(ctx))
	assert.Len(t, e.t.firstSet, 1, "nothing to change")

	// E01 done: E02 next, E01 back to normal.
	tor = e.t.torrents["h1"]
	tor.Files[1].Done = tor.Files[1].Length
	e.t.set(tor)
	require.NoError(t, e.s.Poll(ctx))
	assert.Equal(t, "h1 +[0] -[1]", e.t.firstSet[1])

	// Any order: no episode first.
	require.NoError(t, e.s.AnyOrder(ctx, "h1"))
	require.NoError(t, e.s.Poll(ctx))
	assert.Equal(t, "h1 +[] -[0]", e.t.firstSet[2])
}

func TestMovieVideosKeepTheirPriority(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	e.addMovie(t, "h1", "Dune", 2021)
	p1, p2 := e.file(t, "h1", "Dune.part2.mkv"), e.file(t, "h1", "Dune.part1.mkv")
	p1.Wanted, p2.Wanted = true, true
	e.t.set(transmission.Torrent{Hash: "h1", Name: "Torrent h1", Sequential: true, PercentDone: 0.1,
		Files: []transmission.File{p1, p2}})
	require.NoError(t, e.s.Poll(ctx))
	assert.Empty(t, e.t.firstSet, "only a series' episodes are ordered")
}
