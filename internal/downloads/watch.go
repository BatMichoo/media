package downloads

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/BatMichoo/media/internal/db"
	"github.com/BatMichoo/media/internal/library"
	"github.com/BatMichoo/media/internal/model"
	"github.com/BatMichoo/media/internal/transmission"
)

// Watching while downloading: a download fetched in order can have its
// videos linked into the library early, so Jellyfin and the player see
// them. Transmission keeps unfinished files under their own names, so the
// early link is the very file that finishes, and filing it then counts the
// link as its own. The player stays behind the part that has arrived
// (FileProgress), and Jellyfin converts only a little ahead.

// watchMin is how much of a video must be there before it can be watched:
// a twentieth of it, at least 100 MB (all of a smaller one).
func watchMin(length int64) int64 {
	n := length / 20
	if n < 100<<20 {
		n = 100 << 20
	}
	if n > length {
		n = length
	}
	return n
}

// watchMinSize: only a video bigger than this can be watched while it
// downloads; a smaller one is soon there in full anyway.
const watchMinSize = 5_000_000_000

// watchable: downloading in order, as fast as its videos play (going by
// the last minute and the .nfo's bit rate), with a big enough video that
// has enough of it there. It also notes how far t has got, for the speed.
func (s *Service) watchable(r db.Download, t transmission.Torrent) bool {
	speed, ok := s.watch.speed(r.Hash, t.Size-t.Left, s.Now())
	if !ok || r.State != model.StateDownloading || !r.InOrder || t.PercentDone >= 1 {
		return false
	}
	// Without a bit rate there's no telling whether playback would catch
	// up with the download: no Watch now.
	rate := s.bitrate(r.Hash, t)
	if rate == 0 || speed*8 <= rate {
		return false
	}
	for _, f := range t.Files {
		if f.Wanted && library.IsVideo(f.Name) && f.Length > watchMinSize && f.Done >= watchMin(f.Length) {
			return true
		}
	}
	return false
}

// WatchNow links a downloading download's ready videos into the library
// (the poll does too, on its own) and returns their library paths
// (relative to the data folder), the first one first.
func (s *Service) WatchNow(ctx context.Context, hash string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, err := s.row(ctx, hash)
	if err != nil {
		return nil, err
	}
	live, err := s.t.Get(ctx, []string{hash})
	if err != nil {
		return nil, err
	}
	t, ok := live[hash]
	if !ok || !s.watchable(r, t) {
		return nil, ErrNotWatchable
	}
	return s.linkEarly(ctx, r, t)
}

// linkEarly links the videos of a downloading download that have enough
// there to be watched into the library, so they show in Movies and Shows
// while the rest arrives. made is every such video's library path.
func (s *Service) linkEarly(ctx context.Context, r db.Download, t transmission.Torrent) (made []string, err error) {
	links, err := s.videoLinks(r, t)
	if err != nil {
		return nil, err
	}
	root := "downloads/" + r.Hash + "/"
	ready := map[string]bool{}
	for _, f := range t.Files {
		if f.Wanted && f.Length > 0 && f.Done >= watchMin(f.Length) {
			ready[root+f.Name] = true
		}
	}
	var want []library.Link
	for _, l := range links {
		if !ready[l.From] {
			continue
		}
		// Started before Transmission kept unfinished names: "<name>.part".
		src := filepath.Join(s.dataDir, filepath.FromSlash(l.From))
		if _, err := os.Stat(src); errors.Is(err, os.ErrNotExist) {
			if _, err := os.Stat(src + ".part"); err == nil {
				l.From += ".part"
			}
		}
		want = append(want, l)
	}
	if len(want) == 0 {
		return nil, nil
	}
	made, err = library.Apply(s.dataDir, want)
	if aerr := s.store.AddLinks(ctx, r.Hash, made); aerr != nil && err == nil {
		err = aerr
	}
	return made, err
}

// showEarly links what's ready of a download fetched in order (see
// linkEarly), so it's in the library folder while the rest arrives.
// Jellyfin isn't told here: reading a video still being written slowed
// it to a crawl. It's told when the download is filed (see file), or
// right away when someone presses Watch now.
func (s *Service) showEarly(ctx context.Context, r db.Download, t transmission.Torrent) error {
	if !s.watchable(r, t) {
		return nil
	}
	_, err := s.linkEarly(ctx, r, t)
	return err
}

// videoLinks are where a download's videos go in the library.
func (s *Service) videoLinks(r db.Download, t transmission.Torrent) ([]library.Link, error) {
	links, err := library.Plan(r.Kind, r.Title, r.Year, r.Hash, libraryFiles(t.Files))
	if err != nil {
		return nil, err
	}
	var out []library.Link
	for _, l := range links {
		if library.IsVideo(l.To) {
			out = append(out, l)
		}
	}
	return out, nil
}

// DownloadingAt is the download that linked the video at this library
// path early and is still downloading it; false for anything else.
func (s *Service) DownloadingAt(ctx context.Context, path string) (string, bool) {
	hash, err := s.store.LinkOwner(ctx, path)
	if err != nil {
		return "", false
	}
	r, err := s.row(ctx, hash)
	if err != nil || r.State != model.StateDownloading {
		return "", false
	}
	return hash, true
}

// FileProgress is how much of the video at this library path (one of the
// download's) has arrived.
func (s *Service) FileProgress(ctx context.Context, hash, path string) (FileProgress, error) {
	r, err := s.row(ctx, hash)
	if err != nil {
		return FileProgress{}, err
	}
	live, err := s.t.Get(ctx, []string{hash})
	if err != nil {
		return FileProgress{}, err
	}
	t, ok := live[hash]
	if !ok {
		return FileProgress{}, ErrNotFound
	}
	links, err := s.videoLinks(r, t)
	if err != nil {
		return FileProgress{}, err
	}
	root := "downloads/" + r.Hash + "/"
	for _, l := range links {
		if l.To != path {
			continue
		}
		for _, f := range t.Files {
			if root+f.Name == l.From || strings.TrimSuffix(l.From, ".part") == root+f.Name {
				finished := r.State != model.StateDownloading || t.PercentDone >= 1
				if finished {
					return FileProgress{Done: f.Length, Length: f.Length, Finished: true}, nil
				}
				return FileProgress{Done: f.Done, Length: f.Length}, nil
			}
		}
	}
	return FileProgress{}, ErrNotFound
}
