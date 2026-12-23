# Deleting movies and shows you downloaded

## Why

People add movies and shows through the app, but the only way to get rid
of one was the Downloads page. Deleting belongs on the movie or show
itself, and only the person who downloaded something should be able to
delete it from there.

## Design

- Movie page: "Delete movie", shown only when the movie's files came
  from a download the viewer added through the app.
- Show page: "Delete show" when every download behind the show is the
  viewer's; "Delete the seasons you downloaded" when some are someone
  else's (those stay).
- The button opens a confirmation sheet. Confirming does for each of the
  viewer's downloads what "Remove + delete files" on the Downloads page
  does: the torrent stops, its data and library links go, its row goes,
  Jellyfin rescans. Then the page goes to Movies, Shows, or back to the
  show when part of it remains.
- Ownership is checked on the server: a request for someone else's
  download is refused (403). Files that came from no download (put there
  by hand) never get a button.
- The Downloads page is unchanged.

## Approaches

Splitting a show by download (chosen) versus by season, or refusing
unless one person added all of it. By download matches how files are
recorded and lets each person clean up their own part.

## How

A title's folder (library/Movies/<title> or library/Shows/<title>) is
matched against the recorded download links; each download's added_by
says whose it is.
