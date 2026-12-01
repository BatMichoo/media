package handlers

import (
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func rawGet(a *app, url string, headers ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("GET", url, nil)
	req.Header.Set("X-User-Id", testUser)
	req.Header.Set("X-User-Name", "Alice")
	for i := 0; i+1 < len(headers); i += 2 {
		req.Header.Set(headers[i], headers[i+1])
	}
	w := httptest.NewRecorder()
	a.r.ServeHTTP(w, req)
	return w
}

func gunzip(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	zr, err := gzip.NewReader(w.Body)
	require.NoError(t, err)
	b, err := io.ReadAll(zr)
	require.NoError(t, err)
	return string(b)
}

func TestVersionedStaticCachedForever(t *testing.T) {
	a := newApp(t)
	w := rawGet(a, "/static/media/js/player.js?v="+staticVersion)
	require.Equal(t, 200, w.Code)
	assert.Equal(t, "public, max-age=31536000, immutable", w.Header().Get("Cache-Control"))
}

func TestUnversionedStaticRevalidated(t *testing.T) {
	a := newApp(t)
	w := rawGet(a, "/static/media/js/player.js")
	require.Equal(t, 200, w.Code)
	assert.Equal(t, "no-cache", w.Header().Get("Cache-Control"), "an old link must not pin an old file")
	w = rawGet(a, "/static/media/js/player.js?v=old")
	assert.Equal(t, "no-cache", w.Header().Get("Cache-Control"), "a stale version is not this file")
}

func TestStaticGzipped(t *testing.T) {
	a := newApp(t)
	plain := rawGet(a, "/static/media/js/player.js")
	w := rawGet(a, "/static/media/js/player.js?v="+staticVersion, "Accept-Encoding", "gzip, deflate")
	require.Equal(t, 200, w.Code)
	assert.Equal(t, "gzip", w.Header().Get("Content-Encoding"))
	assert.Contains(t, w.Header().Values("Vary"), "Accept-Encoding")
	assert.Empty(t, w.Header().Get("Content-Length"), "the plain length would be wrong")
	assert.Less(t, w.Body.Len(), plain.Body.Len())
	assert.Equal(t, plain.Body.String(), gunzip(t, w))
}

func TestPageGzipped(t *testing.T) {
	a := newApp(t)
	w := rawGet(a, "/", "Accept-Encoding", "gzip")
	require.Equal(t, 200, w.Code)
	assert.Equal(t, "gzip", w.Header().Get("Content-Encoding"))
	assert.Contains(t, gunzip(t, w), "</html>")
}

func TestNoGzipUnlessAsked(t *testing.T) {
	a := newApp(t)
	w := rawGet(a, "/")
	assert.Empty(t, w.Header().Get("Content-Encoding"))
	assert.Contains(t, w.Body.String(), "</html>")
}

func TestRangeNotGzipped(t *testing.T) {
	a := newApp(t)
	w := rawGet(a, "/static/media/js/player.js", "Accept-Encoding", "gzip", "Range", "bytes=0-9")
	assert.Equal(t, http.StatusPartialContent, w.Code)
	assert.Empty(t, w.Header().Get("Content-Encoding"))
	assert.Equal(t, 10, w.Body.Len())
}

func TestMediaNotGzipped(t *testing.T) {
	a := newApp(t)
	up := &fakeUpstream{reply: func(p string) *http.Response {
		if strings.Contains(p, ".m3u8") {
			return resp(200, map[string]string{"Content-Type": "application/vnd.apple.mpegurl"}, "#EXTM3U\n")
		}
		return resp(200, map[string]string{"Content-Type": "image/jpeg"}, "jpegbytes")
	}}
	r, err := NewWebRouter(Deps{DB: pinger{}, Catalog: a.cat, Downloads: a.dl, Watching: a.w, Player: a.play,
		Library: a.lib, DataDir: "/data", Upstream: up, LanDomain: "homeserver.lan"})
	require.NoError(t, err)
	a.r = r
	vid := id("vid")
	for _, u := range []string{"/images/" + vid + "/Primary?w=300", "/stream/videos/" + vid + "/main.m3u8"} {
		w := rawGet(a, u, "Accept-Encoding", "gzip")
		require.Equal(t, 200, w.Code, u)
		assert.Empty(t, w.Header().Get("Content-Encoding"), u)
	}
}
