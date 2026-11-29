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

func (h *web) libraryCounts(ctx context.Context) (movies, series *int) {
	s := &h.counts
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.at.IsZero() && time.Since(s.at) < statsFor {
		return s.movies, s.series
	}
	count := func(kind string) *int {
		n, err := h.d.Catalog.Count(ctx, kind)
		if err != nil {
			log.Printf("stats: %s count: %v", kind, err)
			return nil
		}
		return &n
	}
	s.movies, s.series, s.at = count(jellyfin.TypeMovie), count(jellyfin.TypeSeries), time.Now()
	return s.movies, s.series
}
