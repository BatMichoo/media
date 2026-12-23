# Player settings menu: two levels, a bottom sheet on phones

## Why

The settings menu grew into one long stack: every subtitle track, every
audio track, Find subtitles, Start over, Playback stats and subtitle
size. On a movie with many tracks (The Odyssey has 9 subtitle tracks)
reaching Start over means scrolling, which is worse with a TV remote. On
a phone the menu is squeezed into the player box (about 210 px tall
inline on a 375 px wide screen) and doesn't fit.

## Goals

- A short top level: one row per setting showing its current value.
- Each setting's choices on a page of its own, with a way back.
- On phones, a menu that fits and is easy to tap.
- Works with a TV remote as well as now (arrow keys, Enter, Back).

Non-goals: new settings, changes to what each setting does, the
keyboard shortcuts (k, f, m, i).

Anti-goals: anything that makes the remote path harder than today, or
hides a setting behind more than one extra step.

## Approaches

Structure:

- **Two levels (chosen):** a top level of rows with values, each opening
  its own page, as YouTube and Netflix do.
- Tabs across the top of the menu: awkward with a remote, no room for
  long track names. Dropped.

Phones:

- **Bottom sheet (chosen):** on narrow screens the menu slides up from
  the bottom of the screen at full width over a dimmed page; not bound
  by the player's height.
- Menu filling the player box: still about 210 px inline on a phone, so
  it would scroll. Dropped.

## Design

Top level (rows shown only when they apply, as today):

```
Settings
  Subtitles      English (forced)  ›
  Audio          English 5.1       ›   (hidden with one audio track)
  Subtitle size  70%               ›   (hidden without a text subtitle on)
  Start over
  Playback stats
```

Pages:

- **Subtitles:** a Back row titled "‹ Subtitles", then Off and the
  tracks (current one checked), then "Find subtitles online…". Find
  subtitles opens its page (languages, results) as today; its Back
  returns to Subtitles.
- **Audio:** Back row, then the tracks.
- **Subtitle size:** Back row, then − / value / + as today (the page
  stays open while pressing).

Behavior:

- Choosing a track applies it and closes the menu, as today.
- Opening the menu shows the top level with focus on its first row.
  Opening a page puts focus on its current choice (or first row); Back
  puts focus on the row that opened the page.
- Back: the Back row, Escape, and the remote's back key go up one level;
  on the top level they close the menu, as Escape does today.
- Closing the menu and reopening it starts at the top level.

Phones (narrow screens, the width the app already treats as a phone,
640 px):

- The menu is a bottom sheet: fixed to the bottom of the screen, full
  width, rounded top corners, up to about 70% of the screen height
  (scrolling inside beyond that), over a dimmed backdrop.
- Tapping the backdrop closes it; so does Back/Escape at the top level.
- In fullscreen the same sheet shows over the video (it stays inside
  the player element, which is what goes fullscreen).
- Wider screens keep the pop-up above the controls, now two-level.

## Left to the builder

- Markup: one container per page inside the existing `.player-menu`,
  shown one at a time with `hidden` (the remote navigation and
  `menuButtons()` already skip hidden elements).
- Row values update when tracks or size change (`fillTracks`,
  `applySize`).
- Labels for the new texts in English and Bulgarian.
- Slide-up animation for the sheet, none with reduced motion.
