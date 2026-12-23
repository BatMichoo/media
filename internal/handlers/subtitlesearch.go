package handlers

import (
	"context"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/BatMichoo/media/internal/downloads"
	"github.com/BatMichoo/media/internal/i18n"
	"github.com/BatMichoo/media/internal/jellyfin"
	"github.com/gin-gonic/gin"
)

// searchLangs are the languages subtitles are searched in, by the code
// the forms send, with Jellyfin's three-letter code for each.
var searchLangs = map[string]string{"bg": "bul", "en": "eng"}

// newSubtitleWait is how long a fetched subtitle is waited for among the
// item's tracks (Jellyfin adds it when it next looks at the item), and
// newSubtitlePoll how often they are read meanwhile.
var newSubtitleWait, newSubtitlePoll = 20 * time.Second, time.Second

// maxSubtitleID bounds a subtitle id sent back to be fetched.
const maxSubtitleID = 8 << 10

type remoteSubJSON struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Provider  string `json:"provider"`
	Format    string `json:"format"`
	Downloads int    `json:"downloads"`
	HashMatch bool   `json:"hashMatch"`
}

// subsResultsView is a subtitle search's answer on a movie or show page.
type subsResultsView struct {
	Lang, ID string
	Results  []jellyfin.RemoteSubtitle
	Error    string
	SubLang  string // the language searched in: bg or en
}

// wantsJSON tells the player's requests (JSON) from the pages' (HTML).
func wantsJSON(c *gin.Context) bool {
	return strings.Contains(c.GetHeader("Accept"), "application/json")
}

// subtitleItem reads the movie or episode a subtitle request is for and
// answers the request itself when there is none.
func (h *web) subtitleItem(c *gin.Context) (jellyfin.Item, string, bool) {
	id := c.Param("id")
	if !itemID.MatchString(id) {
		c.Status(http.StatusNotFound)
		return jellyfin.Item{}, "", false
	}
	it, err := h.d.Catalog.Item(c.Request.Context(), id)
	if isNotFound(err) {
		c.Status(http.StatusNotFound)
		return it, "", false
	}
	if err != nil {
		log.Printf("subtitles for %s: %v", id, err)
		c.Status(http.StatusBadGateway)
		return it, "", false
	}
	_, back, ok := subtitlePage(it)
	if !ok {
		c.String(http.StatusBadRequest, "subtitles are for a movie or an episode")
		return it, "", false
	}
	return it, back, true
}

// searchSubtitles lists the subtitles the subtitle sites have for a movie
// or episode in ?lang (bg or en).
func (h *web) searchSubtitles(c *gin.Context) {
	l := lang(c)
	it, _, ok := h.subtitleItem(c)
	if !ok {
		return
	}
	code, ok := searchLangs[c.Query("lang")]
	if !ok {
		c.String(http.StatusBadRequest, "lang is bg or en")
		return
	}
	subs, err := h.d.Library.SearchSubtitles(c.Request.Context(), it.ID, code)
	if err != nil {
		log.Printf("subtitle search %s: %v", it.ID, err)
	}
	c.Header("Cache-Control", "no-store")
	if wantsJSON(c) {
		if err != nil {
			c.JSON(http.StatusBadGateway, gin.H{"error": i18n.T(l, "subs.search_error")})
			return
		}
		out := make([]remoteSubJSON, 0, len(subs))
		for _, s := range subs {
			out = append(out, remoteSubJSON{s.ID, s.Name, s.Provider, s.Format, s.Downloads, s.HashMatch})
		}
		c.JSON(http.StatusOK, out)
		return
	}
	v := subsResultsView{Lang: l, ID: it.ID, Results: subs, SubLang: c.Query("lang")}
	if err != nil {
		v.Error = i18n.T(l, "subs.search_error")
	}
	h.fragment(c, http.StatusOK, "media/subs-results", v)
}

// useSubtitle fetches a subtitle a search found (form: sub, and lang, the
// language searched in) and keeps it with the video as an upload is kept:
// Jellyfin can't, the library being read-only for it. Then it waits for
// the subtitle to show among the item's tracks. The player gets the new
// track's index (null if it hasn't shown yet); a page goes back to where
// its subtitles are added, saying they were.
func (h *web) useSubtitle(c *gin.Context) {
	l := lang(c)
	ctx := c.Request.Context()
	it, back, ok := h.subtitleItem(c)
	if !ok {
		return
	}
	kind, _, _ := subtitlePage(it)
	sub, subLang := c.PostForm("sub"), c.PostForm("lang")
	// Subbuzz's ids carry the whole download address (600+ bytes).
	if sub == "" || len(sub) > maxSubtitleID || searchLangs[subLang] == "" {
		c.String(http.StatusBadRequest, "sub or lang missing")
		return
	}
	fail := func(key string) {
		msg := i18n.T(l, key)
		if wantsJSON(c) {
			c.JSON(http.StatusBadGateway, gin.H{"error": msg})
		} else {
			h.fragment(c, http.StatusOK, "media/subs-results", subsResultsView{Lang: l, ID: it.ID, Error: msg})
		}
	}
	rel, ok := libraryPath(it.Path)
	if !ok {
		fail("error.not_in_library")
		return
	}
	before, err := h.d.Player.Streams(ctx, it.ID)
	if err != nil {
		log.Printf("tracks of %s: %v", it.ID, err)
	}
	data, ext, err := h.d.Library.FetchSubtitle(ctx, sub)
	if err != nil {
		log.Printf("subtitle fetch for %s: %v", it.ID, err)
		fail("subs.use_error")
		return
	}
	up := downloads.Upload{Name: "subtitle." + ext, Lang: subLang, Data: data}
	if err := h.d.Downloads.LibrarySubtitle(ctx, rel, kind, []downloads.Upload{up}); err != nil {
		log.Printf("subtitle for %s: %v", it.ID, err)
		fail("subs.use_error")
		return
	}
	if err := h.d.Library.RefreshItem(ctx, it.ID); err != nil {
		log.Printf("refresh %s: %v", it.ID, err)
	}
	if wantsJSON(c) {
		c.JSON(http.StatusOK, gin.H{"sub": h.waitNewSubtitle(ctx, it.ID, before.Subtitles)})
		return
	}
	c.Header("HX-Redirect", back+"?subs=1")
	c.Status(http.StatusNoContent)
}

// waitNewSubtitle waits for a subtitle track that wasn't among before and
// gives its index, or nil if none came in time.
func (h *web) waitNewSubtitle(ctx context.Context, id string, before []jellyfin.Track) *int {
	had := map[int]bool{}
	for _, t := range before {
		had[t.Index] = true
	}
	deadline := time.Now().Add(newSubtitleWait)
	for {
		if tr, err := h.d.Player.Streams(ctx, id); err == nil {
			for _, t := range tr.Subtitles {
				if !had[t.Index] && !t.Image {
					i := t.Index
					return &i
				}
			}
		}
		if time.Now().After(deadline) {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(newSubtitlePoll):
		}
	}
}
