package handlers

import (
	"bytes"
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
