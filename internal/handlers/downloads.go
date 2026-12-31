package handlers

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"math"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/BatMichoo/media/internal/model"

	"github.com/BatMichoo/media/internal/downloads"
	"github.com/BatMichoo/media/internal/i18n"
	"github.com/BatMichoo/media/internal/subtitles"
	"github.com/BatMichoo/theme"
	"github.com/gin-gonic/gin"
)

// Upload limits for the Add page. Messages about them take their numbers
// from here (limitArgs), never from the i18n files.
const (
	maxTorrent   = 3 << 20  // one .torrent, or all of a batch together
	maxSubsTotal = 20 << 20 // all subtitle files of one request together
	maxBatch     = 50       // .torrent files in one request
)

// mb is a byte limit in whole MB.
func mb(n int) int { return n >> 20 }

// limitArgs are the numbers a limit message is filled with, after the
// error's Arg when the message has a place for it.
var limitArgs = map[string][]any{
	"error.too_big":            {mb(maxTorrent)},
	"error.sub_size":           {mb(subtitles.MaxSize)},
	"error.sub_count":          {downloads.MaxUploads},
	"error.batch_count":        {maxBatch},
	"error.request_too_big":    {mb(maxTorrent), mb(maxSubsTotal)},
	"error.batch_torrents_big": {mb(maxTorrent)},
}

// addForm is what the Add page shows (again, after an error).
type addForm struct {
	Lang                      string
	Magnet, Kind, Title, Year string
	Error                     string
	Added                     int      // added in a batch that had failures
	Failed                    []string // "<file name>: <reason>", one per torrent not added
}

// getAdd shows the Add page; ?kind=series (from Shows) starts it on a
// show, anything else on a movie.
func (h *web) getAdd(c *gin.Context) {
	kind := model.KindMovie
	if k := model.Kind(c.Query("kind")); k.Valid() {
		kind = k
	}
	h.render(c, http.StatusOK, "media/add", "add.title", addForm{Lang: lang(c), Kind: string(kind)})
}

// errorText is the translated message for a service error.
func errorText(l string, err error) string {
	var in *downloads.InvalidError
	if errors.As(err, &in) {
		msg := i18n.T(l, in.Key)
		var args []any
		// Some callers always pass a file name; only a message with a
		// place for it (%s, or %[1]s before a number) takes it.
		if in.Arg != "" && (strings.Contains(msg, "%s") || strings.Contains(msg, "%[1]s")) {
			args = append(args, in.Arg)
		}
		args = append(args, limitArgs[in.Key]...)
		if len(args) == 0 {
			return msg
		}
		return fmt.Sprintf(msg, args...)
	}
	log.Printf("downloads: %v", err)
	return i18n.T(l, "error.generic")
}

// parseYear reads an optional year field: "" is 0.
func parseYear(s string) (int, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, true
	}
	y, err := strconv.Atoi(s)
	return y, err == nil
}

func (h *web) postAdd(c *gin.Context) {
	l := lang(c)
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxTorrent+maxSubsTotal+64<<10)
	f := addForm{Lang: l, Magnet: strings.TrimSpace(c.PostForm("magnet")), Kind: c.PostForm("kind"),
		Title: c.PostForm("title"), Year: c.PostForm("year")}
	fail := func(status int, msg string) {
		f.Error = msg
		h.render(c, status, "media/add", "add.title", f)
	}
	if c.Request.MultipartForm == nil && c.ContentType() == "multipart/form-data" {
		// Over the body limit, so the form couldn't be read.
		fail(http.StatusRequestEntityTooLarge, errorText(l, &downloads.InvalidError{Key: "error.request_too_big"}))
		return
	}
	if subtitleBytes(c) > maxSubsTotal {
		fail(http.StatusRequestEntityTooLarge, errorText(l, &downloads.InvalidError{Key: "error.request_too_big"}))
		return
	}
	parts := fileParts(c, "torrent")
	if len(parts) > 1 {
		h.addBatch(c, &f, parts, fail)
		return
	}
	var file []byte
	if len(parts) == 1 {
		var err error
		if file, err = readTorrent(parts[0]); err != nil {
			if errors.Is(err, downloads.ErrInvalid) {
				fail(http.StatusRequestEntityTooLarge, errorText(l, err))
			} else {
				fail(http.StatusBadRequest, i18n.T(l, "error.generic"))
			}
			return
		}
	}
	year, ok := parseYear(f.Year)
	if !ok {
		fail(http.StatusUnprocessableEntity, i18n.T(l, "error.year"))
		return
	}
	subs, err := uploads(c, "subtitles", c.PostForm("subtitle_lang"))
	if err != nil {
		fail(http.StatusUnprocessableEntity, errorText(l, err))
		return
	}
	_, _, err = h.d.Downloads.Add(c.Request.Context(), CurrentUser(c),
		downloads.AddInput{Magnet: f.Magnet, File: file, Kind: model.Kind(f.Kind), Title: f.Title, Year: year, Subtitles: subs})
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, downloads.ErrInvalid) {
			status = http.StatusUnprocessableEntity
		}
		fail(status, errorText(l, err))
		return
	}
	c.Redirect(http.StatusSeeOther, "/downloads")
}

