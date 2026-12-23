package jellyfin

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const subbuzzID = "5aeab01b2ef845c6bb6b16ce9cb268d4" // as Jellyfin lists it

// pluginServer makes the fake a set-up Jellyfin with these repositories
// and plugins, answering every call the plugin step makes.
func pluginServer(t *testing.T, repos []any, plugins []any, cfg map[string]any) (*fake, *Client) {
	f, c := loggedIn(t)
	f.json("GET /Repositories", repos)
	f.json("GET /Plugins", plugins)
	f.json("GET /Plugins/"+subbuzzID+"/Configuration", cfg)
	for _, r := range []string{"POST /Repositories", "POST /Packages/Installed/subbuzz", "POST /System/Restart", "POST /Plugins/" + subbuzzID + "/Configuration"} {
		f.on(r, func(*http.Request, map[string]any) (int, any) { return 204, nil })
	}
	return f, c
}

func subbuzz(status string) []any {
	return []any{map[string]any{"Id": subbuzzID, "Name": "subbuzz", "Status": status}}
}

func TestSubtitlePluginInstalls(t *testing.T) {
	other := map[string]any{"Name": "Jellyfin Stable", "Url": "https://repo.jellyfin.org/files/plugin/manifest.json", "Enabled": true}
	f, c := pluginServer(t, []any{other}, []any{}, nil)
	err := c.EnsureSubtitlePlugin(context.Background())
	require.ErrorIs(t, err, errPluginPending, "installing takes a while: try again")

	var repos []map[string]any
	require.NoError(t, json.Unmarshal([]byte(f.find("POST /Repositories").Raw), &repos))
	require.Len(t, repos, 2, "the existing repository kept")
	assert.Equal(t, "https://repo.jellyfin.org/files/plugin/manifest.json", repos[0]["Url"])
	assert.Equal(t, subbuzzRepo, repos[1]["Url"])
	assert.Equal(t, true, repos[1]["Enabled"])

	q, err := url.ParseQuery(f.find("POST /Packages/Installed/subbuzz").Query)
	require.NoError(t, err)
	assert.Equal(t, subbuzzGUID, q.Get("assemblyGuid"))
	assert.Equal(t, subbuzzRepo, q.Get("repositoryUrl"))
	assert.Nil(t, f.find("POST /System/Restart"), "not before the install is done")
}

func TestSubtitlePluginRestartsWhenInstalled(t *testing.T) {
	f, c := pluginServer(t, []any{map[string]any{"Url": subbuzzRepo}}, subbuzz("Restart"), nil)
	require.ErrorIs(t, c.EnsureSubtitlePlugin(context.Background()), errPluginPending)
	assert.NotNil(t, f.find("POST /System/Restart"))
	assert.Nil(t, f.find("POST /Repositories"), "the repository is there already")
	assert.Nil(t, f.find("POST /Packages/Installed/subbuzz"))

	err := c.EnsureSubtitlePlugin(context.Background())
	require.Error(t, err)
	assert.False(t, errors.Is(err, errPluginPending), "one restart only")
	n := 0
	for _, r := range f.calls() {
		if r == "POST /System/Restart" {
			n++
		}
	}
	assert.Equal(t, 1, n)
}

func TestSubtitlePluginSitesWithoutAccount(t *testing.T) {
	cfg := map[string]any{"EnableOpenSubtitles": true, "EnableYifySubtitles": true, "MinScore": 50, "OpenSubUserName": ""}
	f, c := pluginServer(t, []any{map[string]any{"Url": subbuzzRepo}}, subbuzz("Active"), cfg)
	require.NoError(t, c.EnsureSubtitlePlugin(context.Background()))
	b := f.find("POST /Plugins/" + subbuzzID + "/Configuration").Body
	assert.Equal(t, true, b["EnableSubssabbz"])
	assert.Equal(t, true, b["EnableSubsunacsNet"])
	assert.Equal(t, false, b["EnableOpenSubtitles"], "needs an account")
	assert.Equal(t, false, b["EnableAddic7ed"])
	assert.EqualValues(t, 50, b["MinScore"], "the rest kept")
	assert.Nil(t, f.find("POST /System/Restart"))
}

