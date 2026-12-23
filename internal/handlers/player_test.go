package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/BatMichoo/media/internal/jellyfin"
	"github.com/BatMichoo/media/internal/watching"
	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func (a *app) postJSON(t *testing.T, url string, body any) (*httptest.ResponseRecorder, map[string]any) {
	t.Helper()
	b, err := json.Marshal(body)
	require.NoError(t, err)
	req := httptest.NewRequest("POST", url, strings.NewReader(string(b)))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-User-Id", testUser)
	req.Header.Set("Origin", origin)
	w := httptest.NewRecorder()
	a.r.ServeHTTP(w, req)
	var out map[string]any
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w, out
}

func TestWatchPageData(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	m.PartCount = 2
	p2 := jellyfin.Item{ID: id("p2"), Type: "Movie", RunTimeSeconds: 3000}
	m.RunTimeSeconds = 3000
	a.cat.items[m.ID] = m
	a.cat.parts[m.ID] = []jellyfin.Item{m, p2}
	a.w.prog[m.ID] = watching.Progress{ItemID: m.ID, Part: 1, Position: 120, Watched: 3120, Duration: 6000}

	w, doc := a.get(t, "/watch/"+m.ID)
	require.Equal(t, 200, w.Code)
	p := doc.Find("#player")
	attr := func(k string) string { v, _ := p.Attr(k); return v }
	assert.Equal(t, m.ID, attr("data-item"))
	assert.Equal(t, "", attr("data-series"))
	assert.Equal(t, "1", attr("data-part"))
	assert.Equal(t, "120", attr("data-start"))
	assert.Equal(t, "/movies/"+m.ID, attr("data-back"))
	var parts []map[string]any
	require.NoError(t, json.Unmarshal([]byte(attr("data-parts")), &parts))
	assert.Equal(t, []map[string]any{{"id": m.ID, "duration": 3000.0}, {"id": p2.ID, "duration": 3000.0}}, parts)
	assert.Equal(t, 1, doc.Find(`script[src^="/static/media/js/player.js"]`).Length())
	assert.Equal(t, "Dune (2021) · Media", doc.Find("title").Text())
	assert.Equal(t, 1, doc.Find(`script[src^="/static/media/js/hls.min.js"]`).Length())
	var labels map[string]string
	require.NoError(t, json.Unmarshal([]byte(attr("data-labels")), &labels))
	for _, k := range []string{"mute", "unmute", "settings", "exitFullscreen", "subtitles", "audio", "off"} {
		assert.NotEmpty(t, labels[k], k)
		assert.NotEqual(t, "player."+k, labels[k], k) // i18n returns the key when missing
	}
	assert.Equal(t, 0, p.Find("select").Length())
	assert.Equal(t, 1, p.Find(`.player-seek[role="slider"]`).Length())
	assert.Equal(t, 2, p.Find(`[data-action="toggle"]`).Length())
	for _, a := range []string{"mute", "settings", "fullscreen"} {
		assert.Equal(t, 1, p.Find(`[data-action="`+a+`"]`).Length(), a)
	}
	assert.Equal(t, 1, p.Find(`.player-menu [data-group="subtitles"]`).Length())
	assert.Equal(t, 1, p.Find(`.player-menu [data-group="audio"]`).Length())
	assert.Equal(t, 1, p.Find(".player-spinner").Length())
	// Two levels: the settings with their values, a page per setting, each
	// with a Back row; Find subtitles under Subtitles.
	main := p.Find(`.player-menu [data-page="main"]`)
	for _, o := range []string{"subtitles", "audio", "size", "timing"} {
		assert.Equal(t, 1, main.Find(`[data-open="`+o+`"] [data-value="`+o+`"]`).Length(), o)
		pg := p.Find(`.player-menu [data-page="` + o + `"]`)
		assert.Equal(t, 1, pg.Length(), o)
		_, hidden := pg.Attr("hidden")
		assert.True(t, hidden, o)
		assert.Equal(t, 1, pg.Find(`[data-back]`).Length(), o)
	}
	for _, a := range []string{"start-over", "stats"} {
		assert.Equal(t, 1, main.Find(`[data-action="`+a+`"]`).Length(), a)
	}
	assert.Equal(t, 1, p.Find(`.player-menu [data-page="subtitles"] [data-open="find"]`).Length())
	assert.Equal(t, 1, p.Find(`.player-menu [data-page="find"] [data-back]`).Length())
	assert.Equal(t, 1, p.Find(`.player-menu-backdrop`).Length(), "the phone sheet's dim")
	// Subtitle timing: earlier and later by a tenth of a second, and reset.
	for _, v := range []string{"-0.1", "0.1", "0"} {
		assert.Equal(t, 1, p.Find(`[data-page="timing"] button[data-timing="`+v+`"]`).Length(), v)
	}
	// The menu's groups are named groups whose lists don't hide the items from screen readers.
	p.Find(".player-menu section").Each(func(_ int, s *goquery.Selection) {
		role, _ := s.Attr("role")
		assert.Equal(t, "group", role)
		assert.NotEmpty(t, s.AttrOr("aria-label", ""), "named")
		if g, _ := s.Attr("data-group"); g == "size" {
			return // − and + buttons, no list
		}
		r, _ := s.Find("ul").Attr("role")
		assert.Equal(t, "none", r)
	})

	// The seek bar's name follows the page's language.
	_, bg := a.get(t, "/watch/"+m.ID, "Cookie", "homeserver_lang=bg")
	seekLabel, _ := bg.Find(".player-seek").Attr("aria-label")
	assert.Equal(t, "Превъртане", seekLabel)

	// A finished movie starts over; an explicit ?part= starts that part.
	a.w.prog[m.ID] = watching.Progress{ItemID: m.ID, Part: 1, Position: 2900, Watched: 5900, Duration: 6000, Finished: true}
	_, doc = a.get(t, "/watch/"+m.ID)
	v, _ := doc.Find("#player").Attr("data-start")
	assert.Equal(t, "0", v)
	v, _ = doc.Find("#player").Attr("data-part")
	assert.Equal(t, "0", v)
}