// addBatch adds each of several .torrent files as its own download, all
// with the form's kind, title and year. The i-th file's subtitles come
// from field subtitles_<i>. Whatever can't be added is listed by file
// name; the rest still is.
func (h *web) addBatch(c *gin.Context, f *addForm, parts []*multipart.FileHeader, fail func(int, string)) {
	l := f.Lang
	refuse := func(key string) {
		fail(http.StatusUnprocessableEntity, errorText(l, &downloads.InvalidError{Key: key}))
	}
	year, ok := parseYear(f.Year)
	var total int64
	for _, fh := range parts {
		total += fh.Size
	}
	switch {
	case !ok:
		refuse("error.year")
		return
	case f.Magnet != "":
		refuse("error.source")
		return
	case len(parts) > maxBatch:
		refuse("error.batch_count")
		return
	case total > maxTorrent:
		refuse("error.batch_torrents_big")
		return
	case len(fileParts(c, "subtitles")) > 0:
		refuse("error.batch_subs")
		return
	}
	kind := model.Kind(f.Kind)
	subLang := c.PostForm("subtitle_lang")
	for i, fh := range parts {
		err := func() error {
			file, err := readTorrent(fh)
			if err != nil {
				return err
			}
			subs, err := uploads(c, fmt.Sprintf("subtitles_%d", i), subLang)
			if err != nil {
				return err
			}
			_, _, err = h.d.Downloads.Add(c.Request.Context(), CurrentUser(c), downloads.AddInput{File: file, Kind: kind,
				Title: f.Title, Year: year, Subtitles: withEpisode(kind, fh.Filename, subs)})
			return err
		}()
		if err != nil {
			f.Failed = append(f.Failed, fh.Filename+": "+errorText(l, err))
			continue
		}
		f.Added++
	}
	if len(f.Failed) == 0 {
		c.Redirect(http.StatusSeeOther, "/downloads")
		return
	}
	status := http.StatusOK
	if f.Added == 0 {
		status = http.StatusUnprocessableEntity
	}
	h.render(c, status, "media/add", "add.title", *f)
}

// fileParts are the files sent in a form field, in order, leaving out
// parts for an input left empty.
func fileParts(c *gin.Context, field string) []*multipart.FileHeader {
	if c.Request.MultipartForm == nil {
		return nil
	}
	var out []*multipart.FileHeader
	for _, fh := range c.Request.MultipartForm.File[field] {
		if fh.Filename == "" && fh.Size == 0 {
			continue
		}
		out = append(out, fh)
	}
	return out
}

// subtitleBytes is the size of every file sent except the .torrent files.
func subtitleBytes(c *gin.Context) int64 {
	if c.Request.MultipartForm == nil {
		return 0
	}
	var n int64
	for field, fhs := range c.Request.MultipartForm.File {
		if field == "torrent" {
			continue
		}
		for _, fh := range fhs {
			n += fh.Size
		}
	}
	return n
}

// readTorrent is a sent .torrent file's bytes; an error.too_big
// InvalidError over maxTorrent.
func readTorrent(fh *multipart.FileHeader) ([]byte, error) {
	if fh.Size > maxTorrent {
		return nil, &downloads.InvalidError{Key: "error.too_big"}
	}
	r, err := fh.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	return io.ReadAll(io.LimitReader(r, maxTorrent))
}

// withEpisode gives a series' subtitles without an episode code in their
// name the code in the name of the .torrent file they came with, so a
// "bulgarian.srt" sent next to "Show.S01E02.torrent" is for S01E02.
func withEpisode(kind model.Kind, torrentName string, ups []downloads.Upload) []downloads.Upload {
	if kind != model.KindSeries {
		return ups
	}
	code, ok := subtitles.EpisodeCode(torrentName)
	if !ok {
		return ups
	}
	for i, up := range ups {
		if _, has := subtitles.EpisodeCode(up.Name); !has {
			ups[i].Name = code + " " + up.Name
		}
	}
	return ups
}

