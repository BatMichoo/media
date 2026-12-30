package handlers

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/BatMichoo/media/internal/jellyfin"
)

func showItem(id, title string) jellyfin.Item {
	return jellyfin.Item{ID: id, Type: jellyfin.TypeSeries, Name: title, Path: "/data/library/Shows/" + title}
}

func TestItemFolder(t *testing.T) {
	f, ok := itemFolder(movie("Dune", "Dune (2021)", 2021))
	assert.True(t, ok)
	assert.Equal(t, "library/Movies/Dune (2021)", f)
	f, ok = itemFolder(showItem("s", "Severance"))
	assert.True(t, ok)
	assert.Equal(t, "library/Shows/Severance", f)
	_, ok = itemFolder(jellyfin.Item{Type: jellyfin.TypeMovie, Path: "/data/library/Movies/loose.mkv"})
	assert.False(t, ok, "a file loose in Movies/ is no title's folder")
	_, ok = itemFolder(jellyfin.Item{Type: jellyfin.TypeEpisode, Path: "/data/library/Shows/S/e.mkv"})
	assert.False(t, ok)
}

// The movie page has a delete button only for the one who downloaded it.
func TestMovieDeleteButton(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	_, doc := a.get(t, "/movies/"+m.ID)
	assert.Equal(t, 0, doc.Find(".delete-button").Length(), "not theirs")

	a.dl.owners = map[string][2]int{"library/Movies/Dune (2021)": {1, 0}}
	_, doc = a.get(t, "/movies/"+m.ID)
	b := doc.Find(".delete-button")
	require.Equal(t, 1, b.Length())
	assert.Equal(t, "/library/"+m.ID+"/delete", b.AttrOr("hx-get", ""))
	assert.Equal(t, "Delete movie…", b.Text())
	assert.Equal(t, 1, doc.Find("section.manage .delete-button").Length(), "at the end, in Manage")
	assert.Equal(t, 0, doc.Find(".detail .delete-button").Length(), "not by Play")
}

func TestShowDeleteButton(t *testing.T) {
	a := newApp(t)
	s := showItem("show1", "Severance")
	a.cat.items[s.ID] = s
	a.dl.owners = map[string][2]int{"library/Shows/Severance": {1, 1}}
	_, doc := a.get(t, "/shows/"+s.ID)
	assert.Equal(t, "Delete the seasons you downloaded…", doc.Find(".delete-button").Text())
	a.dl.owners["library/Shows/Severance"] = [2]int{2, 0}
	_, doc = a.get(t, "/shows/"+s.ID)
	assert.Equal(t, "Delete show…", doc.Find(".delete-button").Text())
}

func TestDeleteSheetAndDelete(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	a.dl.owners = map[string][2]int{"library/Movies/Dune (2021)": {1, 0}}
	w, doc := a.get(t, "/library/"+m.ID+"/delete")
	require.Equal(t, 200, w.Code)
	assert.Contains(t, doc.Find(".sheet-form p").Text(), "Dune (2021)")
	assert.Equal(t, "/library/"+m.ID+"/delete", doc.Find("form").AttrOr("hx-post", ""))
	_, focus := doc.Find(".sheet-cancel").Attr("autofocus")
	assert.True(t, focus, "the sheet opens on Cancel")

	w, _ = a.post(t, "/library/"+m.ID+"/delete", nil)
	assert.Equal(t, 204, w.Code)
	assert.Equal(t, "/movies", w.Header().Get("HX-Redirect"))
	assert.Equal(t, []string{"library/Movies/Dune (2021)"}, a.dl.deleted)
}

func TestDeleteShowPartLeavesShow(t *testing.T) {
	a := newApp(t)
	s := showItem("show1", "Severance")
	a.cat.items[s.ID] = s
	a.dl.owners = map[string][2]int{"library/Shows/Severance": {1, 1}}
	w, _ := a.post(t, "/library/"+s.ID+"/delete", nil)
	assert.Equal(t, 204, w.Code)
	assert.Equal(t, "/shows/"+s.ID, w.Header().Get("HX-Redirect"), "others' seasons stay")
}

// Someone else's download: refused, even asked directly.
func TestDeleteNotYours(t *testing.T) {
	a := newApp(t)
	m := movie("Dune", "Dune (2021)", 2021)
	a.cat.items[m.ID] = m
	a.dl.owners = map[string][2]int{"library/Movies/Dune (2021)": {0, 1}}
	w, _ := a.get(t, "/library/"+m.ID+"/delete")
	assert.Equal(t, 403, w.Code)
	w, _ = a.post(t, "/library/"+m.ID+"/delete", nil)
	assert.Equal(t, 403, w.Code)
	assert.Empty(t, a.dl.deleted)
	w, _ = a.post(t, "/library/nope/delete", nil)
	assert.Equal(t, 404, w.Code)
}
