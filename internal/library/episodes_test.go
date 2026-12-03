package library

import (
	"sort"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestEpisodeOrder(t *testing.T) {
	names := []string{
		"Show/Season 2/Show.S02E01.mkv",
		"Show/Season 1/Show.S01E10.mkv",
		"Show/Season 1/Show.S01E02.mkv",
		"Show/Season 1/Show.S01E01.mkv",
		"Show/Extras/Making of.mkv",
	}
	sort.SliceStable(names, func(i, j int) bool { return EpisodeLess(names[i], names[j]) })
	assert.Equal(t, []string{
		"Show/Season 1/Show.S01E01.mkv",
		"Show/Season 1/Show.S01E02.mkv",
		"Show/Season 1/Show.S01E10.mkv",
		"Show/Season 2/Show.S02E01.mkv",
		"Show/Extras/Making of.mkv",
	}, names, "by season and episode; the unnumbered after")
}

func TestEpisodeNumbers(t *testing.T) {
	cases := map[string][2]int{
		"Show.S01E02.1080p.mkv":   {1, 2},
		"show s3e12 720p.mkv":     {3, 12},
		"Show - 2x05 - Title.mkv": {2, 5},
		"Show.S01.E07.mkv":        {1, 7},
		"Show_S10E100.mkv":        {10, 100},
	}
	for name, want := range cases {
		s, e, ok := episodeNumber(name)
		assert.True(t, ok, name)
		assert.Equal(t, want, [2]int{s, e}, name)
	}
	for _, name := range []string{"Movie.2160p.x265.mkv", "Show.1080p.mkv", "Show.Complete.Season.1/Show 1920x1080.mkv"} {
		_, _, ok := episodeNumber(name)
		assert.False(t, ok, name)
	}
}

func TestEpisodeOrderWithoutTags(t *testing.T) {
	names := []string{"Show/Episode 10.mkv", "Show/Episode 2.mkv", "Show/Episode 1.mkv"}
	sort.SliceStable(names, func(i, j int) bool { return EpisodeLess(names[i], names[j]) })
	assert.Equal(t, []string{"Show/Episode 1.mkv", "Show/Episode 2.mkv", "Show/Episode 10.mkv"}, names,
		"numbers in names compare as numbers")
}