func TestWatchEpisode(t *testing.T) {
	a := newApp(t)
	ep := jellyfin.Item{ID: id("ep"), Type: "Episode", Name: "Pilot", SeriesID: id("sev"), RunTimeSeconds: 1800}
	a.cat.items[ep.ID] = ep
	_, doc := a.get(t, "/watch/"+ep.ID)
	p := doc.Find("#player")
	s, _ := p.Attr("data-series")
	assert.Equal(t, id("sev"), s)
	b, _ := p.Attr("data-back")
	assert.Equal(t, "/shows/"+id("sev"), b)

	w, _ := a.get(t, "/watch/"+id("nope"))
	assert.Equal(t, 404, w.Code)
}

func source() jellyfin.Source {
	return jellyfin.Source{
		Direct: false, URL: "/videos/" + vid + "/master.m3u8?PlaySessionId=ps1", PlaySessionID: "ps1", MediaSourceID: "ms1",
		DurationSeconds: 100,
		Subtitles:       []jellyfin.Track{{Index: 3, Label: "English", Lang: "eng"}, {Index: 4, Label: "Bulgarian PGS", Lang: "bul", Image: true}},
		Audio:           []jellyfin.Track{{Index: 1, Label: "English", Lang: "eng", Default: true}, {Index: 2, Label: "Bulgarian", Lang: "bul"}},
	}
}

var browserCaps = map[string]any{"containers": []string{"mp4"}, "videoCodecs": []string{"h264"}, "audioCodecs": []string{"aac"}, "hls": false, "hdr": true}

