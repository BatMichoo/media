package downloads

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestNfoBitrate(t *testing.T) {
	const size = 9_000_000_000 // 9 GB
	cases := []struct {
		name, text string
		want       int64 // bits per second; 0: not known
	}{
		{"mediainfo overall", `
General
Format                                   : Matroska
Duration                                 : 2 h 35 min
Overall bit rate                         : 12.3 Mb/s

Video
Bit rate                                 : 11.0 Mb/s
`, 12_300_000},
		{"mediainfo kb/s with spaces", "Overall bit rate : 10 500 kb/s\n", 10_500_000},
		{"video and audio tracks summed", `
Video
Bit rate                                 : 9 800 kb/s
Maximum bit rate                         : 40.0 Mb/s
Audio #1
Bit rate mode                            : Constant
Bit rate                                 : 640 kb/s
Audio #2
Bit rate                                 : 224 kb/s
`, 10_664_000},
		{"scene style", "  VIDEO BITRATE ......: 8.5 Mbps\n  AUDIO BITRATE ......: 448 Kbps\n", 8_948_000},
		{"bitrate one word", "Bitrate: 6,5 Mbit/s\n", 6_500_000},
		{"thousands comma", "Bitrate: 6,500 kbps\n", 6_500_000},
		{"duration in h and min", "Duration : 2 h 30 min\n", size * 8 / 9000},
		{"runtime clock", "RUNTIME.....: 01:40:00\n", size * 8 / 6000},
		{"runtime minutes", "Runtime: 150 min\n", size * 8 / 9000},
		{"duration with seconds", "Duration : 1h 30mn 0s\n", size * 8 / 5400},
		{"overall wins over a duration", "Duration : 2 h 30 min\nOverall bit rate : 12 Mb/s\n", 12_000_000},
		{"nothing useful", "Greetz to all our friends\nSize: 9 GB\n", 0},
		{"empty", "", 0},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, nfoBitrate(c.text, size), c.name)
	}
}
