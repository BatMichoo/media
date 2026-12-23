package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"strconv"
	"strings"

	"github.com/BatMichoo/media/internal/i18n"
	"github.com/BatMichoo/media/internal/jellyfin"
	"github.com/BatMichoo/media/internal/watching"
	"github.com/gin-gonic/gin"
)

// registerPlayer adds the player's routes.
func (h *web) registerPlayer(g *gin.RouterGroup) {
	g.GET("/watch/:id", h.watch)
	g.POST("/play/:id", h.play)
	g.GET("/play/:id/stats", h.playStats)
	g.POST("/progress", h.progress)
	g.POST("/progress/reset", h.resetProgress)
	g.POST("/prefs", h.prefs)
}

type partView struct {
	ID       string  `json:"id"`
	Duration float64 `json:"duration"`
}

type watchView struct {
	Lang, Item, Series, Title, Back string
	Parts                           string // JSON list of partView
	Part                            int
	Start                           float64
	Labels                          string // JSON of the player's texts
	SubSize                         int    // subtitle size, percent
	// Still downloading (Watch now): the download and the video's library
	// path, so the player stays behind what has arrived.
	Download, DownloadPath string

	// What's playing, shown under the player.
	Episode     bool          // an episode (else a movie)
	Heading     string        // the movie's title, or the show's
	Year        int           // movies: 0 = unknown
	EpisodeName string        // episodes
	SeasonNo    int           // episodes: 0 = specials / unknown
	EpisodeNo   int           // episodes
	Overview    string        //
	Episodes    []episodeView // the rest of an episode's season, in order
	CurrentID   string        // the item playing
}

var playerLabels = []string{"player.play", "player.pause", "player.back10", "player.forward10",
	"player.subtitles", "player.audio", "player.off", "player.fullscreen", "player.error", "player.waiting_download",
	"player.mute", "player.unmute", "player.settings", "player.exitFullscreen",
	"player.searching", "player.adding", "player.sub_pending", "lang.bg", "lang.en",
	"subs.none", "subs.search_error", "subs.use_error", "subs.made_for_file"}

func (h *web) watch(c *gin.Context) {
	ctx := c.Request.Context()
	l := lang(c)
	it, err := h.d.Catalog.Item(ctx, c.Param("id"))
	if isNotFound(err) {
		h.notFound(c)
		return
	}
	if err != nil {
		h.unavailable(c, err)
		return
	}
	v := watchView{Lang: l, Item: it.ID, Title: it.DisplayTitle(), Back: "/",
		Heading: it.DisplayTitle(), Year: it.Year, Overview: it.Overview, CurrentID: it.ID}
	if v.Year != 0 && strings.HasSuffix(v.Heading, fmt.Sprintf("(%d)", v.Year)) {
		v.Year = 0 // the title already says it
	}
	parts := []partView{{ID: it.ID, Duration: it.RunTimeSeconds}}
	switch it.Type {
	case jellyfin.TypeMovie:
		v.Back = "/movies/" + it.ID
		if ps, err := h.d.Catalog.Parts(ctx, it.ID); err == nil && len(ps) > 0 {
			parts = parts[:0]
			for _, p := range ps {
				parts = append(parts, partView{ID: p.ID, Duration: p.RunTimeSeconds})
			}
		}
	case jellyfin.TypeEpisode:
		v.Series = it.SeriesID
		v.Title = it.ShowTitle() + " · " + it.Name
		if it.SeriesID != "" {
			v.Back = "/shows/" + it.SeriesID
		}
		v.Episode, v.Heading, v.EpisodeName = true, it.ShowTitle(), it.Name
		v.SeasonNo, v.EpisodeNo, v.Year = it.ParentIndex, it.Index, 0
		v.Episodes = h.seasonEpisodes(c, it)
	}
	if p, ok, err := h.d.Watching.Get(ctx, CurrentUser(c).ID, it.ID); err == nil && ok && !p.Finished && p.Part < len(parts) {
		v.Part, v.Start = p.Part, p.Position
	}
	if s := c.Query("part"); s != "" {
		if n, err := strconv.Atoi(s); err == nil && n >= 0 && n < len(parts) {
			v.Part, v.Start = n, 0
		}
	}
	if hash, rel, ok := h.stillDownloading(ctx, it.Path); ok {
		v.Download, v.DownloadPath = hash, rel
	}
	v.SubSize = watching.DefaultSubtitleSize
	if p, err := h.d.Watching.Prefs(ctx, CurrentUser(c).ID); err != nil {
		log.Printf("prefs: %v", err)
	} else if p.SubtitleSize != 0 {
		v.SubSize = p.SubtitleSize
	}
	b, _ := json.Marshal(parts)
	v.Parts = string(b)
	labels := map[string]string{}
	for _, k := range playerLabels {
		labels[strings.TrimPrefix(k, "player.")] = i18n.T(l, k)
	}
	b, _ = json.Marshal(labels)
	v.Labels = string(b)
	h.renderTitled(c, http.StatusOK, "media/watch", v.Title, v)
}