func TestPlayUsesPrefs(t *testing.T) {
	a := newApp(t)
	a.play.src = source()
	a.w.prefs = watching.Prefs{SubtitleLang: "eng", AudioLang: "bul"}
	w, out := a.postJSON(t, "/play/"+vid, map[string]any{"caps": browserCaps, "start": 12.5})
	require.Equal(t, 200, w.Code)
	require.Len(t, a.play.calls, 1, "tracks picked first: Jellyfin is asked to play once")
	assert.Equal(t, 1, a.play.streams)
	last := a.play.calls[0]
	require.NotNil(t, last.aud)
	assert.Equal(t, 2, *last.aud)
	assert.False(t, last.direct, "Bulgarian isn't the file's default audio: no direct play")
	assert.Equal(t, "ms1", last.source)
	assert.Nil(t, last.sub, "text subtitles come as their own file")
	assert.Equal(t, 12.5, last.start)
	assert.Equal(t, jellyfin.Caps{Containers: []string{"mp4"}, VideoCodecs: []string{"h264"}, AudioCodecs: []string{"aac"}, HDR: true}, last.caps)
	assert.Equal(t, 3.0, out["sub"])
	assert.Equal(t, 2.0, out["audio"])
	assert.True(t, strings.HasPrefix(out["url"].(string), "/stream/videos/"))
	assert.NotContains(t, out["url"], "api_key")
	subs := out["subtitles"].([]any)
	require.Len(t, subs, 2)
	assert.Equal(t, "/stream/Videos/"+vid+"/ms1/Subtitles/3/0/Stream.vtt", subs[0].(map[string]any)["url"])
	assert.Equal(t, true, subs[1].(map[string]any)["image"])
	assert.Nil(t, subs[1].(map[string]any)["url"])
	assert.Equal(t, []string{"start " + vid + " ms1 ps1 12"}, a.play.reports)
}

func TestPlayImagePrefBurnsIn(t *testing.T) {
	a := newApp(t)
	a.play.src = source()
	a.w.prefs = watching.Prefs{SubtitleLang: "bul"}
	_, out := a.postJSON(t, "/play/"+vid, map[string]any{"caps": browserCaps})
	require.Len(t, a.play.calls, 1)
	last := a.play.calls[0]
	require.NotNil(t, last.sub)
	assert.Equal(t, 4, *last.sub)
	assert.Equal(t, 4.0, out["sub"])
}

func TestPlayExplicitTrack(t *testing.T) {
	a := newApp(t)
	a.play.src = source()
	a.w.prefs = watching.Prefs{SubtitleLang: "eng", AudioLang: "bul"}
	_, out := a.postJSON(t, "/play/"+vid, map[string]any{"caps": browserCaps, "sub": 4, "audio": nil, "start": 30})
	require.Len(t, a.play.calls, 1, "explicit choices: one request")
	assert.True(t, a.play.calls[0].direct, "default audio: direct play allowed")
	c := a.play.calls[0]
	require.NotNil(t, c.sub)
	assert.Equal(t, 4, *c.sub)
	assert.Nil(t, c.aud)
	assert.Equal(t, 4.0, out["sub"])
}

// A chosen text subtitle (one just found online, say) comes as its own
// file like any other: burning it in would make Jellyfin convert the
// whole video for nothing.
func TestPlayExplicitTextSubNotBurned(t *testing.T) {
	a := newApp(t)
	a.play.src = source()
	_, out := a.postJSON(t, "/play/"+vid, map[string]any{"caps": browserCaps, "sub": 3, "audio": nil})
	require.Len(t, a.play.calls, 1)
	assert.Nil(t, a.play.calls[0].sub, "text subtitle not burned in")
	assert.True(t, a.play.calls[0].direct)
	assert.Equal(t, 3.0, out["sub"])
}

// A browser playing the file itself plays its default audio track, so a
// chosen other track must not come by direct play.
func TestPlayAudioChoiceDirectPlay(t *testing.T) {
	for _, tc := range []struct {
		name   string
		audio  any
		direct bool
	}{
		{"default track", 1, true},
		{"other track", 2, false},
		{"Jellyfin's default", nil, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := newApp(t)
			a.play.src = source()
			w, out := a.postJSON(t, "/play/"+vid, map[string]any{"caps": browserCaps, "audio": tc.audio, "sub": nil})
			require.Equal(t, 200, w.Code)
			require.Len(t, a.play.calls, 1)
			assert.Equal(t, tc.direct, a.play.calls[0].direct)
			assert.Equal(t, "ms1", a.play.calls[0].source, "the track indexes count only with the source")
			assert.Equal(t, tc.audio, func() any {
				if out["audio"] == nil {
					return nil
				}
				return int(out["audio"].(float64))
			}())
		})
	}
}

