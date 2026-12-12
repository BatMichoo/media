package jellyfin

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
)

// Transcode is how Jellyfin's conversion of a playing item is going, from
// its session: how fast ffmpeg works (FPS against the file's own frame
// rate says whether it keeps up) and what it does to each stream.
type Transcode struct {
	VideoDirect bool // video copied as it is
	AudioDirect bool
	VideoCodec  string
	AudioCodec  string
	Container   string
	HWAccel     string // Jellyfin's HardwareAccelerationType; "" = CPU
	FPS         float64
	Completion  float64 // percent of the item converted so far
	Bitrate     int     // bits per second
	Width       int
	Height      int
	Reasons     []string
}

// Transcode finds the conversion for an item playing from mediaSourceID.
// ok is false when Jellyfin isn't converting it (played directly, or the
// conversion has ended). Every person plays through the app's one device,
// and Jellyfin keeps one session per device: with two people watching at
// once, it is whoever reported last.
func (c *Client) Transcode(ctx context.Context, itemID, mediaSourceID string) (t Transcode, ok bool, err error) {
	var sessions []struct {
		NowPlayingItem  *struct{ Id string }
		PlayState       struct{ MediaSourceId string }
		TranscodingInfo *struct {
			AudioCodec, VideoCodec, Container string
			IsVideoDirect, IsAudioDirect      bool
			Bitrate, Width, Height            int
			Framerate, CompletionPercentage   float64
			HardwareAccelerationType          string
			TranscodeReasons                  json.RawMessage
		}
	}
	if err := c.get(ctx, "/Sessions", url.Values{"deviceId": {c.DeviceID}}, &sessions); err != nil {
		return Transcode{}, false, err
	}
	for _, s := range sessions {
		ti := s.TranscodingInfo
		if ti == nil || s.NowPlayingItem == nil || !strings.EqualFold(s.NowPlayingItem.Id, itemID) {
			continue
		}
		if mediaSourceID != "" && !strings.EqualFold(s.PlayState.MediaSourceId, mediaSourceID) {
			continue
		}
		return Transcode{
			VideoDirect: ti.IsVideoDirect, AudioDirect: ti.IsAudioDirect,
			VideoCodec: ti.VideoCodec, AudioCodec: ti.AudioCodec, Container: ti.Container,
			HWAccel: ti.HardwareAccelerationType, FPS: ti.Framerate, Completion: ti.CompletionPercentage,
			Bitrate: ti.Bitrate, Width: ti.Width, Height: ti.Height,
			Reasons: reasonList(ti.TranscodeReasons),
		}, true, nil
	}
	return Transcode{}, false, nil
}

// reasonList reads TranscodeReasons as Jellyfin sends it: a list of
// names (10.9 and later) or one comma-separated string (earlier).
func reasonList(raw json.RawMessage) []string {
	var list []string
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var one string
	if json.Unmarshal(raw, &one) == nil && one != "" {
		return strings.Split(one, ",")
	}
	return nil
}
