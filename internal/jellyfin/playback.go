package jellyfin

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Caps is what the browser says it can play.
type Caps struct {
	Containers, VideoCodecs, AudioCodecs []string
	HLS                                  bool // native HLS (Safari); else hls.js
	HDR                                  bool // the screen shows HDR10 and HLG
}

// MaxBitrate caps what is sent to a player, in bits per second. It is
// above a 4K remux (60-100 Mbit/s) on purpose: the home network carries
// that, and a lower cap would force a full 4K conversion (the slow path,
// and HDR lost) on a remux an HEVC player could take with its video
// copied.
const MaxBitrate = 120_000_000

// sdrRanges and hdrRanges are the HEVC video ranges an SDR and an HDR
// screen are sent as they are (Jellyfin's VideoRangeType names). Dolby
// Vision and HDR10+ play as their base (SDR, HDR10 or HLG); Jellyfin drops
// the parts the player can't use. Dolby Vision without a fallback (DOVI)
// and anything HDR on an SDR screen is converted, tone-mapped to SDR.
const (
	sdrRanges = "SDR|DOVIWithSDR"
	hdrRanges = sdrRanges + "|HDR10|HLG|HDR10Plus|DOVIWithHDR10|DOVIWithHLG|DOVIWithHDR10Plus|DOVIWithEL|DOVIWithELHDR10Plus"
)

// Track is a subtitle or audio track.
type Track struct {
	Index   int
	Label   string
	Lang    string
	Image   bool // picture subtitles (PGS, VobSub): burned in by conversion
	Default bool
}

// Source is how to play an item: URL is relative to Jellyfin and carries
// no token.
type Source struct {
	Direct                       bool
	URL                          string
	PlaySessionID, MediaSourceID string
	Subtitles, Audio             []Track
	DurationSeconds              float64
	Info                         SourceInfo
}

// SourceInfo is what the file is and why Jellyfin converts it, for the
// player's stats.
type SourceInfo struct {
	Container    string
	Bitrate      int // bits per second, the whole file
	VideoCodec   string
	Width        int
	Height       int
	FPS          float64
	VideoRange   string   // Jellyfin's VideoRangeType: SDR, HDR10, DOVIWithHDR10…
	VideoBitrate int      // bits per second
	Reasons      []string // why it isn't played directly (Jellyfin's TranscodeReasons)
}

// Profile is the device profile for these caps: play directly what the
// browser supports, otherwise HLS with H.264 and AAC; text subtitles are
// fetched separately, picture subtitles burned in. A browser that plays
// HEVC gets it copied into the HLS stream when only the audio or the
// container needs changing; conversion is always to H.264, since the GPU
// is too slow to encode 4K HEVC. HDR goes only to an HDR screen; any other
// gets it tone-mapped.
func Profile(c Caps) map[string]any {
	hlsVideo := "h264"
	codecProfiles := []map[string]any{}
	if slices.Contains(c.VideoCodecs, "hevc") {
		hlsVideo = "h264,hevc" // the first is the one converted to
		ranges := sdrRanges
		if c.HDR {
			ranges = hdrRanges
		}
		codecProfiles = append(codecProfiles, map[string]any{
			"Type": "Video", "Codec": "hevc",
			"Conditions": []map[string]any{{
				"Condition": "EqualsAny", "Property": "VideoRangeType", "Value": ranges, "IsRequired": false,
			}},
		})
	}
	subs := []map[string]any{}
	for _, f := range []string{"vtt", "srt", "subrip", "ass", "ssa"} {
		subs = append(subs, map[string]any{"Format": f, "Method": "External"})
	}
	for _, f := range []string{"pgssub", "dvdsub", "dvbsub", "vobsub"} {
		subs = append(subs, map[string]any{"Format": f, "Method": "Encode"})
	}
	return map[string]any{
		"Name":                "media",
		"MaxStreamingBitrate": MaxBitrate,
		"DirectPlayProfiles": []map[string]any{{
			"Type":       "Video",
			"Container":  strings.Join(c.Containers, ","),
			"VideoCodec": strings.Join(c.VideoCodecs, ","),
			"AudioCodec": strings.Join(c.AudioCodecs, ","),
		}},
		"TranscodingProfiles": []map[string]any{{
			"Container": "mp4", "Type": "Video", "VideoCodec": hlsVideo, "AudioCodec": "aac",
			"Protocol": "hls", "Context": "Streaming", "MaxAudioChannels": "2", "BreakOnNonKeyFrames": true,
		}},
		"CodecProfiles":    codecProfiles,
		"SubtitleProfiles": subs,
	}
}