func TestPlayResponseNoToken(t *testing.T) {
	a := newApp(t)
	src := source()
	src.URL = "/videos/" + vid + "/master.m3u8?api_key=SECRET-TOKEN&x=1"
	a.play.src = src
	w, _ := a.postJSON(t, "/play/"+vid, map[string]any{"caps": browserCaps})
	assert.NotContains(t, w.Body.String(), "SECRET-TOKEN")
}

func TestPlayBadRequests(t *testing.T) {
	a := newApp(t)
	w, _ := a.postJSON(t, "/play/nothex", map[string]any{"caps": browserCaps})
	assert.Equal(t, 404, w.Code)
	a.play.err = errDown
	w, out := a.postJSON(t, "/play/"+vid, map[string]any{"caps": browserCaps})
	assert.Equal(t, 502, w.Code)
	assert.Equal(t, "This video can't be played right now.", out["error"])
}

func TestProgressSavesAndReports(t *testing.T) {
	a := newApp(t)
	w, _ := a.post(t, "/progress", url.Values{"item": {vid}, "series": {""}, "part": {"1"}, "position": {"61.5"},
		"durations": {"100,200"}, "playSessionId": {"ps1"}, "mediaSourceId": {"ms1"}, "event": {"stop"}})
	assert.Equal(t, 204, w.Code)
	require.Len(t, a.w.saved, 1)
	assert.Equal(t, watching.SaveInput{ItemID: vid, Part: 1, Position: 61.5, PartDurations: []float64{100, 200}}, a.w.saved[0])
	assert.Equal(t, []string{"stopped " + vid + " ms1 ps1 62"}, a.play.reports)

	a.post(t, "/progress", url.Values{"item": {vid}, "part": {"0"}, "position": {"5"}, "durations": {"100"},
		"playSessionId": {"ps1"}, "mediaSourceId": {"ms1"}, "event": {"progress"}})
	assert.Equal(t, "progress "+vid+" ms1 ps1 5", a.play.reports[1])

	for _, bad := range []url.Values{
		{"item": {"x"}, "part": {"0"}, "position": {"5"}, "durations": {"100"}},
		{"item": {vid}, "part": {"0"}, "position": {"abc"}, "durations": {"100"}},
		{"item": {vid}, "part": {"0"}, "position": {"5"}, "durations": {"a,b"}},
		{"item": {vid}, "part": {"0"}, "position": {"NaN"}, "durations": {"100"}},
		{"item": {vid}, "part": {"0"}, "position": {"5"}, "durations": {"Inf"}},
		{"item": {vid}, "part": {"0"}, "position": {"-1"}, "durations": {"100"}},
	} {
		w, _ := a.post(t, "/progress", bad)
		assert.Equal(t, 400, w.Code, bad.Encode())
	}
}

func TestPrefsPartial(t *testing.T) {
	a := newApp(t)
	w, _ := a.post(t, "/prefs", url.Values{"subtitle_lang": {"off"}})
	assert.Equal(t, 204, w.Code)
	require.NotNil(t, a.w.setSub)
	assert.Equal(t, "off", *a.w.setSub)
	assert.Nil(t, a.w.setAud, "audio kept")
	assert.Nil(t, a.w.setSize, "size kept")
}

func TestPrefsSubtitleSize(t *testing.T) {
	a := newApp(t)
	w, _ := a.post(t, "/prefs", url.Values{"subtitle_size": {"120"}})
	assert.Equal(t, 204, w.Code)
	require.NotNil(t, a.w.setSize)
	assert.Equal(t, 120, *a.w.setSize)
	assert.Nil(t, a.w.setSub, "languages kept")
	for _, bad := range []string{"55", "40", "260", "abc", ""} {
		a.w.setSize = nil
		w, _ := a.post(t, "/prefs", url.Values{"subtitle_size": {bad}})
		assert.Equal(t, 400, w.Code, bad)
		assert.Nil(t, a.w.setSize, bad)
	}
}

