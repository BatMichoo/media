package downloads

import (
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/BatMichoo/media/internal/library"
	"github.com/BatMichoo/media/internal/transmission"
)

// speedWindow is how far back a download's speed is taken from.
const speedWindow = time.Minute

// watchState is what Watch now goes by besides Transmission's numbers: how
// far each download had got when (for its speed over the last minute),
// and the bit rates read from .nfo files. The polls and the downloads
// page both feed it, so it has its own lock.
type watchState struct {
	mu    sync.Mutex
	seen  map[string][]progressAt // by hash, oldest first
	rates map[string]int64        // by hash; bits per second, 0: the .nfo didn't say
}

type progressAt struct {
	at   time.Time
	done int64
}

func newWatchState() watchState {
	return watchState{seen: map[string][]progressAt{}, rates: map[string]int64{}}
}

// speed notes that a download had done bytes at now, and returns its
// average speed (bytes per second) since the newest note at least a minute
// old. ok is false until it has been watched for a minute.
func (w *watchState) speed(hash string, done int64, now time.Time) (perSec int64, ok bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	seen := w.seen[hash]
	// Fewer bytes than before: started over (data checked again, files
	// changed), so the old notes say nothing.
	if n := len(seen); n > 0 && done < seen[n-1].done {
		seen = nil
	}
	seen = append(seen, progressAt{at: now, done: done})
	// Keep only the newest note a minute old and the ones after it.
	ref := -1
	for i, p := range seen {
		if now.Sub(p.at) >= speedWindow {
			ref = i
		}
	}
	if ref < 0 {
		w.seen[hash] = seen
		return 0, false
	}
	seen = seen[ref:]
	w.seen[hash] = seen
	first := seen[0]
	secs := now.Sub(first.at).Seconds()
	return int64(float64(done-first.done) / secs), true
}

// maxNfo bounds how much of an .nfo is read (they're a few kB).
const maxNfo = 1 << 20

// bitrate is the bit rate of t's videos, from its .nfo once that's there
// (bits per second); 0 when there's none yet or it doesn't say. A read
// that finds one, or finds it says nothing, is kept.
func (s *Service) bitrate(hash string, t transmission.Torrent) int64 {
	s.watch.mu.Lock()
	rate, known := s.watch.rates[hash]
	s.watch.mu.Unlock()
	if known {
		return rate
	}
	nfo, video, ok := pickNfo(t.Files)
	if !ok {
		return 0
	}
	text, err := s.readDownloaded(hash, nfo.Name)
	if err != nil {
		return 0 // tried again next time
	}
	rate = nfoBitrate(text, video.Length)
	s.watch.mu.Lock()
	s.watch.rates[hash] = rate
	s.watch.mu.Unlock()
	return rate
}

// pickNfo is the finished .nfo describing t's biggest video: the one in
// its folder, else the only one. ok is false while there's none.
func pickNfo(files []transmission.File) (nfo, video transmission.File, ok bool) {
	var nfos []transmission.File
	for _, f := range files {
		switch {
		case isNfo(f.Name):
			if f.Wanted && f.Length > 0 && f.Done >= f.Length {
				nfos = append(nfos, f)
			}
		case f.Wanted && library.IsVideo(f.Name) && f.Length > video.Length:
			video = f
		}
	}
	if video.Length == 0 || len(nfos) == 0 {
		return nfo, video, false
	}
	for _, n := range nfos {
		if path.Dir(n.Name) == path.Dir(video.Name) {
			return n, video, true
		}
	}
	if len(nfos) == 1 {
		return nfos[0], video, true
	}
	return nfo, video, false
}

func isNfo(name string) bool { return strings.EqualFold(path.Ext(name), ".nfo") }

// readDownloaded reads (up to maxNfo of) a file of a download, under its
// own name or, from before Transmission kept those, "<name>.part".
func (s *Service) readDownloaded(hash, name string) (string, error) {
	p := filepath.Join(s.dataDir, "downloads", hash, filepath.FromSlash(name))
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		f, err = os.Open(p + ".part")
	}
	if err != nil {
		return "", err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxNfo))
	return string(b), err
}
