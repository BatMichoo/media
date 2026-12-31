package handlers

import (
	"bytes"
	"fmt"
	"mime/multipart"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BatMichoo/media/internal/downloads"
	"github.com/BatMichoo/media/internal/i18n"
)

// namedFile is one file part of a test form.
type namedFile struct {
	Name string
	Data []byte
}

// multipartBatch is an Add form with many torrent parts (in order) and
// file parts under other field names.
func multipartBatch(t *testing.T, fields map[string]string, torrents []namedFile, files map[string][]namedFile) (*bytes.Buffer, string) {
	t.Helper()
	var b bytes.Buffer
	mw := multipart.NewWriter(&b)
	for k, v := range fields {
		require.NoError(t, mw.WriteField(k, v))
	}
	for _, f := range torrents {
		fw, err := mw.CreateFormFile("torrent", f.Name)
		require.NoError(t, err)
		_, _ = fw.Write(f.Data)
	}
	for field, fs := range files {
		for _, f := range fs {
			fw, err := mw.CreateFormFile(field, f.Name)
			require.NoError(t, err)
			_, _ = fw.Write(f.Data)
		}
	}
	require.NoError(t, mw.Close())
	return &b, mw.FormDataContentType()
}

// placeholder is a Sprintf verb in a message (%d, %s, %[2]d).
var placeholder = regexp.MustCompile(`%(\[\d+\])?[sd]`)

func TestLimitMessagesFromConstants(t *testing.T) {
	keys := []string{"error.too_big", "error.sub_size", "error.sub_count", "error.batch_count", "error.request_too_big", "error.batch_torrents_big"}
	for _, l := range []string{"en", "bg"} {
		for _, k := range keys {
			raw := i18n.T(l, k)
			assert.NotEqual(t, k, raw, "%s has %s", l, k)
			bare := placeholder.ReplaceAllString(raw, "")
			assert.False(t, strings.ContainsAny(bare, "0123456789"), "%s %s holds a digit", l, k)
		}
	}
	en := func(key, arg string) string { return errorText("en", &downloads.InvalidError{Key: key, Arg: arg}) }
	assert.Contains(t, en("error.too_big", ""), "3 MB")
	assert.Contains(t, en("error.sub_count", ""), "30")
	assert.Contains(t, en("error.batch_count", ""), "50")
	assert.Contains(t, en("error.request_too_big", ""), "3 MB")
	assert.Contains(t, en("error.request_too_big", ""), "20 MB")
	assert.Contains(t, en("error.batch_torrents_big", ""), "3 MB")
	s := en("error.sub_size", "a.srt")
	assert.Contains(t, s, "a.srt")
	assert.Contains(t, s, "2 MB")
	b := errorText("bg", &downloads.InvalidError{Key: "error.sub_size", Arg: "a.srt"})
	assert.Contains(t, b, "a.srt")
	assert.Contains(t, b, "2 MB")
	assert.NotContains(t, b, "%!", "no Sprintf mistakes")
}

// A subtitle page notice always carries the file name, even for a
// message with no place for it: the name is left out, the number kept.
func TestLimitMessageIgnoresUnusedName(t *testing.T) {
	s := errorText("en", &downloads.InvalidError{Key: "error.sub_count", Arg: "a.srt"})
	assert.Equal(t, "At most 30 subtitle files at once.", s)
	g := errorText("en", &downloads.InvalidError{Key: "error.generic", Arg: "a.srt"})
	assert.NotContains(t, g, "%!")
}

func TestAddTorrentTooBig(t *testing.T) {
	a := newApp(t)
	body, ct := multipartAdd(t, map[string]string{"kind": "movie", "title": "D", "year": "2020"}, bytes.Repeat([]byte("x"), 3<<20+1))
	w, doc := a.postMultipart(t, "/add", body, ct)
	assert.Equal(t, 413, w.Code)
	msg := strings.TrimSpace(doc.Find(".form-error").Text())
	assert.Equal(t, errorText("en", &downloads.InvalidError{Key: "error.too_big"}), msg)
	assert.Contains(t, msg, "3 MB")
	assert.Empty(t, a.dl.added)
}

func TestAddRequestTooBig(t *testing.T) {
	a := newApp(t)
	subs := make([]namedFile, 12) // 24 MB: over 3 + 20 MB and the slack
	for i := range subs {
		subs[i] = namedFile{Name: "a.srt", Data: bytes.Repeat([]byte("x"), 2<<20)}
	}
	body, ct := multipartBatch(t, map[string]string{"magnet": "magnet:?xt=1", "kind": "movie", "title": "D", "year": "2020"}, nil,
		map[string][]namedFile{"subtitles": subs})
	w, doc := a.postMultipart(t, "/add", body, ct)
	assert.Equal(t, 413, w.Code)
	assert.Equal(t, errorText("en", &downloads.InvalidError{Key: "error.request_too_big"}), strings.TrimSpace(doc.Find(".form-error").Text()))
	assert.Zero(t, len(a.dl.added))
}