func TestWatchSizeControl(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	a.w.prefs = watching.Prefs{SubtitleSize: 120}
	_, doc := a.get(t, "/watch/"+m.ID)
	g := doc.Find(`#player .player-menu [data-group="size"]`)
	require.Equal(t, 1, g.Length())
	assert.Equal(t, "120%", strings.TrimSpace(g.Find("output").Text()))
	for _, c := range []struct{ step, key string }{{"-10", "player.smaller"}, {"10", "player.larger"}} {
		b := g.Find(`button[data-size="` + c.step + `"]`)
		require.Equal(t, 1, b.Length(), c.step)
		role, _ := b.Attr("role")
		assert.Equal(t, "menuitem", role, c.step)
		base, _ := b.Attr("data-label")
		assert.NotEmpty(t, base, c.step)
		assert.NotEqual(t, c.key, base, c.step)
		l, _ := b.Attr("aria-label")
		assert.Equal(t, base+", 120%", l, c.step)
	}
	assert.NotEqual(t, "player.subSize", strings.TrimSpace(g.Find("h3").Text()))
}

func TestWatchSubSize(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	_, doc := a.get(t, "/watch/"+m.ID)
	v, _ := doc.Find("#player").Attr("data-sub-size")
	assert.Equal(t, "100", v, "nothing saved: 100%")
	a.w.prefs = watching.Prefs{SubtitleSize: 150}
	_, doc = a.get(t, "/watch/"+m.ID)
	v, _ = doc.Find("#player").Attr("data-sub-size")
	assert.Equal(t, "150", v)
}

func TestWatchPageInline(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	m.Overview = "Spice."
	a.cat.items[m.ID] = m
	w, doc := a.get(t, "/watch/"+m.ID)
	require.Equal(t, 200, w.Code)
	assert.Equal(t, 0, doc.Find(".player-top").Length())
	assert.Equal(t, 0, doc.Find(`[data-action="back"]`).Length())
	assert.Equal(t, 1, doc.Find(`#player[hx-history="false"]`).Length())
	assert.Equal(t, "Dune (2021)", strings.TrimSpace(doc.Find(".watch-info h1").Text()))
	assert.Equal(t, 0, doc.Find(".watch-info .watch-sub").Length(), "the title already has the year")
	assert.Equal(t, "Spice.", strings.TrimSpace(doc.Find(".watch-info .overview").Text()))
	assert.Equal(t, 0, doc.Find(".watch-info .episodes").Length())
}

func TestWatchEpisodeList(t *testing.T) {
	a := newApp(t)
	sev := id("sev")
	mk := func(name string, season, n int) jellyfin.Item {
		return jellyfin.Item{ID: id(name), Type: "Episode", Name: name, SeriesID: sev, SeriesName: "Severance", ParentIndex: season, Index: n,
			Path: "/data/library/Shows/Severance/" + name + ".mkv"}
	}
	e1, e2, e3, e4 := mk("One", 1, 1), mk("Two", 1, 2), mk("Three", 1, 3), mk("Four", 2, 1)
	a.cat.items[e2.ID] = e2
	a.cat.episodes[sev] = []jellyfin.Item{e1, e2, e3, e4}
	a.w.prog[e1.ID] = watching.Progress{ItemID: e1.ID, Finished: true, Watched: 95, Duration: 100}
	w, doc := a.get(t, "/watch/"+e2.ID)
	require.Equal(t, 200, w.Code)
	eps := doc.Find(".watch-info .episodes .episode")
	require.Equal(t, 3, eps.Length())
	assert.True(t, eps.Eq(1).HasClass("playing"))
	assert.True(t, eps.Eq(0).HasClass("watched"))
	href, _ := eps.Eq(0).Find("a").Attr("href")
	assert.Equal(t, "/watch/"+e1.ID, href)
	assert.Contains(t, doc.Find(".watch-info .watch-sub").Text(), "S1 · E2")
	assert.Equal(t, "Severance", strings.TrimSpace(doc.Find(".watch-info h1").Text()))
}

