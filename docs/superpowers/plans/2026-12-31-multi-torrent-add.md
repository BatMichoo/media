# Multi-torrent Add Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** One submit of the Add page takes many .torrent files under one title, each with its own subtitles; limit numbers in messages come from code constants.

**Architecture:** Task 1 lowers the upload limits and makes every limit message take its number from a Go constant through a placeholder. Task 2 makes `postAdd` read every `torrent` file part: one file keeps today's path, two or more is a batch where each file is one `Downloads.Add` call with the shared kind, title and year and its subtitles come from `subtitles_<i>`. Task 3 builds the per-torrent rows in `forms.js`. Nothing changes in how `internal/downloads` adds a download.

**Tech Stack:** Go, gin, html/template, plain JS, testify + goquery tests.

**Spec:** `docs/superpowers/specs/2026-12-31-multi-torrent-add-design.md`

## Global Constraints

- At most 50 torrents per submit (`maxBatch = 50`); more is refused before anything is added.
- `maxTorrent` drops from 10 MB to 3 MB (`3 << 20`), for one torrent and for a whole batch together.
- Subtitles in one request: at most `maxSubsTotal = 20 << 20` (20 MB) together, single or batch. Per-file `subtitles.MaxSize` (2 MB) and `downloads.MaxUploads` (30 per field) stay.
- Request body limit: `maxTorrent + maxSubsTotal + 64<<10`.
- The six limit messages hold no digits in either JSON file: `error.too_big`, `error.sub_size`, `error.sub_count`, `error.batch_count`, `error.request_too_big`, `error.batch_torrents_big`. Their numbers come from the constants through `%d` placeholders filled with `fmt.Sprintf`. No other message changes.
- A magnet together with any file is refused (`error.source`).
- One torrent: behaviour and existing tests as today, apart from the new limits.
- Episode code from a torrent's file name with `subtitles.EpisodeCode`; the JS mirrors its two patterns (`SxxEyy`, `NxNN`).
- All user-facing text in both `internal/i18n/en.json` and `bg.json`.

## Review Focus

- Batch with the old single `subtitles` field filled (no JS, or a stale form): refused with `error.batch_subs`, nothing added. Test in Task 2.
- Every file fails (e.g. bad title): page lists each, status 422, no "added" notice. Test in Task 2.
- Empty file parts (`Filename == "" && Size == 0`) don't count toward the batch or its positions. Test in Task 2.
- A movie batch: subtitle names are never given an episode code (only series). Test in Task 2.
- Bulgarian text with a file name and a number in a different order: placeholders use explicit indexes (`%[1]s`, `%[2]d`) so each language may reorder. Test in Task 1.

---

### Task 1: Limits from constants

**Files:**
- Modify: `internal/handlers/downloads.go` (constants, `errorText`, the two `error.too_big` spots in `postAdd`)
- Modify: `internal/i18n/en.json`, `internal/i18n/bg.json`
- Test: `internal/handlers/downloads_test.go`

**Interfaces:**
- Produces:
  - `const maxTorrent = 3 << 20`, `const maxSubsTotal = 20 << 20`, `const maxBatch = 50` (in `downloads.go`).
  - `func mb(n int) int { return n >> 20 }` — whole MB for a byte limit.
  - `var limitArgs = map[string][]any` — the numbers each limit key is filled with, after `InvalidError.Arg` when there is one:
    - `error.too_big`: `{mb(maxTorrent)}`
    - `error.sub_size`: `{mb(subtitles.MaxSize)}` (message also takes the file name first)
    - `error.sub_count`: `{downloads.MaxUploads}`
    - `error.batch_count`: `{maxBatch}`
    - `error.request_too_big`: `{mb(maxTorrent), mb(maxSubsTotal)}`
    - `error.batch_torrents_big`: `{mb(maxTorrent)}`
  - `errorText(l, err)` fills `Arg` (if not "") then `limitArgs[key]` into the message with `fmt.Sprintf` whenever there is at least one argument. Task 2 shows every limit message through `errorText(l, &downloads.InvalidError{Key: …})`.

- [ ] **Step 1: Write the failing tests.**