func seriesFields() map[string]string {
	return map[string]string{"kind": "series", "title": "Show", "year": "2020", "subtitle_lang": "bg"}
}

func nf(name, data string) namedFile { return namedFile{Name: name, Data: []byte(data)} }

func TestAddBatch(t *testing.T) {
	a := newApp(t)
	body, ct := multipartBatch(t, seriesFields(), []namedFile{nf("Show.S01E01.torrent", "t1"), nf("Show.S01E02.torrent", "t2")},
		map[string][]namedFile{"subtitles_1": {nf("bulgarian.srt", "x")}})
	w, _ := a.postMultipart(t, "/add", body, ct)
	assert.Equal(t, 303, w.Code)
	assert.Equal(t, "/downloads", w.Header().Get("Location"))
	require.Len(t, a.dl.added, 2)
	assert.Equal(t, downloads.AddInput{File: []byte("t1"), Kind: "series", Title: "Show", Year: 2020}, a.dl.added[0])
	assert.Equal(t, []byte("t2"), a.dl.added[1].File)
	assert.Equal(t, []downloads.Upload{{Name: "S01E02 bulgarian.srt", Lang: "bg", Data: []byte("x")}}, a.dl.added[1].Subtitles)
}

// batchSubName is the name the one subtitle of a one-row-with-subs batch
// is added under.
func batchSubName(t *testing.T, fields map[string]string, torrent, sub string) string {
	t.Helper()
	a := newApp(t)
	body, ct := multipartBatch(t, fields, []namedFile{nf(torrent, "t1"), nf("other.torrent", "t2")},
		map[string][]namedFile{"subtitles_0": {nf(sub, "x")}})
	w, _ := a.postMultipart(t, "/add", body, ct)
	require.Equal(t, 303, w.Code)
	require.Len(t, a.dl.added, 2)
	require.Len(t, a.dl.added[0].Subtitles, 1)
	return a.dl.added[0].Subtitles[0].Name
}

func TestAddBatchKeepsCodedSubtitleName(t *testing.T) {
	assert.Equal(t, "a.S01E05.srt", batchSubName(t, seriesFields(), "Show.S01E01.torrent", "a.S01E05.srt"))
}

func TestAddBatchMovieNoCode(t *testing.T) {
	f := map[string]string{"kind": "movie", "title": "Film", "year": "2020", "subtitle_lang": "bg"}
	assert.Equal(t, "film.srt", batchSubName(t, f, "Film.S01E01.torrent", "film.srt"))
}

func TestAddBatchSeasonPackNoCode(t *testing.T) {
	assert.Equal(t, "bg.srt", batchSubName(t, seriesFields(), "Show.S01.torrent", "bg.srt"))
}

func TestAddBatchPartialFailure(t *testing.T) {
	a := newApp(t)
	a.dl.addErrFor = map[string]error{"t2": &downloads.InvalidError{Key: "error.magnet"}}
	body, ct := multipartBatch(t, seriesFields(), []namedFile{nf("a.torrent", "t1"), nf("b.torrent", "t2"), nf("c.torrent", "t3")}, nil)
	w, doc := a.postMultipart(t, "/add", body, ct)
	assert.Equal(t, 200, w.Code)
	assert.Len(t, a.dl.added, 2)
	items := doc.Find(".form-error li")
	require.Equal(t, 1, items.Length())
	assert.Contains(t, items.Text(), "b.torrent: ")
	assert.Equal(t, fmt.Sprintf(i18n.T("en", "add.batch_added"), 2), strings.TrimSpace(doc.Find(".notice").Text()))
	v, _ := doc.Find(`input[name="title"]`).Attr("value")
	assert.Equal(t, "Show", v)
}

func TestAddBatchAllFail(t *testing.T) {
	a := newApp(t)
	a.dl.addErr = &downloads.InvalidError{Key: "error.title"}
	body, ct := multipartBatch(t, seriesFields(), []namedFile{nf("a.torrent", "t1"), nf("b.torrent", "t2")}, nil)
	w, doc := a.postMultipart(t, "/add", body, ct)
	assert.Equal(t, 422, w.Code)
	assert.Equal(t, 2, doc.Find(".form-error li").Length())
	assert.Equal(t, 0, doc.Find(".notice").Length())
}

