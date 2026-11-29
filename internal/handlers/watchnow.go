package handlers

import (
	"context"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"time"

	"github.com/BatMichoo/media/internal/downloads"
	"github.com/gin-gonic/gin"
)

// defaultWatchNowWait is how long Watch now waits for Jellyfin to add the
// video before sending the person back with a "try again" note.
const defaultWatchNowWait = 30 * time.Second

var watchNowWait = defaultWatchNowWait

// postWatchNow links a downloading video into the library early, has
// Jellyfin add it, and opens the player on it.
func (h *web) postWatchNow(c *gin.Context) {
	ctx := c.Request.Context()
	paths, err := h.d.Downloads.WatchNow(ctx, c.Param("hash"))
	switch {
	case errors.Is(err, downloads.ErrNotFound):
		c.Status(http.StatusNotFound)
		return
	case errors.Is(err, downloads.ErrNotWatchable):
		c.Redirect(http.StatusSeeOther, "/downloads")
		return
	case err != nil:
		log.Printf("watch now: %v", err)
		c.Redirect(http.StatusSeeOther, "/downloads?watch=wait")
		return
	}
	if len(paths) == 0 {
		c.Redirect(http.StatusSeeOther, "/downloads")
		return
	}
	full := make([]string, len(paths))
	for i, p := range paths {
		full[i] = filepath.Join(h.d.DataDir, filepath.FromSlash(p))
	}
	if err := h.d.Catalog.MediaAdded(ctx, full); err != nil {
		log.Printf("watch now: tell jellyfin: %v", err)
	}
	// The first video: the movie, or the first episode.
	deadline := time.Now().Add(watchNowWait)
	for {
		it, err := h.d.Catalog.FindByPath(ctx, full[0])
		if err == nil {
			c.Redirect(http.StatusSeeOther, "/watch/"+it.ID)
			return
		}
		if time.Now().After(deadline) || ctx.Err() != nil {
			break
		}
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
		}
	}
	c.Redirect(http.StatusSeeOther, "/downloads?watch=wait")
}

// downloadFile is how much of a downloading video has arrived, for the
// player to stay behind it.
func (h *web) downloadFile(c *gin.Context) {
	p, err := h.d.Downloads.FileProgress(c.Request.Context(), c.Param("hash"), c.Query("path"))
	if errors.Is(err, downloads.ErrNotFound) {
		c.Status(http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("download file: %v", err)
		c.Status(http.StatusBadGateway)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"done": p.Done, "length": p.Length, "finished": p.Finished})
}

// stillDownloading is the download still fetching this Jellyfin item's
// video, when it was linked early to watch while downloading.
func (h *web) stillDownloading(ctx context.Context, jellyfinPath string) (hash, path string, ok bool) {
	rel, okPath := libraryPath(jellyfinPath)
	if !okPath {
		return "", "", false
	}
	hash, ok = h.d.Downloads.DownloadingAt(ctx, rel)
	return hash, rel, ok
}
