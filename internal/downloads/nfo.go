package downloads

import (
	"regexp"
	"strconv"
	"strings"
)

// An .nfo is a release's description: often a MediaInfo dump ("Overall
// bit rate : 12.3 Mb/s"), or the group's own lines ("VIDEO BITRATE ...:
// 8.5 Mbps", "RUNTIME: 01:40:00"). nfoBitrate reads the video's bit rate
// from one, so Watch now can tell whether the download keeps ahead.

var (
	// "Label ....: value", the label in words, dots or spaces before the colon.
	nfoLine = regexp.MustCompile(`^\s*([a-z][a-z0-9 #/()]*?)[\s.]*[:=]\s*(.+)$`)
	// "12.3 Mb/s", "10 500 kb/s", "8.5 Mbps", "6,5 Mbit/s".
	nfoRate = regexp.MustCompile(`^(\d[\d .,]*?)\s*([kmg]?)(?:b/s|bps|bit/s|bits/s)\b`)
	// A track's own bit rate: not its mode, maximum or nominal one.
	nfoTrackRate = regexp.MustCompile(`^(?:video |audio )?bit ?rate$`)
	nfoClock     = regexp.MustCompile(`(\d+):(\d{2})(?::(\d{2}))?`)
	nfoHours     = regexp.MustCompile(`(\d+)\s*(?:h|hr|hrs|hours?)\b`)
	nfoMinutes   = regexp.MustCompile(`(\d+)\s*(?:mn|min|mins|minutes?|m)\b`)
	nfoSeconds   = regexp.MustCompile(`(\d+)\s*(?:s|sec|secs|seconds?)\b`)
	thousands    = regexp.MustCompile(`^\d{1,3}(,\d{3})+$`)
)

var durationLabels = map[string]bool{"duration": true, "runtime": true, "run time": true,
	"length": true, "playtime": true, "play time": true}

// nfoBitrate is the bit rate (bits per second) an .nfo gives for a video
// of size bytes: its overall bit rate, else its tracks' added up, else
// the size over its running time. 0 when it says none of these.
func nfoBitrate(text string, size int64) int64 {
	var overall, tracks, seconds int64
	for _, raw := range strings.Split(text, "\n") {
		m := nfoLine.FindStringSubmatch(strings.ToLower(strings.TrimRight(raw, "\r")))
		if m == nil {
			continue
		}
		label, value := strings.Join(strings.Fields(m[1]), " "), strings.TrimSpace(m[2])
		switch {
		case strings.Contains(label, "overall bit rate") || strings.Contains(label, "overall bitrate"):
			if r := parseRate(value); r > 0 && overall == 0 {
				overall = r
			}
		case nfoTrackRate.MatchString(label):
			tracks += parseRate(value)
		case durationLabels[label] && seconds == 0:
			seconds = parseDuration(value)
		}
	}
	switch {
	case overall > 0:
		return overall
	case tracks > 0:
		return tracks
	case seconds > 0 && size > 0:
		return size * 8 / seconds
	}
	return 0
}

// parseRate is "12.3 Mb/s" in bits per second; 0 when it isn't a rate.
func parseRate(v string) int64 {
	m := nfoRate.FindStringSubmatch(v)
	if m == nil {
		return 0
	}
	num := strings.ReplaceAll(strings.TrimSpace(m[1]), " ", "")
	if thousands.MatchString(num) {
		num = strings.ReplaceAll(num, ",", "")
	} else {
		num = strings.ReplaceAll(num, ",", ".")
	}
	f, err := strconv.ParseFloat(num, 64)
	if err != nil || f <= 0 {
		return 0
	}
	switch m[2] {
	case "k":
		f *= 1e3
	case "m":
		f *= 1e6
	case "g":
		f *= 1e9
	}
	return int64(f + 0.5)
}

// parseDuration is "2 h 35 min", "1h 30mn 0s", "01:40:00" or "150 min"
// in seconds; 0 when it isn't one.
func parseDuration(v string) int64 {
	if m := nfoClock.FindStringSubmatch(v); m != nil {
		h, _ := strconv.ParseInt(m[1], 10, 64)
		mins, _ := strconv.ParseInt(m[2], 10, 64)
		s, _ := strconv.ParseInt(m[3], 10, 64) // "" is 0
		return h*3600 + mins*60 + s
	}
	n := func(re *regexp.Regexp) int64 {
		if m := re.FindStringSubmatch(v); m != nil {
			x, _ := strconv.ParseInt(m[1], 10, 64)
			return x
		}
		return 0
	}
	return n(nfoHours)*3600 + n(nfoMinutes)*60 + n(nfoSeconds)
}