func TestWatchEpisodeNoSeason(t *testing.T) {
	a := newApp(t)
	ep := jellyfin.Item{ID: id("x"), Type: "Episode", Name: "Special", SeriesID: id("sev"), Path: "/data/library/Shows/S/x.mkv"}
	a.cat.items[ep.ID] = ep
	a.cat.episodes[id("sev")] = []jellyfin.Item{ep}
	w, doc := a.get(t, "/watch/"+ep.ID)
	require.Equal(t, 200, w.Code)
	assert.Equal(t, 0, doc.Find(".watch-info .episodes").Length())
}

func TestProgressReset(t *testing.T) {
	a := newApp(t)
	w, _ := a.post(t, "/progress/reset", url.Values{"item": {vid}})
	assert.Equal(t, 204, w.Code)
	assert.Equal(t, []string{vid}, a.w.reset)
	w, _ = a.post(t, "/progress/reset", url.Values{"item": {"x"}})
	assert.Equal(t, 400, w.Code)
}

func TestWatchPageStartOver(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	_, doc := a.get(t, "/watch/"+m.ID)
	b := doc.Find(`.player-menu button[data-action="start-over"]`)
	require.Equal(t, 1, b.Length())
	assert.NotEqual(t, "player.start_over", strings.TrimSpace(b.Text()))
}

func TestPlaySendsSourceInfo(t *testing.T) {
	a := newApp(t)
	src := source()
	src.Info = jellyfin.SourceInfo{Container: "mkv", VideoCodec: "hevc", Width: 3840, Height: 2160, FPS: 23.976,
		VideoRange: "HDR10", Bitrate: 72_000_000, Reasons: []string{"ContainerNotSupported"}}
	a.play.src = src
	w, out := a.postJSON(t, "/play/"+vid, map[string]any{"caps": browserCaps})
	require.Equal(t, 200, w.Code)
	info := out["info"].(map[string]any)
	assert.Equal(t, "hevc", info["videoCodec"])
	assert.Equal(t, 3840.0, info["width"])
	assert.Equal(t, 23.976, info["fps"])
	assert.Equal(t, "HDR10", info["videoRange"])
	assert.Equal(t, []any{"ContainerNotSupported"}, info["reasons"])
}

func TestPlayStats(t *testing.T) {
	a := newApp(t)
	w, _ := a.get(t, "/play/"+vid+"/stats?ms="+vid)
	require.Equal(t, 200, w.Code)
	var out map[string]any
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	assert.Equal(t, false, out["active"], "nothing converted")
	assert.Equal(t, []string{vid + " " + vid}, a.play.tcAsked)

	a.play.tc = &jellyfin.Transcode{VideoDirect: true, FPS: 120, Completion: 40, HWAccel: "vaapi", Reasons: []string{"AudioCodecNotSupported"}}
	w, _ = a.get(t, "/play/"+vid+"/stats?ms="+vid)
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
	assert.Equal(t, true, out["active"])
	assert.Equal(t, true, out["videoDirect"])
	assert.Equal(t, 120.0, out["fps"])
	assert.Equal(t, "vaapi", out["hwAccel"])
	assert.Equal(t, "no-store", w.Header().Get("Cache-Control"))
}

func TestPlayStatsBadRequests(t *testing.T) {
	a := newApp(t)
	w, _ := a.get(t, "/play/nothex/stats")
	assert.Equal(t, 404, w.Code)
	w, _ = a.get(t, "/play/"+vid+"/stats?ms=../x")
	assert.Equal(t, 404, w.Code)
	a.play.tcErr = errDown
	w, _ = a.get(t, "/play/"+vid+"/stats")
	assert.Equal(t, 502, w.Code)
}