type trackJSON struct {
	Index int     `json:"index"`
	Label string  `json:"label"`
	Lang  string  `json:"lang"`
	Image bool    `json:"image"`
	URL   *string `json:"url"`
}

type playResponse struct {
	URL           string      `json:"url"`
	Direct        bool        `json:"direct"`
	PlaySessionID string      `json:"playSessionId"`
	MediaSourceID string      `json:"mediaSourceId"`
	Duration      float64     `json:"duration"`
	Subtitles     []trackJSON `json:"subtitles"`
	AudioTracks   []trackJSON `json:"audioTracks"`
	Sub           *int        `json:"sub"`
	Audio         *int        `json:"audio"`
	Info          sourceJSON  `json:"info"`
}

// sourceJSON is the file being played, for the player's stats.
type sourceJSON struct {
	Container    string   `json:"container"`
	Bitrate      int      `json:"bitrate"`
	VideoCodec   string   `json:"videoCodec"`
	Width        int      `json:"width"`
	Height       int      `json:"height"`
	FPS          float64  `json:"fps"`
	VideoRange   string   `json:"videoRange"`
	VideoBitrate int      `json:"videoBitrate"`
	Reasons      []string `json:"reasons"`
}

// transcodeJSON is Jellyfin's conversion as it goes, for the player's stats.
type transcodeJSON struct {
	Active      bool     `json:"active"`
	VideoDirect bool     `json:"videoDirect"`
	AudioDirect bool     `json:"audioDirect"`
	VideoCodec  string   `json:"videoCodec"`
	AudioCodec  string   `json:"audioCodec"`
	HWAccel     string   `json:"hwAccel"`
	FPS         float64  `json:"fps"`
	Completion  float64  `json:"completion"`
	Bitrate     int      `json:"bitrate"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	Reasons     []string `json:"reasons"`
}

// play answers how to play one part in this browser. Without "audio" or
// "sub" in the request, the person's languages pick them; null means
// none (subtitles off, Jellyfin's default audio).
func (h *web) play(c *gin.Context) {
	ctx := c.Request.Context()
	l := lang(c)
	id := c.Param("id")
	if !itemID.MatchString(id) {
		c.Status(http.StatusNotFound)
		return
	}
	bad := func() { c.JSON(http.StatusBadRequest, gin.H{"error": i18n.T(l, "error.generic")}) }
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, 64<<10)).Decode(&raw); err != nil {
		bad()
		return
	}
	var caps struct {
		Containers  []string `json:"containers"`
		VideoCodecs []string `json:"videoCodecs"`
		AudioCodecs []string `json:"audioCodecs"`
		HLS         bool     `json:"hls"`
		HDR         bool     `json:"hdr"`
	}
	var start float64
	if v, ok := raw["caps"]; ok && json.Unmarshal(v, &caps) != nil {
		bad()
		return
	}
	if v, ok := raw["start"]; ok && json.Unmarshal(v, &start) != nil {
		bad()
		return
	}
	jc := jellyfin.Caps{Containers: caps.Containers, VideoCodecs: caps.VideoCodecs, AudioCodecs: caps.AudioCodecs, HLS: caps.HLS, HDR: caps.HDR}
	audio, audioGiven, err1 := optionalIndex(raw, "audio")
	sub, subGiven, err2 := optionalIndex(raw, "sub")
	if err1 != nil || err2 != nil || start < 0 {
		bad()
		return
	}

	// The item's tracks, from a plain read: they fill in what wasn't
	// given from the person's languages, and say whether the audio is
	// the file's default. Jellyfin is then asked to play once.
	tr, err := h.d.Player.Streams(ctx, id)
	if err != nil {
		log.Printf("play %s: %v", id, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": i18n.T(l, "player.error")})
		return
	}
	subs, auds := tr.Subtitles, tr.Audio
	burn := sub
	if !audioGiven || !subGiven {
		prefs, perr := h.d.Watching.Prefs(ctx, CurrentUser(c).ID)
		if perr != nil {
			log.Printf("prefs: %v", perr)
		}
		pSub, pAud := watching.PickTracks(prefs, subs, auds)
		if !subGiven {
			sub = pSub
			// Text subtitles come as their own file; only picture ones
			// are asked of Jellyfin, to burn in.
			burn = nil
			if isImage(sub, subs) {
				burn = sub
			}
		}
		if !audioGiven {
			audio = pAud
		}
	}
	// The file as it is plays its default audio track in a browser, so
	// another track can't come by direct play.
	src, err := h.d.Player.Play(ctx, id, jc, jellyfin.PlayOptions{
		MediaSourceID: tr.MediaSourceID, Audio: audio, Sub: burn, Start: start,
		DirectPlay: !notDefault(audio, auds),
	})
	if err != nil {
		log.Printf("play %s: %v", id, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": i18n.T(l, "player.error")})
		return
	}
	if err := h.d.Player.Report(ctx, "start", id, src.MediaSourceID, src.PlaySessionID, start); err != nil {
		log.Printf("report start: %v", err)
	}
	resp := playResponse{URL: StreamURL(src.URL), Direct: src.Direct, PlaySessionID: src.PlaySessionID,
		MediaSourceID: src.MediaSourceID, Duration: src.DurationSeconds, Sub: sub, Audio: audio,
		Subtitles: []trackJSON{}, AudioTracks: []trackJSON{}, Info: sourceView(src.Info)}
	for _, t := range src.Subtitles {
		tj := trackJSON{Index: t.Index, Label: t.Label, Lang: t.Lang, Image: t.Image}
		if !t.Image {
			u := fmt.Sprintf("/stream/Videos/%s/%s/Subtitles/%d/0/Stream.vtt", id, src.MediaSourceID, t.Index)
			tj.URL = &u
		}
		resp.Subtitles = append(resp.Subtitles, tj)
	}
	for _, t := range src.Audio {
		resp.AudioTracks = append(resp.AudioTracks, trackJSON{Index: t.Index, Label: t.Label, Lang: t.Lang})
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, resp)
}

func sourceView(i jellyfin.SourceInfo) sourceJSON {
	reasons := i.Reasons
	if reasons == nil {
		reasons = []string{}
	}
	return sourceJSON{Container: i.Container, Bitrate: i.Bitrate, VideoCodec: i.VideoCodec, Width: i.Width,
		Height: i.Height, FPS: i.FPS, VideoRange: i.VideoRange, VideoBitrate: i.VideoBitrate, Reasons: reasons}
}

// playStats answers how Jellyfin's conversion of a playing part is going
// (?ms= its media source); active is false when it isn't being converted.
func (h *web) playStats(c *gin.Context) {
	id, ms := c.Param("id"), c.Query("ms")
	if !itemID.MatchString(id) || (ms != "" && !itemID.MatchString(ms)) {
		c.Status(http.StatusNotFound)
		return
	}
	t, ok, err := h.d.Player.Transcode(c.Request.Context(), id, ms)
	if err != nil {
		log.Printf("transcode stats %s: %v", id, err)
		c.JSON(http.StatusBadGateway, gin.H{"error": i18n.T(lang(c), "error.generic")})
		return
	}
	c.Header("Cache-Control", "no-store")
	if !ok {
		c.JSON(http.StatusOK, transcodeJSON{Reasons: []string{}})
		return
	}
	reasons := t.Reasons
	if reasons == nil {
		reasons = []string{}
	}
	c.JSON(http.StatusOK, transcodeJSON{Active: true, VideoDirect: t.VideoDirect, AudioDirect: t.AudioDirect,
		VideoCodec: t.VideoCodec, AudioCodec: t.AudioCodec, HWAccel: t.HWAccel, FPS: t.FPS,
		Completion: t.Completion, Bitrate: t.Bitrate, Width: t.Width, Height: t.Height, Reasons: reasons})
}

// optionalIndex reads a track index that may be missing (given=false),
// null (nil) or a number.
func optionalIndex(raw map[string]json.RawMessage, key string) (idx *int, given bool, err error) {
	v, ok := raw[key]
	if !ok {
		return nil, false, nil
	}
	if string(v) == "null" {
		return nil, true, nil
	}
	var n int
	if err := json.Unmarshal(v, &n); err != nil {
		return nil, true, err
	}
	return &n, true, nil
}

// isImage reports whether sub is a picture subtitle track (burned in by
// Jellyfin); text ones come as their own file.
func isImage(sub *int, tracks []jellyfin.Track) bool {
	if sub == nil {
		return false
	}
	for _, t := range tracks {
		if t.Index == *sub {
			return t.Image
		}
	}
	return false
}

// notDefault reports whether an audio choice is another track than the
// file's default: the one marked default, else the first.
func notDefault(audio *int, tracks []jellyfin.Track) bool {
	if audio == nil || len(tracks) == 0 {
		return false
	}
	for _, t := range tracks {
		if t.Default {
			return t.Index != *audio
		}
	}
	return tracks[0].Index != *audio
}

// resetProgress is the player's "Start over": the item's progress is
// forgotten.
func (h *web) resetProgress(c *gin.Context) {
	item := c.PostForm("item")
	if !itemID.MatchString(item) {
		c.Status(http.StatusBadRequest)
		return
	}
	if err := h.d.Watching.Reset(c.Request.Context(), CurrentUser(c).ID, item); err != nil {
		log.Printf("reset progress: %v", err)
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Status(http.StatusNoContent)
}

func (h *web) progress(c *gin.Context) {
	ctx := c.Request.Context()
	item, series := c.PostForm("item"), c.PostForm("series")
	part, err1 := strconv.Atoi(c.PostForm("part"))
	pos, err2 := strconv.ParseFloat(c.PostForm("position"), 64)
	var durations []float64
	var err3 error
	for _, s := range strings.Split(c.PostForm("durations"), ",") {
		d, err := strconv.ParseFloat(strings.TrimSpace(s), 64)
		if err != nil {
			err3 = err
			break
		}
		durations = append(durations, d)
	}
	finite := func(x float64) bool { return !math.IsNaN(x) && !math.IsInf(x, 0) && x >= 0 }
	ok := finite(pos)
	for _, d := range durations {
		ok = ok && finite(d)
	}
	if !ok || !itemID.MatchString(item) || (series != "" && !itemID.MatchString(series)) || err1 != nil || err2 != nil || err3 != nil {
		c.Status(http.StatusBadRequest)
		return
	}
	if _, err := h.d.Watching.Save(ctx, CurrentUser(c).ID, watching.SaveInput{
		ItemID: item, SeriesID: series, Part: part, Position: pos, PartDurations: durations,
	}); err != nil {
		log.Printf("save progress: %v", err)
		c.Status(http.StatusBadRequest)
		return
	}
	event := "progress"
	if c.PostForm("event") == "stop" {
		event = "stopped"
	}
	if ps := c.PostForm("playSessionId"); ps != "" {
		// Jellyfin knows the session by the part being played; the player
		// sends that part's id with its own session.
		reportItem := c.PostForm("partItem")
		if !itemID.MatchString(reportItem) {
			reportItem = item
		}
		if err := h.d.Player.Report(ctx, event, reportItem, c.PostForm("mediaSourceId"), ps, pos); err != nil {
			log.Printf("report %s: %v", event, err)
		}
	}
	c.Status(http.StatusNoContent)
}

func (h *web) prefs(c *gin.Context) {
	var sub, aud *string
	var size *int
	if v, ok := c.GetPostForm("subtitle_lang"); ok {
		sub = &v
	}
	if v, ok := c.GetPostForm("audio_lang"); ok {
		aud = &v
	}
	if v, ok := c.GetPostForm("subtitle_size"); ok {
		n, err := strconv.Atoi(v)
		if err != nil || !watching.ValidSubtitleSize(n) {
			c.Status(http.StatusBadRequest)
			return
		}
		size = &n
	}
	if sub == nil && aud == nil && size == nil {
		c.Status(http.StatusBadRequest)
		return
	}
	if err := h.d.Watching.SetPrefs(c.Request.Context(), CurrentUser(c).ID, sub, aud, size); err != nil {
		log.Printf("prefs: %v", err)
		c.Status(http.StatusInternalServerError)
		return
	}
	c.Status(http.StatusNoContent)
}

// seasonEpisodes are the episodes of an episode's season with the person's
// marks, for the list under the player; nil when unknown.
func (h *web) seasonEpisodes(c *gin.Context, it jellyfin.Item) []episodeView {
	if it.SeriesID == "" || it.ParentIndex <= 0 {
		return nil
	}
	ctx := c.Request.Context()
	all, err := h.d.Catalog.Episodes(ctx, it.SeriesID)
	if err != nil {
		log.Printf("season episodes: %v", err)
		return nil
	}
	var eps []jellyfin.Item
	ids := []string{}
	for _, e := range all {
		if e.ParentIndex == it.ParentIndex {
			eps = append(eps, e)
			ids = append(ids, e.ID)
		}
	}
	prog, err := h.d.Watching.Many(ctx, CurrentUser(c).ID, ids)
	if err != nil {
		log.Printf("season progress: %v", err)
	}
	out := make([]episodeView, 0, len(eps))
	for _, e := range eps {
		out = append(out, episodeViewOf(e, prog))
	}
	return out
}
