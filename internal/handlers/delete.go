package handlers

import (
	"fmt"
	"log"
	"net/http"
	"path"
	"strings"

	"github.com/BatMichoo/theme"
	"github.com/gin-gonic/gin"

	"github.com/BatMichoo/media/internal/i18n"
	"github.com/BatMichoo/media/internal/jellyfin"
)

// Deleting a movie or a show from its page: only what the person added
// through the app goes, files and download both; others' downloads and
// files put there by hand stay.

// What a delete button says: "" none (nothing of the person's there),
// deleteMovie, deleteShow (all of it is theirs) or deleteMine (seasons of
// a show, others' stay).
const (
	deleteMovie = "movie"
	deleteShow  = "show"
	deleteMine  = "mine"
)

// itemFolder is a movie's or a show's folder in the library, relative to
// the data folder ("library/Movies/Dune (2021)"); ok is false for other
// items and paths outside the library.
func itemFolder(it jellyfin.Item) (folder string, ok bool) {
	rel, ok := libraryPath(it.Path)
	if !ok {
		return "", false
	}
	switch it.Type {
	case jellyfin.TypeMovie, jellyfin.TypeVideo:
		rel = path.Dir(rel)
	case jellyfin.TypeSeries:
	default:
		return "", false
	}
	if strings.Count(rel, "/") != 2 {
		return "", false // not a title's own folder
	}
	return rel, true
}

// deleteKind is what the item page's delete button says for this person.
func (h *web) deleteKind(c *gin.Context, it jellyfin.Item) string {
	folder, ok := itemFolder(it)
	if !ok {
		return ""
	}
	mine, others, err := h.d.Downloads.Owners(c.Request.Context(), folder, CurrentUser(c))
	if err != nil {
		log.Printf("delete owners %s: %v", it.ID, err)
		return ""
	}
	switch {
	case mine == 0:
		return ""
	case it.Type == jellyfin.TypeSeries && others > 0:
		return deleteMine
	case it.Type == jellyfin.TypeSeries:
		return deleteShow
	}
	return deleteMovie
}

type deleteView struct {
	Lang, ID, Kind, Message string
	Heading                 theme.SheetHeading
}

// deleteItem is the item of a delete request and what the person may
// delete of it; ok is false once it has answered.
func (h *web) deleteItem(c *gin.Context) (it jellyfin.Item, kind string, ok bool) {
	it, err := h.d.Catalog.Item(c.Request.Context(), c.Param("id"))
	if isNotFound(err) {
		c.Status(http.StatusNotFound)
		return it, "", false
	}
	if err != nil {
		log.Printf("delete %s: %v", c.Param("id"), err)
		c.Status(http.StatusBadGateway)
		return it, "", false
	}
	kind = h.deleteKind(c, it)
	if kind == "" {
		c.Status(http.StatusForbidden)
		return it, "", false
	}
	return it, kind, true
}

func (h *web) getDelete(c *gin.Context) {
	it, kind, ok := h.deleteItem(c)
	if !ok {
		return
	}
	l := lang(c)
	h.fragment(c, http.StatusOK, "media/delete-sheet", deleteView{Lang: l, ID: it.ID, Kind: kind,
		Message: fmt.Sprintf(i18n.T(l, "delete.message_"+kind), it.DisplayTitle()),
		Heading: theme.SheetHeading{Title: i18n.T(l, "delete."+kind), Lang: l}})
}

func (h *web) postDelete(c *gin.Context) {
	it, _, ok := h.deleteItem(c)
	if !ok {
		return
	}
	folder, _ := itemFolder(it) // deleteItem found one
	_, others, err := h.d.Downloads.DeleteOwn(c.Request.Context(), folder, CurrentUser(c))
	if err != nil {
		log.Printf("delete %s: %v", it.ID, err)
		c.Status(http.StatusInternalServerError)
		return
	}
	to := "/movies"
	switch {
	case it.Type == jellyfin.TypeSeries && others > 0:
		to = "/shows/" + it.ID
	case it.Type == jellyfin.TypeSeries:
		to = "/shows"
	}
	c.Header("HX-Redirect", to)
	c.Status(http.StatusNoContent)
}
