# Add several torrent files at once

## Intent

A series often comes as one .torrent per episode or per season. Today the
Add page takes one torrent per submit, so adding a season means filling the
form again and again. Let one submit take many torrents, all under one title.

## Goals

- The Add page's torrent input accepts several files.
- Every file becomes its own download with the same kind, title and year, so
  they land in one show (the library files by `<Title> (<Year>)`).
- With 2 or more torrents, the page lists one row per torrent: the episode
  code read from the file name (`subtitles.EpisodeCode`: S01E02, 1x02), the
  file name, and a subtitle picker for that torrent. One language select
  serves all rows. No code found shows "—".
- Each row's subtitles go to that torrent's download. A subtitle whose name
  has no episode code takes the code from its torrent's file name.
- A single torrent behaves exactly as today.

## Non-goals

- A title per file.
- Reading episode codes from the file list inside a torrent.
- Matching loose subtitles to torrents by guessing.

## Constraints

- At most 50 torrents per submit; more is refused.
- Torrents: 3 MB at most, alone or a whole batch together (was 10 MB).
  Subtitles: 20 MB at most together per submit; 2 MB per file stays.
- A magnet together with files is refused.
- Limit messages (torrent size, subtitle size and count, batch count,
  request size, batch torrent size) hold no numbers in the i18n files; each
  number comes from its Go constant through a placeholder.
- Partial failure: every file that can be added is added. If any fail, the
  Add page comes back listing each failed file name with its reason. If all
  succeed, redirect to `/downloads` as now. Re-adding a duplicate is
  harmless (Add returns the existing download).

## Approaches

1. One shared title, subtitles per torrent row keyed by its position
   (chosen). No guessing which download a subtitle belongs to.
2. Subtitles only for a single torrent; add the rest later on the show
   page. Simpler, but no subtitles until the download is done.
3. Server matches loose subtitles to torrents by episode. Needs rules for
   no-match and multi-match cases.

The user picked 1 after suggesting the episode code be read from the
torrent's file name.

## Left to the builder

- Form field names for per-row subtitles (e.g. `subtitles_<i>` matching the
  i-th `torrent` file).
- How a code-less subtitle gets its code (e.g. prefixing the code to the
  upload's name before `prepareAll`).
- Tests: a batch of 2, a batch with one bad file, per-row subtitles landing
  on the right download, a code-less subtitle taking its torrent's code,
  over 50 files refused.