// downloadRow is one download as the list shows it.
type downloadRow struct {
	downloads.Download
	Lang string
}

// Label is "Title (Year)" or "Title".
func (d downloadRow) Label() string {
	if d.Year > 0 {
		return fmt.Sprintf("%s (%d)", d.Title, d.Year)
	}
	return d.Title
}

// ShowStats is true while Transmission is downloading or seeding it.
func (d downloadRow) ShowStats() bool { return d.Live && d.Active() }

// UpText is "↑ 410 kB/s · 1.3 GB up · ratio 0.26".
func (d downloadRow) UpText() string {
	ratio := fmt.Sprintf("%.2f", d.Ratio)
	if math.IsInf(d.Ratio, 1) {
		ratio = "∞"
	}
	return fmt.Sprintf(i18n.T(d.Lang, "downloads.up"), rateWords(d.RateUpload), sizeWords(d.Uploaded), ratio)
}

// plural is key, or key+".one" when n is 1.
func plural(l, key string, n int) string {
	if n == 1 {
		key += ".one"
	}
	return i18n.T(l, key)
}

// PeersText is "12 of 45 peers, 8 sending" ("12 peers, 8 sending" when no
// tracker knows the seeders).
func (d downloadRow) PeersText() string {
	if d.Seeders >= 0 {
		return fmt.Sprintf(plural(d.Lang, "downloads.peers_of", d.Seeders), d.Peers, d.Seeders, d.PeersSending)
	}
	return fmt.Sprintf(plural(d.Lang, "downloads.peers", d.Peers), d.Peers, d.PeersSending)
}

// StuckText says why a download isn't moving (see downloads.Download.Stuck).
func (d downloadRow) StuckText() string {
	l := d.Lang
	switch d.Stuck {
	case downloads.StuckQueued:
		return fmt.Sprintf(i18n.T(l, "stuck.queued"), d.QueuePos)
	case downloads.StuckTracker:
		return fmt.Sprintf(i18n.T(l, "stuck.tracker"), d.TrackerError)
	case downloads.StuckNoPeers:
		text := i18n.T(l, "stuck.no_peers")
		if d.Seeders >= 0 {
			text = fmt.Sprintf(plural(l, "stuck.no_peers_seeders", d.Seeders), d.Seeders)
		}
		if d.PortClosed && d.Port > 0 {
			text += ". " + fmt.Sprintf(i18n.T(l, "stuck.port_closed"), d.Port)
		}
		return text
	case downloads.StuckInOrder, downloads.StuckNotSending:
		return fmt.Sprintf(plural(l, "stuck.not_sending", d.Peers), d.Peers)
	}
	return ""
}

type downloadsView struct {
	Lang        string
	Rows        []downloadRow
	Unreachable bool
	LinkProblem string
	Toast       *theme.Toast
	WatchWait   bool // Watch now gave up waiting for Jellyfin
}

func (h *web) downloadsData(c *gin.Context) downloadsView {
	l := lang(c)
	v := downloadsView{Lang: l}
	list, err := h.d.Downloads.List(c.Request.Context())
	if err != nil {
		log.Printf("downloads: %v", err)
		v.Unreachable = true
	}
	for _, d := range list {
		v.Rows = append(v.Rows, downloadRow{Download: d, Lang: l})
	}
	if err := h.d.LinkProblem(); err != nil {
		v.LinkProblem = err.Error()
	}
	return v
}

func (h *web) downloads(c *gin.Context) {
	v := h.downloadsData(c)
	v.WatchWait = c.Query("watch") == "wait"
	h.render(c, http.StatusOK, "media/downloads", "downloads.title", v)
}

func (h *web) downloadsList(c *gin.Context) {
	h.fragment(c, http.StatusOK, "media/downloads-list", h.downloadsData(c))
}

// find is the download named in the path (its record, no live stats).
func (h *web) find(c *gin.Context) (downloads.Download, bool) {
	d, err := h.d.Downloads.Get(c.Request.Context(), c.Param("hash"))
	if err != nil && !errors.Is(err, downloads.ErrNotFound) {
		log.Printf("download %s: %v", c.Param("hash"), err)
	}
	return d, err == nil
}