func TestSubtitlePluginAlreadySet(t *testing.T) {
	cfg := map[string]any{}
	for k, v := range subbuzzSites {
		cfg[k] = v
	}
	f, c := pluginServer(t, []any{map[string]any{"Url": subbuzzRepo}}, subbuzz("Active"), cfg)
	require.NoError(t, c.EnsureSubtitlePlugin(context.Background()))
	assert.Nil(t, f.find("POST /Plugins/"+subbuzzID+"/Configuration"), "nothing to change")
}

func TestSubtitlePluginBroken(t *testing.T) {
	_, c := pluginServer(t, []any{map[string]any{"Url": subbuzzRepo}}, subbuzz("Malfunctioned"), nil)
	err := c.EnsureSubtitlePlugin(context.Background())
	require.Error(t, err)
	assert.False(t, errors.Is(err, errPluginPending))
	assert.Contains(t, err.Error(), "Malfunctioned")
}

func TestSubtitlePluginWaitsForSetup(t *testing.T) {
	_, c := newFake(t)
	assert.Error(t, c.EnsureSubtitlePlugin(context.Background()))
}

func TestSearchSubtitles(t *testing.T) {
	f, c := loggedIn(t)
	f.json("GET /Items/m1/RemoteSearch/Subtitles/bul", []any{
		map[string]any{"Id": "subssabbz_1", "Name": "Den.of.Thieves.2.WEB", "ProviderName": "subbuzz", "Format": "srt", "DownloadCount": 120},
		map[string]any{"Id": "subsunacs_2", "Name": "Den.of.Thieves.2.1080p", "ProviderName": "subbuzz", "Format": "srt", "IsHashMatch": true},
	})
	subs, err := c.SearchSubtitles(context.Background(), "m1", "bul")
	require.NoError(t, err)
	require.Len(t, subs, 2)
	assert.Equal(t, RemoteSubtitle{ID: "subsunacs_2", Name: "Den.of.Thieves.2.1080p", Provider: "subbuzz", Format: "srt", HashMatch: true}, subs[0], "made for this file first")
	assert.Equal(t, 120, subs[1].Downloads)
	assert.Contains(t, f.find("GET /Items/m1/RemoteSearch/Subtitles/bul").Query, "isPerfectMatch=false")
}

func TestFetchSubtitle(t *testing.T) {
	f, c := loggedIn(t)
	f.raw("GET /Providers/Subtitles/Subtitles/subssabbz_1", "application/x-subrip", "1\n00:00:01,000 --> 00:00:02,000\nЗдравей\n")
	data, ext, err := c.FetchSubtitle(context.Background(), "subssabbz_1")
	require.NoError(t, err)
	assert.Equal(t, "srt", ext)
	assert.Contains(t, string(data), "Здравей")

	f.raw("GET /Providers/Subtitles/Subtitles/ass_1", "text/x-ass", "[Script Info]")
	_, ext, err = c.FetchSubtitle(context.Background(), "ass_1")
	require.NoError(t, err)
	assert.Equal(t, "ass", ext)

	_, _, err = c.FetchSubtitle(context.Background(), "missing")
	assert.Error(t, err)
}

// A subtitle search waits on other sites: it may take longer than other
// calls.
func TestSearchSubtitlesSlow(t *testing.T) {
	f, c := loggedIn(t)
	c.APITimeout = 50 * time.Millisecond
	f.on("GET /Items/m1/RemoteSearch/Subtitles/bul", func(*http.Request, map[string]any) (int, any) {
		time.Sleep(150 * time.Millisecond)
		return 200, []any{}
	})
	_, err := c.SearchSubtitles(context.Background(), "m1", "bul")
	require.NoError(t, err)
	f.on("GET /Items/m1", func(*http.Request, map[string]any) (int, any) {
		time.Sleep(150 * time.Millisecond)
		return 200, map[string]any{}
	})
	_, err = c.Item(context.Background(), "m1")
	assert.Error(t, err, "other calls keep their bound")
}