```go
func TestLimitMessagesFromConstants(t *testing.T) {
	keys := []string{"error.too_big", "error.sub_size", "error.sub_count", "error.batch_count", "error.request_too_big", "error.batch_torrents_big"}
	for _, l := range []string{"en", "bg"} {
		for _, k := range keys {
			raw := i18n.T(l, k)
			assert.NotEqual(t, k, raw, "%s has %s", l, k)
			assert.False(t, strings.ContainsAny(raw, "0123456789"), "%s %s holds a digit", l, k)
		}
	}
	en := func(key, arg string) string { return errorText("en", &downloads.InvalidError{Key: key, Arg: arg}) }
	assert.Contains(t, en("error.too_big", ""), "3 MB")
	assert.Contains(t, en("error.sub_count", ""), "30")
	assert.Contains(t, en("error.batch_count", ""), "50")
	assert.Contains(t, en("error.request_too_big", ""), "3 MB")
	assert.Contains(t, en("error.request_too_big", ""), "20 MB")
	assert.Contains(t, en("error.batch_torrents_big", ""), "3 MB")
	s := en("error.sub_size", "a.srt")
	assert.Contains(t, s, "a.srt")
	assert.Contains(t, s, "2 MB")
	b := errorText("bg", &downloads.InvalidError{Key: "error.sub_size", Arg: "a.srt"})
	assert.Contains(t, b, "a.srt")
	assert.Contains(t, b, "2 MB")
	assert.NotContains(t, b, "%!", "no Sprintf mistakes")
}
func TestAddTorrentTooBig(t *testing.T)  // one torrent of 3 MB + 1 byte: 413, error text == errorText("en", too_big), contains "3 MB"
func TestAddRequestTooBig(t *testing.T)  // magnet + 11 subtitle files of 2 MB (22 MB > 20 MB): 413, en error.request_too_big text, nothing added
```

- [ ] **Step 2: Run and see them fail.**
Run: `go test ./internal/handlers -run 'TestLimitMessages|TestAddTorrentTooBig|TestAddRequestTooBig' -v`
Expected: FAIL (digits in JSON, keys missing, 10 MB limit).

- [ ] **Step 3: Implement.**
  - JSON (en / bg):
    - `error.too_big`: `"That .torrent file is too big (%d MB at most)."` / `"Файлът .torrent е твърде голям (най-много %d MB)."`
    - `error.sub_size`: `"%[1]s is too big (%[2]d MB at most)."` / same form, keeping the current bg wording with the number swapped for `%[2]d`
    - `error.sub_count`: `"At most %d subtitle files at once."` / current bg with `%d`
    - `error.batch_count`: `"At most %d .torrent files at once."`
    - `error.request_too_big`: `"Too much at once: .torrent files up to %[1]d MB and subtitles up to %[2]d MB in total."`
    - `error.batch_torrents_big`: `"The .torrent files together are over %d MB."`
  - Constants, `mb`, `limitArgs` as in Interfaces; body limit `maxTorrent + maxSubsTotal + 64<<10`.
  - `errorText`: build `args` from `Arg` and `limitArgs[in.Key]`, then `fmt.Sprintf(msg, args...)` when `len(args) > 0`. Today's rule (only if the message has `%s`) goes away, so check every other key returned with an `Arg` has a placeholder: `grep -rn 'Arg:' internal` against the JSON.
  - `postAdd`: the two `i18n.T(l, "error.too_big")` become `errorText(l, &downloads.InvalidError{Key: …})`. The size-check one keeps `error.too_big`; the "multipart form couldn't be parsed" one becomes `error.request_too_big`.

- [ ] **Step 4: Run the package's tests.**
Run: `go test ./internal/handlers ./internal/i18n -v`
Expected: PASS, existing Add and subtitle tests included.

- [ ] **Step 5: Commit** `refactor(i18n): take limit numbers from code constants`. In the body, note the limits are lowered (torrent 10 MB to 3 MB, subtitles per request 60 MB to 20 MB).

### Task 2: Batch add on the server

**Files:**
- Modify: `internal/handlers/downloads.go` (`addForm`, `postAdd`, new helpers)
- Modify: `internal/handlers/fakes_test.go` (`fakeDownloads.Add`)
- Modify: `internal/i18n/en.json`, `internal/i18n/bg.json`
- Modify: `internal/templates/pages/add.html` (render the new `addForm` fields only)
- Test: `internal/handlers/downloads_test.go`