type editView struct {
	Lang, Hash, Kind, Title, Year, Error string
	Heading                              theme.SheetHeading
	Actions                              theme.SheetActions
}

func (h *web) editData(c *gin.Context, hash, kind, title, year, errText string) editView {
	l := lang(c)
	return editView{Lang: l, Hash: hash, Kind: kind, Title: title, Year: year, Error: errText,
		Heading: theme.SheetHeading{Title: i18n.T(l, "edit.title"), Lang: l},
		Actions: theme.SheetActions{Lang: l}}
}

func (h *web) getEdit(c *gin.Context) {
	d, ok := h.find(c)
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	year := ""
	if d.Year > 0 {
		year = strconv.Itoa(d.Year)
	}
	h.fragment(c, http.StatusOK, "media/edit-sheet", h.editData(c, d.Hash, string(d.Kind), d.Title, year, ""))
}

// sheetError shows a form again in the sheet, with its error.
func (h *web) sheetError(c *gin.Context, name string, data any) {
	c.Header("HX-Retarget", "#sheet")
	c.Header("HX-Reswap", "innerHTML")
	h.fragment(c, http.StatusOK, name, data)
}

// listWithToast answers with the refreshed list and a toast.
func (h *web) listWithToast(c *gin.Context, titleKey string) {
	v := h.downloadsData(c)
	v.Toast = &theme.Toast{Kind: theme.ToastSuccess, Title: i18n.T(v.Lang, titleKey), Lang: v.Lang}
	h.fragment(c, http.StatusOK, "media/downloads-list", v)
}

func (h *web) postEdit(c *gin.Context) {
	l := lang(c)
	hash, kind, title, yearText := c.Param("hash"), c.PostForm("kind"), c.PostForm("title"), c.PostForm("year")
	year, ok := parseYear(yearText)
	if !ok {
		h.sheetError(c, "media/edit-sheet", h.editData(c, hash, kind, title, yearText, i18n.T(l, "error.year")))
		return
	}
	err := h.d.Downloads.Edit(c.Request.Context(), hash, model.Kind(kind), title, year)
	switch {
	case errors.Is(err, downloads.ErrNotFound):
		c.Status(http.StatusNotFound)
		return
	case err != nil:
		h.sheetError(c, "media/edit-sheet", h.editData(c, hash, kind, title, yearText, errorText(l, err)))
		return
	}
	h.listWithToast(c, "toast.saved")
}

type removeView struct {
	Lang, Hash, Message string
	Heading             theme.SheetHeading
}

func (h *web) getRemove(c *gin.Context) {
	d, ok := h.find(c)
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	l := lang(c)
	h.fragment(c, http.StatusOK, "media/remove-sheet", removeView{Lang: l, Hash: d.Hash,
		Message: fmt.Sprintf(i18n.T(l, "remove.message"), downloadRow{Download: d}.Label()),
		Heading: theme.SheetHeading{Title: i18n.T(l, "remove.title"), Lang: l}})
}

