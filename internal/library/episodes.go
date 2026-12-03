package library

import (
	"regexp"
	"strconv"
	"strings"
)

var (
	// "S01E02", "s1e2", "S01.E02", "S01_E02".
	seTag = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])s(\d{1,2})[ ._-]?e(\d{1,3})(?:[^0-9]|$)`)
	// "2x05" (not "1920x1080").
	xTag = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(\d{1,2})x(\d{2,3})(?:[^0-9]|$)`)
)

// episodeNumber is the season and episode a file's name gives.
func episodeNumber(name string) (season, episode int, ok bool) {
	m := seTag.FindStringSubmatch(name)
	if m == nil {
		m = xTag.FindStringSubmatch(name)
	}
	if m == nil {
		return 0, 0, false
	}
	season, _ = strconv.Atoi(m[1])
	episode, _ = strconv.Atoi(m[2])
	return season, episode, true
}

// EpisodeLess orders a series' files for watching: by season and episode,
// the ones without them after, by name (numbers in it as numbers).
func EpisodeLess(a, b string) bool {
	sa, ea, oka := episodeNumber(a)
	sb, eb, okb := episodeNumber(b)
	switch {
	case oka && okb && (sa != sb || ea != eb):
		if sa != sb {
			return sa < sb
		}
		return ea < eb
	case oka != okb:
		return oka
	}
	return naturalLess(a, b)
}

// naturalLess compares names ignoring case, runs of digits as numbers:
// "Episode 2" before "Episode 10".
func naturalLess(a, b string) bool {
	a, b = strings.ToLower(a), strings.ToLower(b)
	for a != "" && b != "" {
		ca, ra := chunk(a)
		cb, rb := chunk(b)
		if ca != cb {
			na, errA := strconv.Atoi(ca)
			nb, errB := strconv.Atoi(cb)
			if errA == nil && errB == nil && na != nb {
				return na < nb
			}
			return ca < cb
		}
		a, b = ra, rb
	}
	return len(a) < len(b)
}

// chunk splits off s's leading run of digits, or of anything else.
func chunk(s string) (head, rest string) {
	digit := s[0] >= '0' && s[0] <= '9'
	i := 1
	for i < len(s) && (s[i] >= '0' && s[i] <= '9') == digit {
		i++
	}
	return s[:i], s[i:]
}
