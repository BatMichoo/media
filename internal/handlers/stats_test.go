package handlers

import (
	"encoding/json"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/BatMichoo/media/internal/downloads"
	"github.com/BatMichoo/media/internal/jellyfin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stats asks /stats as the dashboard does: through nginx, without a user.
func (a *app) stats(t *testing.T) (int, map[string]any) {
	t.Helper()
	w := httptest.NewRecorder()
	a.r.ServeHTTP(w, httptest.NewRequest("GET", "/stats", nil))
	var m map[string]any
	if w.Code == 200 {
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &m))
	}
	return w.Code, m
}

func TestStats(t *testing.T) {
	a := newApp(t)
	a.cat.counts = map[string]int{jellyfin.TypeMovie: 120, jellyfin.TypeSeries: 34}
	a.dl.list = []downloads.Download{
		{Hash: "a", State: "downloading", Live: true, RateDownload: 3_000_000},
		{Hash: "b", State: "downloading", Live: true, RateDownload: 1_100_000},
		{Hash: "c", State: "downloading", Paused: true, Live: true},
		{Hash: "d", State: "filed", Live: true, RateDownload: 999}, // seeding: not downloading
	}
	code, m := a.stats(t)
	require.Equal(t, 200, code)
	assert.Equal(t, map[string]any{"downloading": 2.0, "rate": 4_100_000.0, "movies": 120.0, "series": 34.0}, m)
}

func TestStatsCountsCachedForAMinute(t *testing.T) {
	a := newApp(t)
	a.cat.counts = map[string]int{jellyfin.TypeMovie: 1, jellyfin.TypeSeries: 1}
	a.stats(t)
	a.stats(t)
	assert.Equal(t, 2, a.cat.countN, "one count per kind, then cached")
}

func TestStatsLeavesOutWhatFails(t *testing.T) {
	a := newApp(t)
	a.cat.fail = true
	code, m := a.stats(t)
	require.Equal(t, 200, code)
	assert.NotContains(t, m, "movies")
	assert.NotContains(t, m, "series")
	assert.Equal(t, 0.0, m["downloading"])
}

func TestStatsFailedCountsAreNotKept(t *testing.T) {
	a := newApp(t)
	a.cat.counts = map[string]int{jellyfin.TypeMovie: 7, jellyfin.TypeSeries: 3}
	a.cat.fail = true
	a.stats(t)
	a.cat.fail = false
	_, m := a.stats(t)
	assert.Equal(t, 7.0, m["movies"], "asked again right away after a failure")
}

func TestStatsKeepsLastGoodCounts(t *testing.T) {
	a := newApp(t)
	a.cat.counts = map[string]int{jellyfin.TypeMovie: 7, jellyfin.TypeSeries: 3}
	a.stats(t)
	statsNow = func() time.Time { return time.Now().Add(2 * time.Minute) }
	t.Cleanup(func() { statsNow = time.Now })
	a.cat.fail = true
	_, m := a.stats(t)
	assert.Equal(t, 7.0, m["movies"], "a Jellyfin hiccup doesn't hide the line")
}
