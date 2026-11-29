package handlers

import (
	"context"
	"log"
	"net/http"
	"sync"
	"time"

	"github.com/BatMichoo/media/internal/jellyfin"
	"github.com/BatMichoo/media/internal/model"
	"github.com/gin-gonic/gin"
)

// statsCache keeps the library counts for a minute: every open dashboard
// asks once a minute, and Jellyfin need not count each time.
type statsCache struct {
	mu             sync.Mutex
	at             time.Time
	movies, series *int
}

const statsFor = time.Minute

type statsJSON struct {
	Downloading int   `json:"downloading"`
	Rate        int64 `json:"rate"` // bytes per second, all downloads together
	Movies      *int  `json:"movies,omitempty"`
	Series      *int  `json:"series,omitempty"`
}

// stats is GET /stats, for the home server's dashboard: downloads in
// progress and their speed, and how many films and series the library has.
// What can't be read is left out.
func (h *web) stats(c *gin.Context) {
	ctx := c.Request.Context()
	var out statsJSON
	list, err := h.d.Downloads.List(ctx)
	if err != nil {
		log.Printf("stats: downloads: %v", err)
	}
	for _, d := range list {
		if d.State == model.StateDownloading && !d.Paused {
			out.Downloading++
			out.Rate += d.RateDownload
		}
	}
	out.Movies, out.Series = h.libraryCounts(ctx)
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, out)
}

// statsNow is the clock for the counts' minute (tests move it).
var statsNow = time.Now

// libraryCounts are the library's counts, asked of Jellyfin at most once a
// minute. A failed count is asked again on the next request, and the last
// good one is shown meanwhile.
func (h *web) libraryCounts(ctx context.Context) (movies, series *int) {
	s := &h.counts
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.at.IsZero() && statsNow().Sub(s.at) < statsFor {
		return s.movies, s.series
	}
	// Not cut short by a dashboard that stops waiting.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	ok := true
	count := func(kind string, last *int) *int {
		n, err := h.d.Catalog.Count(ctx, kind)
		if err != nil {
			log.Printf("stats: %s count: %v", kind, err)
			ok = false
			return last
		}
		return &n
	}
	s.movies, s.series = count(jellyfin.TypeMovie, s.movies), count(jellyfin.TypeSeries, s.series)
	if ok {
		s.at = statsNow()
	}
	return s.movies, s.series
}
