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

// watchable: downloading in order, with enough of a video there.
func watchable(r db.Download, t transmission.Torrent) bool {
	if r.State != model.StateDownloading || !r.InOrder || t.PercentDone >= 1 {
		return false
	}
	for _, f := range t.Files {
		if f.Wanted && library.IsVideo(f.Name) && f.Length > 0 && f.Done >= watchMin(f.Length) {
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
	if !ok || !watchable(r, t) {
		return nil, ErrNotWatchable
	}
	made, _, err := s.linkEarly(ctx, r, t)
	return made, err
}

// linkEarly links the videos of a downloading download that have enough
// there to be watched into the library, so they show in Movies and Shows
// while the rest arrives. made is every such video's library path; added
// is the ones that weren't linked before.
func (s *Service) linkEarly(ctx context.Context, r db.Download, t transmission.Torrent) (made, added []string, err error) {
	links, err := s.videoLinks(r, t)
	if err != nil {
		return nil, nil, err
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
		return nil, nil, nil
	}
	had, err := s.store.Links(ctx, r.Hash)
	if err != nil {
		return nil, nil, err
	}
	old := map[string]bool{}
	for _, p := range had {
		old[p] = true
	}
	made, err = library.Apply(s.dataDir, want)
	if aerr := s.store.AddLinks(ctx, r.Hash, made); aerr != nil && err == nil {
		err = aerr
	}
	for _, p := range made {
		if !old[p] {
			added = append(added, p)
		}
	}
	return made, added, err
}

// showEarly links what's ready of a download fetched in order (see
// linkEarly) and tells Jellyfin about the new videos, so they show in the
// lists without anyone pressing Watch now.
func (s *Service) showEarly(ctx context.Context, r db.Download, t transmission.Torrent) error {
	if !watchable(r, t) {
		return nil
	}
	_, added, err := s.linkEarly(ctx, r, t)
	if len(added) > 0 {
		full := make([]string, len(added))
		for i, p := range added {
			full[i] = filepath.Join(s.dataDir, filepath.FromSlash(p))
		}
		if jerr := s.lib.MediaAdded(ctx, full); jerr != nil {
			s.Log.Printf("downloads: tell jellyfin: %v", jerr)
		}
	}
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
