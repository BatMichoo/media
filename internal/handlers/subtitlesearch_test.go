package handlers

import (
	"encoding/json"
	"errors"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/BatMichoo/media/internal/jellyfin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func found() []jellyfin.RemoteSubtitle {
	return []jellyfin.RemoteSubtitle{
		{ID: "subsunacs_2", Name: "Dune.2021.1080p", Format: "srt", HashMatch: true},
		{ID: "subssabbz_1", Name: "Dune.2021.WEB", Format: "srt", Downloads: 120},
	}
}

func fastSubtitleWait(t *testing.T) {
	w, p := newSubtitleWait, newSubtitlePoll
	newSubtitleWait, newSubtitlePoll = 50*time.Millisecond, time.Millisecond
	t.Cleanup(func() { newSubtitleWait, newSubtitlePoll = w, p })
}

func TestSearchSubtitlesPage(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	a.lib.found = found()
	w, doc := a.get(t, "/subtitles/"+m.ID+"/search?lang=bg", "HX-Request", "true")
	require.Equal(t, 200, w.Code)
	assert.Equal(t, []string{m.ID + " bul"}, a.lib.searches)
	rows := doc.Find(".subs-found li")
	require.Equal(t, 2, rows.Length())
	assert.Contains(t, rows.First().Text(), "made for this file")
	assert.Contains(t, rows.Last().Text(), "120 downloads")
	assert.Equal(t, "/subtitles/"+m.ID+"/use", rows.First().Find("form").AttrOr("hx-post", ""))
	assert.Equal(t, "subsunacs_2", rows.First().Find("input[name=sub]").AttrOr("value", ""))
	assert.Equal(t, "bg", rows.First().Find("input[name=lang]").AttrOr("value", ""))
}

func TestSearchSubtitlesJSON(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	a.lib.found = found()
	w, _ := a.get(t, "/subtitles/"+m.ID+"/search?lang=en", "Accept", "application/json")
	require.Equal(t, 200, w.Code)
	var out []map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	require.Len(t, out, 2)
	assert.Equal(t, "subsunacs_2", out[0]["id"])
	assert.Equal(t, true, out[0]["hashMatch"])
	assert.Equal(t, []string{m.ID + " eng"}, a.lib.searches)
}

func TestSearchSubtitlesNothingAndErrors(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	_, doc := a.get(t, "/subtitles/"+m.ID+"/search?lang=bg", "HX-Request", "true")
	assert.Contains(t, doc.Find(".empty").Text(), "No subtitles found")

	a.lib.searchErr = errors.New("jellyfin down")
	_, doc = a.get(t, "/subtitles/"+m.ID+"/search?lang=bg", "HX-Request", "true")
	assert.Contains(t, doc.Find(".form-error").Text(), "isn't working")
	w, _ := a.get(t, "/subtitles/"+m.ID+"/search?lang=bg", "Accept", "application/json")
	assert.Equal(t, 502, w.Code)

	w, _ = a.get(t, "/subtitles/"+m.ID+"/search?lang=fr", "Accept", "application/json")
	assert.Equal(t, 400, w.Code, "only Bulgarian and English")
	w, _ = a.get(t, "/subtitles/"+id("nope")+"/search?lang=bg", "Accept", "application/json")
	assert.Equal(t, 404, w.Code)
}

func TestUseSubtitlePage(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	w, _ := a.post(t, "/subtitles/"+m.ID+"/use", url.Values{"sub": {"subsunacs_2"}, "lang": {"bg"}}, "HX-Request", "true")
	assert.Equal(t, 204, w.Code)
	assert.Equal(t, "/movies/"+m.ID+"?subs=1", w.Header().Get("HX-Redirect"), "back to the page, saying they were added")
	assert.Equal(t, []string{"subsunacs_2"}, a.lib.fetched)
	// Kept with the video as an upload is: Jellyfin can't write there.
	require.Len(t, a.dl.libSubs, 1)
	assert.Equal(t, "library/Movies/Dune (2021)/Dune (2021).mkv", a.dl.libSubs[0].Video)
	assert.Equal(t, "movie", string(a.dl.libSubs[0].Kind))
	require.Len(t, a.dl.libSubs[0].Uploads, 1)
	assert.Equal(t, "subtitle.srt", a.dl.libSubs[0].Uploads[0].Name)
	assert.Equal(t, "bg", a.dl.libSubs[0].Uploads[0].Lang)
	assert.Contains(t, string(a.dl.libSubs[0].Uploads[0].Data), "Здравей")
	assert.Equal(t, []string{m.ID}, a.lib.items, "Jellyfin asked to look at the item")
}

// The player gets the index of the track the fetched subtitle became.
func TestUseSubtitlePlayerGetsTrack(t *testing.T) {
	fastSubtitleWait(t)
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	pic := jellyfin.Track{Index: 3, Lang: "bul", Image: true}
	a.play.later = []jellyfin.Tracks{
		{Subtitles: []jellyfin.Track{pic}},                          // before
		{Subtitles: []jellyfin.Track{pic}},                          // not there yet
		{Subtitles: []jellyfin.Track{pic, {Index: 7, Lang: "bul"}}}, // there
	}
	w, _ := a.post(t, "/subtitles/"+m.ID+"/use", url.Values{"sub": {"subsunacs_2"}, "lang": {"bg"}}, "Accept", "application/json")
	require.Equal(t, 200, w.Code)
	assert.JSONEq(t, `{"sub": 7}`, w.Body.String())
}

func TestUseSubtitleNotYetThere(t *testing.T) {
	fastSubtitleWait(t)
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	w, _ := a.post(t, "/subtitles/"+m.ID+"/use", url.Values{"sub": {"subsunacs_2"}, "lang": {"bg"}}, "Accept", "application/json")
	require.Equal(t, 200, w.Code)
	assert.JSONEq(t, `{"sub": null}`, w.Body.String())
}

func TestUseSubtitleFails(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	a.lib.fetchErr = errors.New("site down")
	w, _ := a.post(t, "/subtitles/"+m.ID+"/use", url.Values{"sub": {"subsunacs_2"}, "lang": {"bg"}}, "Accept", "application/json")
	assert.Equal(t, 502, w.Code)
	_, doc := a.post(t, "/subtitles/"+m.ID+"/use", url.Values{"sub": {"subsunacs_2"}, "lang": {"bg"}}, "HX-Request", "true")
	assert.Contains(t, doc.Find(".form-error").Text(), "Couldn't get that subtitle")
	w, _ = a.post(t, "/subtitles/"+m.ID+"/use", url.Values{}, "HX-Request", "true")
	assert.Equal(t, 400, w.Code)
	w, _ = a.post(t, "/subtitles/"+m.ID+"/use", url.Values{"sub": {"subsunacs_2"}, "lang": {"fr"}}, "HX-Request", "true")
	assert.Equal(t, 400, w.Code, "the language is said: bg or en")
	w, _ = a.post(t, "/subtitles/"+m.ID+"/use", url.Values{"sub": {strings.Repeat("x", maxSubtitleID+1)}, "lang": {"bg"}}, "HX-Request", "true")
	assert.Equal(t, 400, w.Code)
}

// Subbuzz's ids carry the download address: 600+ bytes.
func TestUseSubtitleLongID(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	long := "138ff367d0a3613222af441a4d11ffb6_subs.sab.bz" + strings.Repeat("eyJGaWxlIjoiRGVu", 40)
	w, _ := a.post(t, "/subtitles/"+m.ID+"/use", url.Values{"sub": {long}, "lang": {"bg"}}, "HX-Request", "true")
	assert.Equal(t, 204, w.Code)
	assert.Equal(t, []string{long}, a.lib.fetched)
}

func TestSubtitleSearchOnPages(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	_, doc := a.get(t, "/movies/"+m.ID)
	form := doc.Find(".subs-upload form.subs-search")
	require.Equal(t, 1, form.Length())
	assert.Equal(t, "/subtitles/"+m.ID+"/search", form.AttrOr("hx-get", ""))
	assert.Equal(t, 1, form.Find(`select[name=lang] option[value=bg][selected]`).Length())
	assert.Equal(t, 1, doc.Find("#subs-results-"+m.ID).Length())
}