// PlayOptions is what to play: the media source and tracks (nil audio =
// the file's default, nil subtitle = none) and where to start. Jellyfin
// takes the track indexes only together with MediaSourceID; without it
// they are ignored. Without DirectPlay the file itself is never sent: a
// browser plays its default audio track whatever was asked, so another
// track needs a stream of its own.
type PlayOptions struct {
	MediaSourceID string
	Audio, Sub    *int
	Start         float64
	DirectPlay    bool
}

// Play asks Jellyfin how to play an item in this browser.
func (c *Client) Play(ctx context.Context, itemID string, caps Caps, o PlayOptions) (Source, error) {
	body := map[string]any{
		"UserId":              c.uid(),
		"StartTimeTicks":      int64(o.Start * ticksPerSecond),
		"MaxStreamingBitrate": MaxBitrate,
		"EnableDirectPlay":    o.DirectPlay,
		"EnableDirectStream":  true,
		"EnableTranscoding":   true,
		"AutoOpenLiveStream":  true,
		"DeviceProfile":       Profile(caps),
	}
	if o.MediaSourceID != "" {
		body["MediaSourceId"] = o.MediaSourceID
	}
	if o.Audio != nil {
		body["AudioStreamIndex"] = *o.Audio
	}
	if o.Sub != nil {
		body["SubtitleStreamIndex"] = *o.Sub
	} else {
		body["SubtitleStreamIndex"] = -1
	}
	var out struct {
		PlaySessionId string
		MediaSources  []struct {
			Id                 string
			SupportsDirectPlay bool
			TranscodingUrl     string
			RunTimeTicks       int64
			Container          string
			Bitrate            int
			MediaStreams       []mediaStream
		}
	}
	if err := c.post(ctx, "/Items/"+url.PathEscape(itemID)+"/PlaybackInfo", nil, body, &out); err != nil {
		return Source{}, err
	}
	if len(out.MediaSources) == 0 {
		return Source{}, fmt.Errorf("jellyfin: no way to play %s", itemID)
	}
	ms := out.MediaSources[0]
	src := Source{
		PlaySessionID:   out.PlaySessionId,
		MediaSourceID:   ms.Id,
		DurationSeconds: float64(ms.RunTimeTicks) / ticksPerSecond,
		Info:            SourceInfo{Container: ms.Container, Bitrate: ms.Bitrate},
	}
	switch {
	case ms.SupportsDirectPlay:
		src.Direct = true
		q := url.Values{"static": {"true"}, "mediaSourceId": {ms.Id}, "playSessionId": {out.PlaySessionId}}
		src.URL = "/Videos/" + url.PathEscape(itemID) + "/stream?" + q.Encode()
	case ms.TranscodingUrl != "":
		src.URL = StripToken(ms.TranscodingUrl)
		src.Info.Reasons = transcodeReasons(ms.TranscodingUrl)
	default:
		return Source{}, fmt.Errorf("jellyfin: %s can't be played here", itemID)
	}
	src.Subtitles, src.Audio = tracks(ms.MediaStreams)
	for _, s := range ms.MediaStreams {
		if s.Type != "Video" {
			continue
		}
		fps := s.RealFrameRate
		if fps == 0 {
			fps = s.AverageFrameRate
		}
		src.Info.VideoCodec, src.Info.Width, src.Info.Height = s.Codec, s.Width, s.Height
		src.Info.FPS, src.Info.VideoRange, src.Info.VideoBitrate = fps, s.VideoRangeType, s.BitRate
		break
	}
	return src, nil
}

