package jellyfin

import (
	"context"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPlaySourceInfo(t *testing.T) {
	f, c := loggedIn(t)
	info := playbackInfo(false, "/videos/m1/master.m3u8?PlaySessionId=ps1&TranscodeReasons=ContainerNotSupported,AudioCodecNotSupported")
	ms := info["MediaSources"].([]any)[0].(map[string]any)
	ms["Container"], ms["Bitrate"] = "mkv", 72_000_000
	ms["MediaStreams"].([]any)[0] = map[string]any{"Type": "Video", "Index": 0, "Codec": "hevc", "Width": 3840, "Height": 2160,
		"BitRate": 68_000_000, "RealFrameRate": 23.976, "VideoRangeType": "DOVIWithHDR10"}
	f.json("POST /Items/m1/PlaybackInfo", info)
	src, err := c.Play(context.Background(), "m1", caps, PlayOptions{DirectPlay: true})
	require.NoError(t, err)
	assert.Equal(t, SourceInfo{Container: "mkv", Bitrate: 72_000_000, VideoCodec: "hevc", Width: 3840, Height: 2160,
		FPS: 23.976, VideoRange: "DOVIWithHDR10", VideoBitrate: 68_000_000,
		Reasons: []string{"ContainerNotSupported", "AudioCodecNotSupported"}}, src.Info)
}

func TestTranscodeFindsTheItemsSession(t *testing.T) {
	f, c := loggedIn(t)
	f.on("GET /Sessions", func(r *http.Request, _ map[string]any) (int, any) {
		assert.Equal(t, "dev1", r.URL.Query().Get("deviceId"))
		return 200, []any{
			map[string]any{"NowPlayingItem": map[string]any{"Id": "other"}, "PlayState": map[string]any{"MediaSourceId": "other"},
				"TranscodingInfo": map[string]any{"Framerate": 5}},
			map[string]any{"NowPlayingItem": map[string]any{"Id": "m1"}, "PlayState": map[string]any{"MediaSourceId": "ms1"},
				"TranscodingInfo": map[string]any{"VideoCodec": "h264", "AudioCodec": "aac", "Container": "mp4",
					"IsVideoDirect": false, "IsAudioDirect": false, "Framerate": 31.5, "CompletionPercentage": 12.5,
					"Bitrate": 40_000_000, "Width": 3840, "Height": 2160, "HardwareAccelerationType": "vaapi",
					"TranscodeReasons": []string{"VideoRangeTypeNotSupported"}}},
		}
	})
	tc, ok, err := c.Transcode(context.Background(), "m1", "ms1")
	require.NoError(t, err)
	require.True(t, ok)
	assert.Equal(t, Transcode{VideoCodec: "h264", AudioCodec: "aac", Container: "mp4", HWAccel: "vaapi", FPS: 31.5,
		Completion: 12.5, Bitrate: 40_000_000, Width: 3840, Height: 2160, Reasons: []string{"VideoRangeTypeNotSupported"}}, tc)
}

func TestTranscodeNoneWhenPlayedDirectly(t *testing.T) {
	f, c := loggedIn(t)
	f.json("GET /Sessions", []any{
		map[string]any{"NowPlayingItem": map[string]any{"Id": "m1"}, "PlayState": map[string]any{"MediaSourceId": "ms1"}},
	})
	_, ok, err := c.Transcode(context.Background(), "m1", "ms1")
	require.NoError(t, err)
	assert.False(t, ok)
}

func TestTranscodeReasonsAsOneString(t *testing.T) {
	assert.Equal(t, []string{"ContainerNotSupported", "AudioCodecNotSupported"},
		reasonList([]byte(`"ContainerNotSupported,AudioCodecNotSupported"`)))
	assert.Nil(t, reasonList(nil))
}