// refused posts a batch and checks it's turned away whole with key's message.
func refused(t *testing.T, fields map[string]string, torrents []namedFile, files map[string][]namedFile, key string) {
	t.Helper()
	a := newApp(t)
	body, ct := multipartBatch(t, fields, torrents, files)
	w, doc := a.postMultipart(t, "/add", body, ct)
	assert.Equal(t, 422, w.Code)
	assert.Equal(t, errorText("en", &downloads.InvalidError{Key: key}), strings.TrimSpace(doc.Find(".form-error").Text()))
	assert.Zero(t, len(a.dl.added))
}

func TestAddBatchTooMany(t *testing.T) {
	ts := make([]namedFile, 51)
	for i := range ts {
		ts[i] = nf(fmt.Sprintf("%d.torrent", i), "t")
	}
	refused(t, seriesFields(), ts, nil, "error.batch_count")
	assert.Contains(t, errorText("en", &downloads.InvalidError{Key: "error.batch_count"}), "50")
}

func TestAddBatchWithMagnet(t *testing.T) {
	f := seriesFields()
	f["magnet"] = "magnet:?xt=1"
	refused(t, f, []namedFile{nf("a.torrent", "t1"), nf("b.torrent", "t2")}, nil, "error.source")
}

func TestAddBatchOldSubtitleField(t *testing.T) {
	refused(t, seriesFields(), []namedFile{nf("a.torrent", "t1"), nf("b.torrent", "t2")},
		map[string][]namedFile{"subtitles": {nf("S01E01.srt", "x")}}, "error.batch_subs")
}

func TestAddBatchTorrentsTooBig(t *testing.T) {
	big := strings.Repeat("x", 2<<20)
	refused(t, seriesFields(), []namedFile{nf("a.torrent", big), nf("b.torrent", big)}, nil, "error.batch_torrents_big")
}

func TestAddBatchSkipsEmptyParts(t *testing.T) {
	a := newApp(t)
	body, ct := multipartBatch(t, seriesFields(), []namedFile{nf("one.torrent", "t1"), nf("", ""), nf("two.torrent", "t2")},
		map[string][]namedFile{"subtitles_1": {nf("S01E09.srt", "x")}})
	w, _ := a.postMultipart(t, "/add", body, ct)
	assert.Equal(t, 303, w.Code)
	require.Len(t, a.dl.added, 2)
	assert.Equal(t, []byte("t2"), a.dl.added[1].File)
	require.Len(t, a.dl.added[1].Subtitles, 1)
	assert.Equal(t, "S01E09.srt", a.dl.added[1].Subtitles[0].Name)
}

func TestAddPageBatchMarkup(t *testing.T) {
	a := newApp(t)
	_, doc := a.get(t, "/add")
	_, multiple := doc.Find("input#torrent").Attr("multiple")
	assert.True(t, multiple)
	rows := doc.Find("#torrent-rows")
	require.Equal(t, 1, rows.Length())
	_, hidden := rows.Attr("hidden")
	assert.True(t, hidden)
	accept, _ := rows.Attr("data-sub-accept")
	assert.NotEmpty(t, accept)
	single := doc.Find("[data-single-subs]")
	require.Equal(t, 1, single.Length())
	assert.Equal(t, 1, single.Find("input#subtitles").Length())
}

// 22 MB of subtitles fits under the body limit but not the 20 MB total.
func TestAddSubtitlesOverTotal(t *testing.T) {
	a := newApp(t)
	subs := make([]namedFile, 11)
	for i := range subs {
		subs[i] = namedFile{Name: "a.srt", Data: bytes.Repeat([]byte("x"), 2<<20)}
	}
	body, ct := multipartBatch(t, map[string]string{"magnet": "magnet:?xt=1", "kind": "movie", "title": "D", "year": "2020"}, nil,
		map[string][]namedFile{"subtitles": subs})
	w, doc := a.postMultipart(t, "/add", body, ct)
	assert.Equal(t, 413, w.Code)
	assert.Equal(t, errorText("en", &downloads.InvalidError{Key: "error.request_too_big"}), strings.TrimSpace(doc.Find(".form-error").Text()))
	assert.Zero(t, len(a.dl.added))
}

// In batch mode the rows say they're for subtitles, with the episode hint.
func TestAddPageBatchRowsTitled(t *testing.T) {
	a := newApp(t)
	_, doc := a.get(t, "/add")
	rows := doc.Find("#torrent-rows")
	assert.Contains(t, rows.Text(), i18n.T("en", "add.subtitles"))
	assert.Contains(t, rows.Text(), i18n.T("en", "add.subtitles_hint"))
	assert.Equal(t, 1, rows.Find(".torrent-rows-list").Length())
}