// mediaStream is one stream of an item as Jellyfin lists it.
type mediaStream struct {
	Type, Codec, Language, DisplayTitle string
	Index                               int
	IsDefault, IsTextSubtitleStream     bool
	Width, Height, BitRate              int
	RealFrameRate, AverageFrameRate     float64
	VideoRangeType                      string
}

// tracks splits an item's streams into subtitle and audio tracks.
func tracks(streams []mediaStream) (subs, audio []Track) {
	for _, s := range streams {
		t := Track{Index: s.Index, Label: s.DisplayTitle, Lang: s.Language, Default: s.IsDefault}
		switch s.Type {
		case "Subtitle":
			t.Image = !s.IsTextSubtitleStream
			subs = append(subs, t)
		case "Audio":
			audio = append(audio, t)
		}
	}
	return subs, audio
}

// Tracks is an item's media source (its first, the one Jellyfin plays)
// and that source's subtitle and audio tracks.
type Tracks struct {
	MediaSourceID    string
	Subtitles, Audio []Track
}

// Streams reads an item's media source and tracks: a plain read, unlike
// Play, which opens a play session.
func (c *Client) Streams(ctx context.Context, itemID string) (Tracks, error) {
	var out struct {
		MediaSources []struct {
			Id           string
			MediaStreams []mediaStream
		}
	}
	q := url.Values{"userId": {c.uid()}, "Fields": {"MediaSources"}}
	if err := c.get(ctx, "/Items/"+url.PathEscape(itemID), q, &out); err != nil {
		return Tracks{}, err
	}
	if len(out.MediaSources) == 0 {
		return Tracks{}, fmt.Errorf("jellyfin: no way to play %s", itemID)
	}
	ms := out.MediaSources[0]
	t := Tracks{MediaSourceID: ms.Id}
	t.Subtitles, t.Audio = tracks(ms.MediaStreams)
	return t, nil
}

// transcodeReasons reads TranscodeReasons from a transcoding URL
// ("ContainerNotSupported,AudioCodecNotSupported").
func transcodeReasons(raw string) []string {
	_, query, _ := strings.Cut(raw, "?")
	q, err := url.ParseQuery(query)
	if err != nil || q.Get("TranscodeReasons") == "" {
		return nil
	}
	return strings.Split(q.Get("TranscodeReasons"), ",")
}

// StripToken removes api_key / ApiKey query parameters (any case) from a
// URL, keeping the rest of it as it was.
func StripToken(raw string) string {
	base, query, found := strings.Cut(raw, "?")
	if !found {
		return raw
	}
	var kept []string
	for _, p := range strings.Split(query, "&") {
		name, _, _ := strings.Cut(p, "=")
		if n := strings.ToLower(name); n == "api_key" || n == "apikey" {
			continue
		}
		if p != "" {
			kept = append(kept, p)
		}
	}
	if len(kept) == 0 {
		return base
	}
	return base + "?" + strings.Join(kept, "&")
}

// Report tells Jellyfin about playback: "start", "progress" or
// "stopped". Stopped also ends any conversion for that session at once.
func (c *Client) Report(ctx context.Context, event, itemID, mediaSourceID, playSessionID string, positionSeconds float64) error {
	paths := map[string]string{
		"start":    "/Sessions/Playing",
		"progress": "/Sessions/Playing/Progress",
		"stopped":  "/Sessions/Playing/Stopped",
	}
	p, ok := paths[event]
	if !ok {
		return fmt.Errorf("jellyfin: unknown playback event %q", event)
	}
	body := map[string]any{
		"ItemId": itemID, "MediaSourceId": mediaSourceID, "PlaySessionId": playSessionID,
		"PositionTicks": int64(positionSeconds * ticksPerSecond), "CanSeek": true,
	}
	if err := c.post(ctx, p, nil, body, nil); err != nil {
		return err
	}
	if event != "stopped" {
		return nil
	}
	q := url.Values{"deviceId": {c.DeviceID}, "playSessionId": {playSessionID}}
	return c.send(ctx, http.MethodDelete, "/Videos/ActiveEncodings?"+q.Encode(), nil, nil, true)
}
