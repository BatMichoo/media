package jellyfin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Subbuzz is the Jellyfin plugin that finds subtitles on subtitle sites;
// Jellyfin's subtitle search answers through it.
const (
	subbuzzName = "subbuzz"
	subbuzzGUID = "5aeab01b-2ef8-45c6-bb6b-16ce9cb268d4"
	subbuzzRepo = "https://raw.githubusercontent.com/josdion/subbuzz/master/repo/jellyfin_12.json"
)

// subbuzzSites are the subtitle sites searched: those that need no
// account or API key, the two Bulgarian ones among them. OpenSubtitles
// needs an account; SubDL and SubSource an API key; Titlovi a login;
// Addic7ed limits and blocks visitors without one.
var subbuzzSites = map[string]bool{
	"EnableSubssabbz":     true,
	"EnableSubsunacsNet":  true,
	"EnableYifySubtitles": true,
	"EnableSubf2m":        true,
	"EnableOpenSubtitles": false,
	"EnableSubdlCom":      false,
	"EnableSubSource":     false,
	"EnableTitloviCom":    false,
	"EnableAddic7ed":      false,
}

// errPluginPending means the plugin is on its way: being installed, or
// waiting for Jellyfin to restart. Trying again later finishes the job.
var errPluginPending = errors.New("subtitle plugin not active yet")

// EnsureSubtitlePlugin installs and configures Subbuzz, changing only
// what differs. It takes several calls: the first adds the plugin's
// repository and asks Jellyfin to install it, a later one restarts
// Jellyfin once the plugin waits for that, and one after sets the sites.
// Until then it returns an error, so it is meant to be retried.
func (c *Client) EnsureSubtitlePlugin(ctx context.Context) error {
	if !c.Ready() {
		return errors.New("jellyfin not set up yet")
	}
	if err := c.ensureRepository(ctx); err != nil {
		return fmt.Errorf("plugin repository: %w", err)
	}
	var plugins []struct{ Id, Name, Status string }
	if err := c.get(ctx, "/Plugins", nil, &plugins); err != nil {
		return err
	}
	var id, status string
	for _, p := range plugins {
		if sameGUID(p.Id, subbuzzGUID) {
			id, status = p.Id, p.Status
			break
		}
	}
	switch status {
	case "":
		q := url.Values{"assemblyGuid": {subbuzzGUID}, "repositoryUrl": {subbuzzRepo}}
		if err := c.post(ctx, "/Packages/Installed/"+subbuzzName, q, nil, nil); err != nil {
			return fmt.Errorf("install %s: %w", subbuzzName, err)
		}
		return fmt.Errorf("%w: installing %s", errPluginPending, subbuzzName)
	case "Restart":
		c.mu.Lock()
		again := c.restartedFor
		c.restartedFor = true
		c.mu.Unlock()
		if again {
			return fmt.Errorf("%s still waits for a restart after one", subbuzzName)
		}
		if err := c.post(ctx, "/System/Restart", nil, nil, nil); err != nil {
			return fmt.Errorf("restart for %s: %w", subbuzzName, err)
		}
		return fmt.Errorf("%w: restarting Jellyfin for %s", errPluginPending, subbuzzName)
	case "Active":
	default:
		return fmt.Errorf("%s is %s in Jellyfin", subbuzzName, status)
	}
	return c.ensureSubbuzzSites(ctx, id)
}

func (c *Client) ensureRepository(ctx context.Context) error {
	var repos []map[string]any
	if err := c.get(ctx, "/Repositories", nil, &repos); err != nil {
		return err
	}
	for _, r := range repos {
		if r["Url"] == subbuzzRepo {
			return nil
		}
	}
	repos = append(repos, map[string]any{"Name": subbuzzName, "Url": subbuzzRepo, "Enabled": true})
	return c.post(ctx, "/Repositories", nil, repos, nil)
}