func (h *web) postRemove(c *gin.Context) {
	err := h.d.Downloads.Remove(c.Request.Context(), c.Param("hash"), c.PostForm("delete_files") != "")
	if errors.Is(err, downloads.ErrNotFound) {
		c.Status(http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("remove: %v", err)
		v := h.downloadsData(c)
		v.Toast = &theme.Toast{Kind: theme.ToastError, Title: i18n.T(v.Lang, "error.generic"), Lang: v.Lang}
		h.fragment(c, http.StatusOK, "media/downloads-list", v)
		return
	}
	h.listWithToast(c, "toast.removed")
}

type seedView struct {
	Lang, Hash, Message string
	Heading             theme.SheetHeading
}

func (h *web) getSeed(c *gin.Context) {
	d, ok := h.find(c)
	if !ok {
		c.Status(http.StatusNotFound)
		return
	}
	l := lang(c)
	h.fragment(c, http.StatusOK, "media/seed-sheet", seedView{Lang: l, Hash: d.Hash,
		Message: fmt.Sprintf(i18n.T(l, "seed.message"), downloadRow{Download: d}.Label()),
		Heading: theme.SheetHeading{Title: i18n.T(l, "seed.title"), Lang: l}})
}

// seedLimits are the seeding times the Seed sheet offers; 0 = no limit.
var seedLimits = map[string]time.Duration{"24h": 24 * time.Hour, "72h": 72 * time.Hour, "none": 0}

func (h *web) postSeed(c *gin.Context) {
	limit, ok := seedLimits[c.PostForm("for")]
	if !ok {
		c.Status(http.StatusBadRequest)
		return
	}
	h.pauseOrResume(c, func(ctx context.Context, hash string) error { return h.d.Downloads.Seed(ctx, hash, limit) })
}

// pauseOrResume runs Pause, Resume, StartNow, AnyOrder, InOrder or Seed and answers with
// the refreshed list.
func (h *web) pauseOrResume(c *gin.Context, do func(ctx context.Context, hash string) error) {
	err := do(c.Request.Context(), c.Param("hash"))
	if errors.Is(err, downloads.ErrNotFound) {
		c.Status(http.StatusNotFound)
		return
	}
	v := h.downloadsData(c)
	if err != nil {
		log.Printf("%s: %v", c.FullPath(), err)
		v.Toast = &theme.Toast{Kind: theme.ToastError, Title: i18n.T(v.Lang, "error.generic"), Lang: v.Lang}
	}
	h.fragment(c, http.StatusOK, "media/downloads-list", v)
}

func (h *web) postPause(c *gin.Context)    { h.pauseOrResume(c, h.d.Downloads.Pause) }
func (h *web) postResume(c *gin.Context)   { h.pauseOrResume(c, h.d.Downloads.Resume) }
func (h *web) postStartNow(c *gin.Context) { h.pauseOrResume(c, h.d.Downloads.StartNow) }
func (h *web) postAnyOrder(c *gin.Context) { h.pauseOrResume(c, h.d.Downloads.AnyOrder) }
func (h *web) postInOrder(c *gin.Context)  { h.pauseOrResume(c, h.d.Downloads.InOrder) }

// uploads reads the subtitle files sent in a form field, all in one
// language; the downloads service checks them. A .zip or .rar stands for
// the subtitle files in it (subtitles.Unpack).
func uploads(c *gin.Context, field, lang string) ([]downloads.Upload, error) {
	if c.Request.MultipartForm == nil {
		return nil, nil
	}
	var out []downloads.Upload
	for _, fh := range c.Request.MultipartForm.File[field] {
		if fh.Filename == "" && fh.Size == 0 {
			continue // the field left empty
		}
		// Counted as it goes, so a request full of zips stops at the
		// limit rather than unpacking them all first.
		if len(out) >= downloads.MaxUploads {
			return nil, &downloads.InvalidError{Key: "error.sub_count"}
		}
		if fh.Size > subtitles.MaxSize {
			return nil, &downloads.InvalidError{Key: "error.sub_size", Arg: fh.Filename}
		}
		r, err := fh.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(r, subtitles.MaxSize+1))
		r.Close()
		if err != nil {
			return nil, err
		}
		if !subtitles.IsArchive(fh.Filename) {
			out = append(out, downloads.Upload{Name: fh.Filename, Lang: lang, Data: data})
			continue
		}
		entries, err := subtitles.Unpack(fh.Filename, data, downloads.MaxUploads-len(out))
		if err != nil {
			return nil, archiveError(fh.Filename, err)
		}
		for _, e := range entries {
			out = append(out, downloads.Upload{Name: e.Name, Lang: lang, Data: e.Data})
		}
	}
	return out, nil
}

// archiveError is the message for an archive (named archive) that can't
// be used.
func archiveError(archive string, err error) error {
	var entry *subtitles.EntryError
	switch {
	case errors.As(err, &entry) && errors.Is(err, subtitles.ErrSize):
		return &downloads.InvalidError{Key: "error.sub_size", Arg: entry.Name}
	case errors.Is(err, subtitles.ErrNoSubtitles):
		return &downloads.InvalidError{Key: "error.archive_empty", Arg: archive}
	case errors.Is(err, subtitles.ErrCount):
		return &downloads.InvalidError{Key: "error.sub_count"}
	}
	return &downloads.InvalidError{Key: "error.archive_bad", Arg: archive}
}

// ReasonText is why a download failed or what to know about it, in the
// page's language when the app wrote it ("" for nothing to say). Text
// from Transmission or the file system stays as it came.
func (d downloadRow) ReasonText() string {
	switch {
	case d.ReasonKey == "":
		return d.Reason
	case d.ReasonN > 0:
		return fmt.Sprintf(plural(d.Lang, d.ReasonKey, d.ReasonN), d.ReasonN)
	}
	return i18n.T(d.Lang, d.ReasonKey)
}