**Interfaces:**
- Consumes: Task 1's `maxTorrent`, `maxBatch`, `errorText`, and the keys `error.batch_count`, `error.batch_torrents_big`, `error.too_big`.
- Produces (used by Task 3's template):
  - `addForm` gains `Added int` (downloads added in a batch that had failures) and `Failed []string` (one `"<file name>: <reason>"` line per failed torrent).
  - Form fields: `torrent` (many), `subtitles_<i>` (many each, i from 0 in `torrent` order), one shared `subtitle_lang`.
- Helpers in `downloads.go`:
  - `func torrentParts(c *gin.Context) []*multipart.FileHeader` — the non-empty `torrent` parts in order.
  - `func readTorrent(fh *multipart.FileHeader) ([]byte, error)` — returns `&downloads.InvalidError{Key: "error.too_big"}` over `maxTorrent`, plain errors for I/O.
  - `func withEpisode(kind model.Kind, torrentName string, ups []downloads.Upload) []downloads.Upload` — for `model.KindSeries` only: when `torrentName` has an episode code and an upload's name has none, the upload's `Name` becomes `code + " " + name`. Other uploads and movies pass through unchanged.

- [ ] **Step 1: Let the fake fail per file.** In `fakeDownloads` add `addErrFor map[string]error` keyed by `string(in.File)`; `Add` returns it (without recording) when set, else behaves as now.

- [ ] **Step 2: Write the failing tests** in `downloads_test.go`, using a local helper `multipartBatch(t, fields map[string]string, torrents []namedFile, subs map[string][]namedFile)` where `namedFile{Name string; Data []byte}` and `subs` keys are field names.

```go
func TestAddBatch(t *testing.T) {
	// fields kind=series title=Show year=2020 subtitle_lang=bg
	// torrents: Show.S01E01.torrent "t1", Show.S01E02.torrent "t2"
	// subs: subtitles_1 -> bulgarian.srt "x"
	// expect 303 to /downloads; a.dl.added has 2 entries in order:
	//   [0] File "t1", Kind series, Title "Show", Year 2020, Subtitles nil
	//   [1] File "t2", Subtitles == []downloads.Upload{{Name: "S01E02 bulgarian.srt", Lang: "bg", Data: []byte("x")}}
}
func TestAddBatchKeepsCodedSubtitleName(t *testing.T) // subtitles_0 "a.S01E05.srt" on Show.S01E01.torrent stays "a.S01E05.srt"
func TestAddBatchMovieNoCode(t *testing.T)            // kind movie, torrent Film.S01E01.torrent, subtitles_0 "film.srt" stays "film.srt"
func TestAddBatchSeasonPackNoCode(t *testing.T)       // torrent Show.S01.torrent, subtitles_0 "bg.srt" stays "bg.srt"
func TestAddBatchPartialFailure(t *testing.T) {
	// a.dl.addErrFor["t2"] = &downloads.InvalidError{Key: "error.magnet"}
	// torrents a.torrent "t1", b.torrent "t2", c.torrent "t3"
	// expect 200; len(a.dl.added) == 2; .form-error li count 1, text contains "b.torrent: "
	// .notice text == fmt.Sprintf(en "add.batch_added", 2)
	// title input keeps "Show"
}
func TestAddBatchAllFail(t *testing.T)          // addErr set; 2 torrents; 422; 2 .form-error li; no .notice
func TestAddBatchTooMany(t *testing.T)          // 51 torrents; 422; text == errorText("en", batch_count) (contains "50"); a.dl.added empty
func TestAddBatchWithMagnet(t *testing.T)       // magnet + 2 torrents; 422; en "error.source"; nothing added
func TestAddBatchOldSubtitleField(t *testing.T) // 2 torrents + "subtitles" field file; 422; en "error.batch_subs"; nothing added
func TestAddBatchSkipsEmptyParts(t *testing.T)  // torrents: one.torrent "t1", empty part (name "", no data), two.torrent "t2"; subtitles_1 "S01E09.srt" lands on "t2"
func TestAddBatchTorrentsTooBig(t *testing.T)   // 2 torrents of 2 MB each (4 MB > 3 MB): 422, text == errorText("en", batch_torrents_big), nothing added
```

Positions count non-empty parts only, so the JS (which never sends empty parts) and the server agree.

- [ ] **Step 3: Run and see them fail.**
Run: `go test ./internal/handlers -run 'TestAddBatch' -v`
Expected: FAIL (no batch handling; only one file read).

- [ ] **Step 4: Implement.**
  - New i18n keys (en; bg translated to match the existing tone):
    - `"add.batch_added": "%d added."`
    - `"add.batch_failed": "These weren't added:"`
    - `"error.batch_subs": "With several .torrent files, add subtitles next to each one."`
    - `"add.files_hint": "Pick several for a show's episodes or seasons; they all get this title."`
  - `postAdd`: `parts := torrentParts(c)`. `len(parts) <= 1`: today's code, reading `parts[0]` via `readTorrent` (keep its existing error statuses). `len(parts) >= 2`: check year, magnet (`error.source`), count over `maxBatch` (`error.batch_count`), sum of parts' `Size` over `maxTorrent` (`error.batch_torrents_big`), and the old `subtitles` field (`error.batch_subs`) up front, each 422 with nothing added. Then for each part i: `readTorrent`, `uploads(c, fmt.Sprintf("subtitles_%d", i), lang)`, `withEpisode`, `Downloads.Add`; any error appends `fh.Filename + ": " + errorText(l, err)` to `f.Failed`, success increments `f.Added`. No failures: 303 `/downloads`. Some: render `media/add`, status 200 if `f.Added > 0` else 422.
  - `add.html`: after the existing `.Error` line, when `.Failed`, a `<div class="form-error" role="alert">` with `add.batch_failed` and a `<ul>` of `<li>` lines; when `.Added`, `<p class="notice" role="status">` with `add.batch_added`.

- [ ] **Step 5: Run the package's tests.**
Run: `go test ./internal/handlers -v`
Expected: PASS, including the existing `TestAddRedirects`, `TestAddValidationKeepsInput`, `TestAddZipSubtitles`.

- [ ] **Step 6: Commit** `feat(add): add several .torrent files at once`.

### Task 3: Per-torrent rows on the Add page

**Files:**
- Modify: `internal/templates/pages/add.html`
- Modify: `internal/static/js/forms.js`
- Test: `internal/handlers/pages_test.go`

**Interfaces:**
- Consumes: Task 2's field names `torrent`, `subtitles_<i>`, `subtitle_lang`, and the `add.files_hint` key.
- Markup contract between template and JS:
  - `#torrent` gets `multiple`; below it `<small class="hint">` with `add.files_hint`.
  - The existing subtitles `<div>` (input + hint) gets `data-single-subs`.
  - New `<div id="torrent-rows" hidden data-sub-accept="<same accept list as #subtitles>"></div>` after it.
  - The language select block is the existing `media/subtitle-lang` for `subtitles`.

- [ ] **Step 1: Write the failing page test.**

```go
func TestAddPageBatchMarkup(t *testing.T) {
	// GET /add
	// input#torrent has attr multiple
	// exactly one #torrent-rows, hidden, with non-empty data-sub-accept
	// exactly one [data-single-subs] containing input#subtitles
}
```

- [ ] **Step 2: Run it and see it fail.**
Run: `go test ./internal/handlers -run TestAddPageBatchMarkup -v`
Expected: FAIL.

- [ ] **Step 3: Template change** as in the markup contract.

- [ ] **Step 4: JS in `forms.js`**, a second guarded block like the existing one, on `change` of `#torrent`:
  - Fewer than 2 files: empty and hide `#torrent-rows`, show `[data-single-subs]`.
  - 2 or more: hide `[data-single-subs]` and clear its input; build one row per file i: a code span (episode code or "—"), the file name, and `<input type="file" name="subtitles_<i>" multiple accept=…>`. Then show `#torrent-rows` and the language block (`[data-shown-by="subtitles"]`).
  - Episode code: `/(?:^|[^a-z0-9])s(\d{1,2})[ ._-]?e(\d{1,3})(?:[^0-9]|$)/i`, else `/(?:^|[^a-z0-9])(\d{1,2})x(\d{2,3})(?:[^0-9]|$)/i`, formatted `S` + 2-digit season + `E` + 2-digit episode. Check these against `sxxeyy`/`nxnn` in `internal/subtitles/subtitles.go` and copy them if they differ.
  - Build the rows with DOM methods and `textContent`, never `innerHTML` (file names are user data).
  - Styles: reuse existing classes. Add CSS only for the row layout if needed, next to the existing `.sheet-form` rules.

- [ ] **Step 5: Run all tests.**
Run: `go test ./...`
Expected: PASS.

- [ ] **Step 6: Manual check in a browser** (run skill): pick 3 torrents named `X.S01E01.torrent`, `X.S01E02.torrent`, `X.S01.torrent`. Expect 3 rows with codes `S01E01`, `S01E02`, `—`, the single subtitle field hidden, and the language select shown. Pick 1 file: the rows go away and the single field is back.

- [ ] **Step 7: Commit** `feat(add): per-torrent subtitle rows for a batch`.