func (c *Client) ensureSubbuzzSites(ctx context.Context, id string) error {
	p := "/Plugins/" + url.PathEscape(id) + "/Configuration"
	var cfg map[string]any
	if err := c.get(ctx, p, nil, &cfg); err != nil {
		return err
	}
	changed := false
	for k, v := range subbuzzSites {
		if cfg[k] != v {
			cfg[k] = v
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return c.post(ctx, p, nil, cfg, nil)
}

// sameGUID compares GUIDs written with or without dashes, in any case.
func sameGUID(a, b string) bool {
	norm := func(s string) string { return strings.ToLower(strings.ReplaceAll(s, "-", "")) }
	return norm(a) == norm(b)
}

// SubtitleSiteTimeout bounds a subtitle search or fetch: Jellyfin asks the
// subtitle sites one by one first, which takes some 20 s.
const SubtitleSiteTimeout = 90 * time.Second

// RemoteSubtitle is a subtitle file a subtitle site has for an item.
type RemoteSubtitle struct {
	ID, Name, Provider, Format string
	Downloads                  int
	HashMatch                  bool // made for this very file
}

// SearchSubtitles asks the subtitle sites (through Jellyfin and its
// plugin) for subtitles in lang, a three-letter code ("bul"), for one
// movie or episode: those made for this very file first.
func (c *Client) SearchSubtitles(ctx context.Context, itemID, lang string) ([]RemoteSubtitle, error) {
	var out []struct {
		Id, Name, ProviderName, Format string
		DownloadCount                  int
		IsHashMatch                    bool
	}
	p := "/Items/" + url.PathEscape(itemID) + "/RemoteSearch/Subtitles/" + url.PathEscape(lang)
	if err := c.get(slow(ctx, SubtitleSiteTimeout), p, url.Values{"isPerfectMatch": {"false"}}, &out); err != nil {
		return nil, err
	}
	subs := make([]RemoteSubtitle, 0, len(out))
	for _, s := range out {
		subs = append(subs, RemoteSubtitle{ID: s.Id, Name: s.Name, Provider: s.ProviderName,
			Format: s.Format, Downloads: s.DownloadCount, HashMatch: s.IsHashMatch})
	}
	sort.SliceStable(subs, func(i, j int) bool { return subs[i].HashMatch && !subs[j].HashMatch })
	return subs, nil
}

// subtitleTypes are the file types Jellyfin sends subtitles as, by MIME
// type; a type not among them is taken for SubRip.
var subtitleTypes = map[string]string{
	"application/x-subrip": "srt", "text/srt": "srt",
	"text/vtt":   "vtt",
	"text/x-ssa": "ssa", "application/x-ssa": "ssa",
	"text/x-ass": "ass", "application/x-ass": "ass",
}

// maxFetchedSubtitle bounds a fetched subtitle file (a film's is ~100 KB).
const maxFetchedSubtitle = 4 << 20

// FetchSubtitle gets the file of a subtitle SearchSubtitles found, and its
// type ("srt", "ass", ...). Jellyfin only fetches it: it can't keep it with
// the video, the library being read-only for it, so the app does.
func (c *Client) FetchSubtitle(ctx context.Context, subtitleID string) (data []byte, ext string, err error) {
	ctx, cancel := context.WithTimeout(ctx, SubtitleSiteTimeout)
	defer cancel()
	p := "/Providers/Subtitles/Subtitles/" + url.PathEscape(subtitleID)
	for attempt := 0; ; attempt++ {
		resp, err := c.raw(ctx, http.MethodGet, p, nil, nil)
		if err != nil {
			return nil, "", fmt.Errorf("GET %s: %w", p, err)
		}
		if resp.StatusCode == http.StatusUnauthorized && attempt == 0 {
			drain(resp)
			if err := c.Login(ctx); err != nil {
				return nil, "", err
			}
			continue
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			drain(resp)
			return nil, "", fmt.Errorf("GET %s: %s", p, resp.Status)
		}
		data, err = io.ReadAll(io.LimitReader(resp.Body, maxFetchedSubtitle+1))
		if err != nil {
			return nil, "", err
		}
		if len(data) > maxFetchedSubtitle {
			return nil, "", fmt.Errorf("subtitle %s is over %d bytes", subtitleID, maxFetchedSubtitle)
		}
		mt, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type"))
		ext = subtitleTypes[mt]
		if ext == "" {
			ext = "srt"
		}
		return data, ext, nil
	}
}
