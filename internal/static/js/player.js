// The media app's player: asks the app how to play each part in this
// browser (/play), plays it directly or as HLS (hls.js where needed),
// saves the place every 10 seconds (/progress), and remembers subtitle
// and audio languages (/prefs).
//
// The watch page can arrive and leave through htmx page swaps (the app's
// header and bottom nav), not only page loads: a player starts whenever a
// #player appears and cleans up (last place saved, stream stopped,
// listeners removed) before a swap takes it away.
(function () {
  "use strict";
  // htmx runs this file again each time it swaps the watch page in; one
  // copy does the work.
  if (window.mediaPlayer) {
    window.mediaPlayer.boot();
    return;
  }
  var stop = null;    // the running player's teardown
  var running = null; // its root

  function halt() {
    var s = stop;
    stop = null;
    running = null;
    if (s) s();
  }

  // sweep stops a player whose page went away without a swap event (a
  // history restore swaps the page in directly).
  function sweep() {
    if (stop && running && !running.isConnected) halt();
  }

  function boot() {
    sweep();
    var root = document.getElementById("player");
    if (!root || root.dataset.ready) return;
    if (stop) halt();
    root.dataset.ready = "1";
    running = root;
    stop = start(root);
  }

  // Going back to the watch page reloads it rather than restoring a copy
  // htmx kept (the player opts out of that copy, so htmx would otherwise
  // fetch the whole page and run every script on it again).
  function configure() {
    if (window.htmx) window.htmx.config.refreshOnHistoryMiss = true;
  }

  document.addEventListener("htmx:beforeSwap", function (e) {
    var target = e.detail && e.detail.target;
    if (stop && running && target && target.contains(running)) halt();
  });
  document.addEventListener("htmx:afterSwap", boot);
  document.addEventListener("htmx:historyRestore", function () { sweep(); boot(); });
  document.addEventListener("DOMContentLoaded", configure);
  window.mediaPlayer = { boot: boot };
  configure();
  boot();

  // start runs a player in root and returns its teardown.
  function start(root) {
    // Listeners on the document, window and screen outlive the page's
    // markup, so they're kept to be removed by teardown.
    var listeners = [];
    var dead = false; // torn down: nothing may start playing any more
    function on(target, type, fn, opts) {
      target.addEventListener(type, fn, opts);
      listeners.push([target, type, fn, opts]);
    }
    var video = root.querySelector("video");
    var seek = root.querySelector(".player-seek");
    var played = root.querySelector(".player-played");
    var buffered = root.querySelector(".player-buffered");
    var thumb = root.querySelector(".player-thumb");
    var currentLabel = root.querySelector(".player-current");
    var totalLabel = root.querySelector(".player-total");
    var toggles = root.querySelectorAll('[data-action="toggle"]');
    var settingsBtn = root.querySelector('[data-action="settings"]');
    var menu = root.querySelector(".player-menu");
    var subList = menu.querySelector('[data-group="subtitles"] ul');
    var audioGroup = menu.querySelector('[data-group="audio"]');
    var audioList = audioGroup.querySelector("ul");
    var sizeGroup = menu.querySelector('[data-group="size"]');
    var sizeOut = sizeGroup.querySelector("output");
    var audioRow = menu.querySelector('[data-row="audio"]');
    var sizeRow = menu.querySelector('[data-row="size"]');
    var timingRow = menu.querySelector('[data-row="timing"]');
    var timingGroup = menu.querySelector('[data-group="timing"]');
    function rowValue(name, text) { menu.querySelector('[data-value="' + name + '"]').textContent = text; }
    var errorBox = root.querySelector(".player-error");

    var item = root.dataset.item;
    var series = root.dataset.series || "";
    var parts = JSON.parse(root.dataset.parts);
    var part = Number(root.dataset.part) || 0;
    var startAt = Number(root.dataset.start) || 0;
    var back = root.dataset.back || "/";
    var L = JSON.parse(root.dataset.labels);

    var session = null; // the /play answer for the current part
    // Subtitle size in percent of the default 1.4em, set with − and +.
    var subSize = Number(root.dataset.subSize) || 100;
    var SIZE_MIN = 50, SIZE_MAX = 250;
    var sizeSave = 0;
    var cueStyle = document.createElement("style");
    document.head.appendChild(cueStyle);
    var hls = null;
    var lastSave = 0;
    var leaving = false;

    // The screen, as the TV app sees it (HomeServerApp.display): WebView
    // gives the page the size it is drawn at (1080p on most TVs) and never
    // says the screen shows HDR. null outside the app, or in an older app.
    var appScreen = (function () {
      try {
        var a = window.HomeServerApp;
        return a && typeof a.display === "function" ? JSON.parse(a.display()) : null;
      } catch (_) { return null; }
    })();

    // What this browser can play, for Jellyfin's device profile.
    var caps = (function () {
      var v = document.createElement("video");
      var ms = window.MediaSource;
      function ok(type) {
        return v.canPlayType(type) !== "" || (ms && ms.isTypeSupported && ms.isTypeSupported(type));
      }
      var containers = [];
      if (v.canPlayType("video/mp4")) containers.push("mp4", "m4v", "mov");
      if (v.canPlayType("video/webm")) containers.push("webm");
      var video = [], audio = [];
      // HEVC is checked as Main 10, level 5.1: what 4K and HDR files need.
      var vc = { h264: 'video/mp4; codecs="avc1.640028"', hevc: 'video/mp4; codecs="hvc1.2.4.L153.B0"',
        vp9: 'video/webm; codecs="vp9"', av1: 'video/mp4; codecs="av01.0.05M.08"' };
      var ac = { aac: 'audio/mp4; codecs="mp4a.40.2"', mp3: "audio/mpeg", opus: 'audio/webm; codecs="opus"',
        flac: "audio/flac", ac3: 'audio/mp4; codecs="ac-3"', eac3: 'audio/mp4; codecs="ec-3"' };
      Object.keys(vc).forEach(function (k) { if (ok(vc[k])) video.push(k); });
      Object.keys(ac).forEach(function (k) { if (ok(ac[k])) audio.push(k); });
      return { containers: containers, videoCodecs: video, audioCodecs: audio,
        hls: v.canPlayType("application/vnd.apple.mpegurl") !== "",
        hdr: !!(window.matchMedia && matchMedia("(dynamic-range: high)").matches) ||
          !!(appScreen && appScreen.hdr && (appScreen.hdr.indexOf("hdr10") >= 0 || appScreen.hdr.indexOf("hlg") >= 0)) };
    })();

    // nativeHls says whether the browser plays HLS itself. Only Safari's
    // is trusted: Chrome's (Android and desktop) can't read Jellyfin's HEVC
    // stream (DEMUXER_ERROR_COULD_NOT_PARSE: no frame ever shows), so
    // hls.js plays wherever it can.
    function nativeHls() {
      if (!caps.hls) return false;
      if (!(window.Hls && window.Hls.isSupported())) return true;
      return /Apple/.test(navigator.vendor || "");
    }

    function clock(s) {
      s = Math.max(0, Math.floor(s || 0));
      var h = Math.floor(s / 3600), m = Math.floor(s / 60) % 60, sec = s % 60;
      var mm = h ? String(m).padStart(2, "0") : String(m);
      return (h ? h + ":" : "") + mm + ":" + String(sec).padStart(2, "0");
    }

    function duration() {
      var d = (session && session.duration) || parts[part].duration || video.duration || 0;
      return isFinite(d) ? d : 0; // a live stream's length is unknown
    }

    // icon points a button's <svg><use> at the #i-<name> symbol.
    function icon(button, name) {
      var use = button.querySelector("use");
      if (use) use.setAttribute("href", "#i-" + name);
    }

    // While a stream is being set up the video is at 0, not where it will
    // start: position() gives the place the person is at either way, for
    // a new stream's start and for saving progress.
    var pendingStart = null; // where the stream being set up starts; null once it's there
    function position() {
      return pendingStart !== null ? pendingStart : (video.currentTime || 0);
    }

    function showError() {
      pendingStart = null;
      busy(false);
      root.classList.remove("loading");
      errorBox.textContent = L.error;
      errorBox.hidden = false;
    }

    // load asks /play for the current part. opts may hold audio and sub
    // (null = none); without them the person's languages decide. Only the
    // latest load counts: two quick choices can answer out of order, and
    // the older answer's session is ended, not played.
    var loadSeq = 0;
    function load(opts) {
      var seq = ++loadSeq;
      var body = { caps: caps, start: opts.start || 0 };
      pendingStart = body.start;
      if ("audio" in opts) body.audio = opts.audio;
      if ("sub" in opts) body.sub = opts.sub;
      busy(true);
      root.classList.add("loading");
      resetStats();
      return fetch("/play/" + parts[part].id, {
        method: "POST",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify(body),
        credentials: "same-origin",
      }).then(function (r) {
        if (!r.ok) throw new Error("play " + r.status);
        return r.json();
      }).then(function (s) {
        if (seq !== loadSeq) {
          save("stop", s); // a newer choice took over
          return;
        }
        session = s;
        if (dead) {
          save("stop"); // the page went while this stream was being set up
          return;
        }
        errorBox.hidden = true;
        attach(s, body.start);
        fillTracks(s);
      }).catch(function () {
        if (seq === loadSeq) showError();
      });
    }

    var pendingSeek = null; // the loadedmetadata listener of the stream being set up
    function attach(s, start) {
      if (dead) return;
      if (hls) { hls.destroy(); hls = null; }
      if (pendingSeek) video.removeEventListener("loadedmetadata", pendingSeek);
      Array.prototype.slice.call(video.querySelectorAll("track")).forEach(function (t) { t.remove(); });
      var seekTo = pendingSeek = function () {
        pendingSeek = null;
        if (start > 0 && Math.abs(video.currentTime - start) > 1) video.currentTime = start;
        pendingStart = null; // currentTime reads the new place from here on
        // A refused autoplay (iOS) leaves the video paused: stop the spinner
        // so the play button shows.
        video.play().catch(function (err) {
          if (err && err.name === "AbortError") return; // a newer load took over
          busy(false);
          root.classList.remove("loading");
        });
      };
      video.addEventListener("loadedmetadata", seekTo, { once: true });
      if (s.direct || nativeHls()) {
        video.src = s.url;
      } else if (window.Hls && window.Hls.isSupported()) {
        // hls.js buffers ahead max(maxBufferSize / bitrate, maxBufferLength)
        // seconds, up to maxMaxBufferLength: at least 25 s, so a 10 s skip
        // either way lands in video already loaded, and up to a minute of
        // Full HD. Watched video is kept for 25 s, then dropped instead of
        // kept for good (all of it would be gigabytes of a 4K remux); the
        // browser drops it sooner if it needs the room.
        hls = new window.Hls({
          startPosition: start || -1,
          maxBufferSize: 100 * 1000 * 1000,
          maxBufferLength: 25,
          maxMaxBufferLength: 60,
          backBufferLength: 25
        });
        hls.on(window.Hls.Events.ERROR, function (_, data) { if (data.fatal) showError(); });
        watchHls(hls);
        hls.loadSource(s.url);
        hls.attachMedia(video);
      } else {
        showError();
        return;
      }
      // Text subtitles as tracks; the chosen one shows.
      s.subtitles.forEach(function (t) {
        if (!t.url) return;
        var el = document.createElement("track");
        el.kind = "subtitles";
        el.label = t.label;
        // Jellyfin's codes are three letters ("bul"), valid as they are;
        // cut to two they named another language ("bu").
        if (t.lang) el.srclang = t.lang;
        el.src = t.url;
        el.dataset.index = t.index;
        // Cues come when the track is first shown: shift them then.
        el.addEventListener("load", function () { shiftCues(el.track); });
        video.appendChild(el);
      });
      loadShift();
      showSubtitle(s.sub);
    }

    // The subtitle the person chose (a track index, or null for none). The
    // browser may turn tracks on by itself (Android WebView picks one by
    // language or by the TV's captions setting, after the page has chosen),
    // so the choice is put back whenever the tracks change.
    var wantSub = null;
    function showSubtitle(index) {
      wantSub = index;
      applySubtitle();
    }
    function applySubtitle() {
      var mine = [];
      Array.prototype.forEach.call(video.querySelectorAll("track"), function (el) {
        mine.push(el.track);
        var mode = Number(el.dataset.index) === wantSub ? "showing" : "disabled";
        if (el.track.mode !== mode) el.track.mode = mode;
      });
      // Tracks the stream brought itself are never shown: ours are the text
      // subtitles, and picture ones are burned into the video.
      for (var i = 0; i < video.textTracks.length; i++) {
        var t = video.textTracks[i];
        if (mine.indexOf(t) < 0 && t.mode !== "disabled") t.mode = "disabled";
      }
    }
    on(video.textTracks, "change", applySubtitle);
    on(video.textTracks, "addtrack", applySubtitle);

    // menuItem is one choice in the settings menu; value is "off" or a track index.
    function menuItem(value, label, checked) {
      var li = document.createElement("li");
      li.setAttribute("role", "none");
      var b = document.createElement("button");
      b.type = "button";
      b.setAttribute("role", "menuitemradio");
      b.setAttribute("aria-checked", checked ? "true" : "false");
      b.dataset.track = value;
      b.textContent = label;
      li.appendChild(b);
      return li;
    }

    function fillTracks(s) {
      subList.replaceChildren(menuItem("off", L.off, s.sub === null));
      s.subtitles.forEach(function (t) { subList.appendChild(menuItem(String(t.index), t.label || t.lang, s.sub === t.index)); });
      audioList.replaceChildren();
      s.audioTracks.forEach(function (t, i) {
        var chosen = s.audio === null ? i === 0 : s.audio === t.index;
        audioList.appendChild(menuItem(String(t.index), t.label || t.lang, chosen));
      });
      audioRow.hidden = s.audioTracks.length < 2;
      // Picture subtitles are part of the picture: no size to change.
      var shown = s.sub === null ? null : track(s.subtitles, s.sub);
      sizeRow.hidden = !shown || shown.image;
      timingRow.hidden = sizeRow.hidden;
      // The settings' rows show what's chosen.
      rowValue("subtitles", shown ? (shown.label || shown.lang) : L.off);
      var aud = s.audio === null ? s.audioTracks[0] : track(s.audioTracks, s.audio);
      rowValue("audio", aud ? (aud.label || aud.lang) : "");
    }

    // applySize shows subtitles at n percent; ::cue gets a rule of its own
    // since it doesn't read custom properties in every browser.
    function applySize(n) {
      subSize = Math.min(SIZE_MAX, Math.max(SIZE_MIN, n));
      cueStyle.textContent = "#player video::cue { font-size: " + (1.4 * subSize / 100).toFixed(2) + "em; }";
      sizeOut.textContent = subSize + "%";
      rowValue("size", subSize + "%");
      sizeGroup.querySelectorAll("button[data-size]").forEach(function (b) {
        var end = Number(b.dataset.size) < 0 ? subSize <= SIZE_MIN : subSize >= SIZE_MAX;
        b.setAttribute("aria-disabled", end ? "true" : "false");
        // The value is in the name, so a screen reader says it on each press.
        b.setAttribute("aria-label", b.dataset.label + ", " + subSize + "%");
      });
    }
    applySize(subSize);

    // Subtitle timing: a shift in seconds (+ later, − earlier) for the text
    // subtitles of this video, done on the cues themselves so the stream
    // goes on. Kept in this browser per video: a wrong timing belongs to
    // one subtitle file, not to the person.
    var TIMING_MAX = 60;
    var subShift = 0;
    function shiftKey() { return "media.subShift." + parts[part].id; }
    function loadShift() {
      var v = 0;
      try { v = Number(localStorage.getItem(shiftKey())) || 0; } catch (e) {}
      setShift(v, true);
    }
    function shiftText(v) { return (v > 0 ? "+" : v < 0 ? "−" : "") + Math.abs(v).toFixed(1) + " s"; }
    // shiftCues moves a track's cues to the current shift, from the times
    // they came with (kept on each cue the first time).
    function shiftCues(tt) {
      if (!tt || !tt.cues) return;
      for (var i = 0; i < tt.cues.length; i++) {
        var c = tt.cues[i];
        if (c.origStart === undefined) { c.origStart = c.startTime; c.origEnd = c.endTime; }
        c.startTime = Math.max(0, c.origStart + subShift);
        c.endTime = Math.max(0, c.origEnd + subShift);
      }
    }
    function setShift(v, quiet) {
      subShift = Math.round(Math.max(-TIMING_MAX, Math.min(TIMING_MAX, v)) * 10) / 10;
      var text = shiftText(subShift);
      timingGroup.querySelector("output").textContent = text;
      rowValue("timing", text);
      timingGroup.querySelectorAll("button[data-label]").forEach(function (b) {
        b.setAttribute("aria-label", b.dataset.label + ", " + text);
      });
      Array.prototype.forEach.call(video.querySelectorAll("track"), function (el) { shiftCues(el.track); });
      if (quiet) return;
      try {
        if (subShift) localStorage.setItem(shiftKey(), String(subShift));
        else localStorage.removeItem(shiftKey());
      } catch (e) {}
    }
    // saveSize sends a size still waiting to be saved.
    function saveSize() {
      if (!sizeSave) return;
      clearTimeout(sizeSave);
      sizeSave = 0;
      savePrefs("subtitle_size", String(subSize));
    }

    function track(list, index) {
      for (var i = 0; i < list.length; i++) if (list[i].index === index) return list[i];
      return null;
    }

    function savePrefs(field, value) {
      var f = new FormData();
      f.append(field, value);
      fetch("/prefs", { method: "POST", body: f, credentials: "same-origin", keepalive: true }).catch(function () {});
    }

    function chooseSubtitle(index) {
      var t = index === null ? null : track(session.subtitles, index);
      savePrefs("subtitle_lang", t ? t.lang : "off");
      var wasImage = session.sub !== null && (track(session.subtitles, session.sub) || {}).image;
      if ((t && t.image) || wasImage) {
        // Picture subtitles are burned in: a new stream from here.
        load({ audio: session.audio, sub: index, start: position() });
      } else {
        session.sub = index;
        showSubtitle(index);
        fillTracks(session);
      }
    }

    function chooseAudio(index) {
      var t = track(session.audioTracks, index);
      if (t) savePrefs("audio_lang", t.lang);
      var sub = session.sub !== null && (track(session.subtitles, session.sub) || {}).image ? session.sub : null;
      load({ audio: index, sub: sub, start: position() });
    }

    function menuOpen() { return !menu.hidden; }
    function menuButtons() {
      return Array.prototype.filter.call(menu.querySelectorAll("button"), function (b) { return !b.closest("[hidden]"); });
    }
    function openMenu() {
      // Sit just above the controls, however tall the safe area makes them.
      var controls = root.querySelector(".player-controls").getBoundingClientRect();
      var bottom = Math.round(root.getBoundingClientRect().bottom - controls.top + 4);
      menu.style.bottom = bottom + "px";
      // Fit inside the player box, scrolling when it's short (inline on a phone).
      menu.style.maxHeight = Math.max(0, root.clientHeight - bottom - 8) + "px";
      menu.hidden = false;
      settingsBtn.setAttribute("aria-expanded", "true");
      root.classList.add("menu-open");
      showPage("main");
      wake();
    }
    function closeMenu() {
      if (menu.hidden) return;
      showPage("main", null, true);
      menu.hidden = true;
      settingsBtn.setAttribute("aria-expanded", "false");
      root.classList.remove("menu-open");
      wake();
    }

    // --- Finding subtitles on subtitle sites (through Jellyfin): a view of
    // the menu with the languages, then what was found there. A pick is
    // fetched, waited for among the tracks and shown.
    // The menu's pages: the settings ("main") and a page per setting, one
    // shown at a time. PARENT is where Back goes from each.
    var PARENT = { subtitles: "main", audio: "main", size: "main", timing: "main", find: "subtitles" };
    var pages = menu.querySelectorAll("[data-page]");
    var page = "main";
    var findView = menu.querySelector('[data-page="find"]');
    var findStatus = findView.querySelector(".player-find-status");
    var findList = findView.querySelector(".player-find-results");
    var findSeq = 0; // answers for an older search (or a page left) are dropped
    // showPage shows a page and puts focus on focusTo, else its current
    // choice, else its first button (quiet: no focus, for a closing menu).
    function showPage(name, focusTo, quiet) {
      if (page === "find" && name !== "find") findSeq++;
      page = name;
      Array.prototype.forEach.call(pages, function (p) { p.hidden = p.dataset.page !== name; });
      menu.scrollTop = 0;
      if (quiet) return;
      var here = menu.querySelector('[data-page="' + name + '"]');
      var to = focusTo || (name !== "main" && here.querySelector('button[aria-checked="true"]')) || menuButtons()[0];
      if (to) to.focus();
      wake();
    }
    // goBack goes up a page, to the row that opened this one; from the
    // settings it closes the menu.
    function goBack() {
      var up = PARENT[page];
      if (!up) { closeMenu(); settingsBtn.focus(); return; }
      showPage(up, menu.querySelector('[data-page="' + up + '"] [data-open="' + page + '"]'));
    }
    function setFindStatus(text) {
      findStatus.textContent = text || "";
      findStatus.hidden = !text;
    }
    function jsonAnswer(r) {
      return r.json().catch(function () { return {}; }).then(function (j) { return { ok: r.ok, body: j }; });
    }
    function findIn(code) {
      var seq = ++findSeq;
      findView.querySelectorAll("[data-find-lang]").forEach(function (b) {
        b.setAttribute("aria-checked", b.dataset.findLang === code ? "true" : "false");
      });
      findList.replaceChildren();
      setFindStatus(L.searching);
      fetch("/subtitles/" + parts[part].id + "/search?lang=" + code, {
        headers: { Accept: "application/json" }, credentials: "same-origin",
      }).then(jsonAnswer).then(function (a) {
        if (seq !== findSeq) return;
        if (!a.ok) { setFindStatus(a.body.error || L["subs.search_error"]); return; }
        if (!a.body.length) { setFindStatus(L["subs.none"]); return; }
        setFindStatus("");
        a.body.forEach(function (sub) {
          var li = document.createElement("li");
          li.setAttribute("role", "none");
          var b = document.createElement("button");
          b.type = "button";
          b.setAttribute("role", "menuitem");
          b.dataset.subId = sub.id;
          b.dataset.subLang = code;
          b.textContent = sub.name + (sub.hashMatch ? " · " + L["subs.made_for_file"] : "");
          li.appendChild(b);
          findList.appendChild(li);
        });
      }).catch(function () {
        if (seq === findSeq) setFindStatus(L["subs.search_error"]);
      });
    }
    // useFound fetches a found subtitle. Once it's among the tracks it is
    // shown, even if the menu was closed meanwhile.
    function useFound(b) {
      var seq = ++findSeq;
      var buttons = findList.querySelectorAll("button");
      buttons.forEach(function (x) { x.disabled = true; });
      setFindStatus(L.adding);
      var f = new FormData();
      f.append("sub", b.dataset.subId);
      f.append("lang", b.dataset.subLang);
      var forPart = part;
      fetch("/subtitles/" + parts[part].id + "/use", {
        method: "POST", body: f, headers: { Accept: "application/json" }, credentials: "same-origin",
      }).then(jsonAnswer).then(function (a) {
        var here = seq === findSeq;
        if (!a.ok) {
          if (here) { setFindStatus(a.body.error || L["subs.use_error"]); buttons.forEach(function (x) { x.disabled = false; }); }
          return;
        }
        if (a.body.sub === null || a.body.sub === undefined) {
          if (here) setFindStatus(L.sub_pending);
          return;
        }
        if (dead || part !== forPart || !session) return;
        if (here) { closeMenu(); settingsBtn.focus(); }
        load({ audio: session.audio, sub: a.body.sub, start: position() });
      }).catch(function () {
        if (seq === findSeq) { setFindStatus(L["subs.use_error"]); buttons.forEach(function (x) { x.disabled = false; }); }
      });
    }

    menu.addEventListener("click", function (e) {
      var fl = e.target.closest("button[data-find-lang]");
      if (fl) { findIn(fl.dataset.findLang); return; }
      var fr = e.target.closest("button[data-sub-id]");
      if (fr) { useFound(fr); return; }
      var op = e.target.closest("button[data-open]");
      if (op) { showPage(op.dataset.open); return; }
      if (e.target.closest("button[data-back]")) { goBack(); return; }
      var tb = e.target.closest("button[data-timing]");
      if (tb) {
        // Stays open, as size does, to press again while watching.
        var step = Number(tb.dataset.timing);
        setShift(step ? subShift + step : 0);
        return;
      }
      var sb = e.target.closest("button[data-size]");
      if (sb) {
        // The menu stays open so the person can press again while watching.
        if (sb.getAttribute("aria-disabled") === "true") return;
        applySize(subSize + Number(sb.dataset.size));
        // One save after a run of presses: saves sent per press could
        // arrive out of order and keep an earlier size.
        clearTimeout(sizeSave);
        sizeSave = setTimeout(saveSize, 600);
        return;
      }
      var b = e.target.closest("button[data-track]");
      if (!b || !session) return;
      if (b.getAttribute("aria-checked") === "true") { closeMenu(); settingsBtn.focus(); return; } // already playing
      var v = b.dataset.track;
      if (b.closest('[data-group="subtitles"]')) chooseSubtitle(v === "off" ? null : Number(v));
      else chooseAudio(Number(v));
      closeMenu();
      settingsBtn.focus();
    });

    // save reports the place; event "stop" ends the Jellyfin session: the
    // current one, or s.
    function save(event, s) {
      s = s || session;
      if (!s) return;
      var f = new FormData();
      f.append("item", item);
      f.append("partItem", parts[part].id);
      f.append("series", series);
      f.append("part", String(part));
      f.append("position", String(Math.floor(position())));
      f.append("durations", parts.map(function (p, i) {
        return i === part && duration() ? duration() : p.duration || 0;
      }).join(","));
      f.append("playSessionId", s.playSessionId);
      f.append("mediaSourceId", s.mediaSourceId);
      f.append("event", event);
      if (event === "stop" && navigator.sendBeacon) {
        navigator.sendBeacon("/progress", f);
      } else {
        fetch("/progress", { method: "POST", body: f, credentials: "same-origin", keepalive: true }).catch(function () {});
      }
      lastSave = Date.now();
    }

    // setSeekUI moves the played fill and thumb to t seconds.
    function setSeekUI(t) {
      var d = duration();
      var pct = d > 0 ? Math.min(100, Math.max(0, (t / d) * 100)) : 0;
      played.style.width = pct + "%";
      thumb.style.left = pct + "%";
      seek.setAttribute("aria-valuemax", String(Math.floor(d)));
      seek.setAttribute("aria-valuenow", String(Math.floor(t || 0)));
      seek.setAttribute("aria-valuetext", clock(t) + " / " + clock(d));
    }

    function showBuffered() {
      var d = duration(), b = video.buffered, t = video.currentTime;
      var end = 0;
      for (var i = 0; i < b.length; i++) if (b.start(i) <= t + 0.5 && b.end(i) >= t) end = b.end(i);
      buffered.style.width = d > 0 ? Math.min(100, (end / d) * 100) + "%" : "0";
    }

    // Dragging the seek bar moves only the thumb and a time bubble; the
    // video seeks once, on release.
    var bubble = seek.querySelector(".player-bubble");
    var dragging = false, dragTime = 0;
    function timeAt(clientX) {
      var r = seek.getBoundingClientRect();
      var f = r.width > 0 ? Math.min(1, Math.max(0, (clientX - r.left) / r.width)) : 0;
      return f * duration();
    }
    // preview shows t on the seek bar (thumb, bubble, clock) without seeking.
    function preview(t) {
      setSeekUI(t);
      var d = duration();
      bubble.textContent = clock(t);
      bubble.hidden = false;
      var w = seek.clientWidth, half = bubble.offsetWidth / 2;
      var x = d > 0 ? (t / d) * w : 0;
      bubble.style.left = Math.max(half, Math.min(w - half, x)) + "px";
      currentLabel.textContent = clock(t);
    }
    function dragTo(clientX) {
      dragTime = timeAt(clientX);
      preview(dragTime);
    }
    seek.addEventListener("pointerdown", function (e) {
      if (e.button !== 0) return;
      dragging = true;
      root.classList.add("seeking");
      try { seek.setPointerCapture(e.pointerId); } catch (_) {}
      dragTo(e.clientX);
      e.preventDefault();
    });
    seek.addEventListener("pointermove", function (e) { if (dragging) dragTo(e.clientX); });
    function endDrag(commit) {
      if (!dragging) return;
      dragging = false;
      root.classList.remove("seeking");
      bubble.hidden = true;
      if (commit && duration() > 0) video.currentTime = dragTime;
      showTime();
      wake();
    }
    seek.addEventListener("pointerup", function () { endDrag(true); });
    seek.addEventListener("pointercancel", function () { endDrag(false); });
    seek.addEventListener("keydown", function (e) {
      if (e.key === "Home") { e.preventDefault(); video.currentTime = 0; }
      else if (e.key === "End") { e.preventDefault(); video.currentTime = Math.max(0, duration() - 1); }
      else if (e.key === "PageUp") { e.preventDefault(); jump(60); }
      else if (e.key === "PageDown") { e.preventDefault(); jump(-60); }
    });
    video.addEventListener("progress", showBuffered);

    // Left and Right on the picture or the seek bar scrub: the thumb and the
    // time bubble move, and the video jumps once, when the presses stop (or
    // on OK), instead of reloading at every press. The step grows while the
    // presses go on (a held key repeats), so a remote crosses a film quickly.
    var scrubbing = false, scrubTime = 0, scrubCount = 0, scrubDir = 0, scrubTimer = null;
    var SCRUB_MS = 800;
    function scrubStep(n) { return n <= 5 ? 10 : n <= 15 ? 30 : n <= 30 ? 60 : 120; }
    function scrub(dir) {
      var d = duration();
      if (!(d > 0)) { jump(10 * dir); return; } // unknown length: no bar to scrub along
      if (!scrubbing) {
        scrubbing = true;
        scrubTime = video.currentTime;
        scrubDir = 0;
        root.classList.add("seeking");
      }
      if (dir !== scrubDir) scrubCount = 0; // turning back starts small again
      scrubDir = dir;
      scrubCount++;
      var max = dl && !dl.finished && dl.upTo > 0 ? Math.max(0, dlLimit()) : d; // Watch now: not past what has arrived
      scrubTime = Math.min(max, Math.max(0, scrubTime + dir * scrubStep(scrubCount)));
      preview(scrubTime);
      clearTimeout(scrubTimer);
      scrubTimer = setTimeout(endScrub, SCRUB_MS);
    }
    function endScrub() {
      if (!scrubbing) return;
      clearTimeout(scrubTimer);
      scrubbing = false;
      root.classList.remove("seeking");
      bubble.hidden = true;
      video.currentTime = scrubTime;
      showTime();
      wake();
    }

    function showTime() {
      showBuffered();
      if (dragging || scrubbing) return;
      setSeekUI(video.currentTime);
      currentLabel.textContent = clock(video.currentTime);
      totalLabel.textContent = clock(duration());
    }
    video.addEventListener("loadedmetadata", showTime);
    // The box takes the video's own shape, so a film wider than 16:9 isn't
    // letterboxed inside it (a band above the picture, and one below under
    // the controls). Kept between 4:3 and 2.76:1.
    video.addEventListener("loadedmetadata", function () {
      if (!video.videoWidth || !video.videoHeight) return;
      var ratio = Math.min(2.76, Math.max(4 / 3, video.videoWidth / video.videoHeight));
      root.style.setProperty("--video-ratio", ratio.toFixed(4));
    });
    // --- Watching while it downloads (Watch now): stay behind what has
    // arrived. The bytes there say how far in time (roughly); a margin
    // covers Jellyfin converting a little ahead.
    var dl = root.dataset.download ? { hash: root.dataset.download, path: root.dataset.downloadPath, upTo: 0, finished: false } : null;
    var waitingBox = null, waiting = false, dlTimer = null;
    var DL_MARGIN = 90; // seconds kept between playback and the end of what has arrived
    function dlLimit() { return dl.finished ? Infinity : dl.upTo - DL_MARGIN; }
    function showWaiting(on) {
      if (on && !waitingBox) {
        waitingBox = document.createElement("div");
        waitingBox.className = "player-waiting";
        waitingBox.setAttribute("role", "status");
        waitingBox.textContent = L.waiting_download;
        root.appendChild(waitingBox);
      }
      if (waitingBox) waitingBox.hidden = !on;
      waiting = on;
    }
    function checkDownload() {
      if (!dl || dead) return;
      fetch("/downloads/" + encodeURIComponent(dl.hash) + "/file?path=" + encodeURIComponent(dl.path), { credentials: "same-origin" })
        .then(function (r) { return r.ok ? r.json() : null; })
        .then(function (p) {
          if (!p || dead) return;
          dl.finished = p.finished;
          dl.upTo = p.length > 0 ? (p.done / p.length) * duration() : 0;
          if (dl.finished) clearInterval(dlTimer);
          // Caught up earlier: carry on once there's a good stretch ahead.
          if (waiting && (dl.finished || dlLimit() > video.currentTime + 30)) {
            showWaiting(false);
            video.play().catch(noop);
          }
        })
        .catch(noop);
    }
    if (dl) {
      checkDownload();
      dlTimer = setInterval(checkDownload, 5000);
      // No skipping past what has arrived.
      video.addEventListener("seeking", function () {
        if (!dl.finished && dl.upTo > 0 && video.currentTime > dlLimit()) {
          video.currentTime = Math.max(0, dlLimit() - 5);
        }
      });
    }

    video.addEventListener("timeupdate", function () {
      showTime();
      if (dl && !dl.finished && dl.upTo > 0 && !waiting && video.currentTime > dlLimit()) {
        video.pause();
        showWaiting(true);
      }
      if (!video.paused && Date.now() - lastSave >= 10000) save("progress");
    });
    video.addEventListener("play", function () {
      Array.prototype.forEach.call(toggles, function (b) { icon(b, "pause"); b.setAttribute("aria-label", L.pause); });
    });
    video.addEventListener("pause", function () {
      Array.prototype.forEach.call(toggles, function (b) { icon(b, "play"); b.setAttribute("aria-label", L.play); });
      if (!leaving && !video.ended) save("progress");
    });
    video.addEventListener("ended", function () {
      if (dead) return;
      save("stop");
      if (part + 1 < parts.length) {
        part++;
        load({ start: 0 });
      } else {
        leaving = true;
        location.href = back;
      }
    });

    function toggle() { if (video.paused) video.play().catch(function () {}); else video.pause(); }
    function jump(s) {
      var d = duration(), t = video.currentTime + s;
      video.currentTime = Math.max(0, d > 0 ? Math.min(d, t) : t); // unknown length: no end to stop at
    }
    // Fullscreen: the whole player where the browser allows it; on iPhone
    // only the video can go fullscreen, with the system's own controls.
    // Phones turn to landscape where the browser lets a page ask for it.
    var fsButton = root.querySelector('[data-action="fullscreen"]');
    function fsElement() { return document.fullscreenElement || document.webkitFullscreenElement || null; }
    function isFull() { return !!fsElement() || !!video.webkitDisplayingFullscreen; }
    function noop() {}
    function lockLandscape() {
      try {
        if (screen.orientation && screen.orientation.lock) screen.orientation.lock("landscape").catch(noop);
      } catch (_) {}
    }
    function unlockOrientation() {
      try { if (screen.orientation && screen.orientation.unlock) screen.orientation.unlock(); } catch (_) {}
    }
    function fullscreen() {
      if (fsElement()) {
        if (document.exitFullscreen) document.exitFullscreen().catch(noop);
        else if (document.webkitExitFullscreen) document.webkitExitFullscreen();
        return;
      }
      // iPhone may have the element methods but with fullscreen disabled.
      var enabled = "fullscreenEnabled" in document ? document.fullscreenEnabled : document.webkitFullscreenEnabled;
      if (enabled && root.requestFullscreen) return root.requestFullscreen().then(lockLandscape, noop);
      else if (enabled && root.webkitRequestFullscreen) { root.webkitRequestFullscreen(); lockLandscape(); }
      else videoFullscreen();
    }
    // fsHome is where focus goes in fullscreen when it isn't in the player:
    // play/pause on the bar, where OK and the arrows make sense, else the
    // fullscreen button (the narrow layout hides the bar's play/pause).
    function fsHome() {
      var t = root.querySelector('.player-bar [data-action="toggle"]');
      var r = t && t.getBoundingClientRect();
      return r && r.width > 0 && r.height > 0 ? t : fsButton;
    }
    function videoFullscreen() {
      if (video.webkitEnterFullscreen) { try { video.webkitEnterFullscreen(); } catch (_) {} }
    }
    // In fullscreen the player takes the whole screen, the camera cutout's
    // side included: Chrome on Android otherwise keeps it out of the
    // cutout, which shifts the picture sideways in landscape. Only while
    // fullscreen, so pages (and iPhones' landscape pages) keep their
    // margins. The controls stay clear of the cutout (safe-area padding).
    var viewportMeta = document.querySelector('meta[name="viewport"]');
    var viewportPlain = viewportMeta ? viewportMeta.getAttribute("content") : null;
    function coverCutout(on) {
      if (!viewportMeta || viewportPlain === null || /viewport-fit/.test(viewportPlain)) return;
      viewportMeta.setAttribute("content", on ? viewportPlain + ", viewport-fit=cover" : viewportPlain);
    }
    function showFullscreen() {
      var full = isFull();
      icon(fsButton, full ? "exit-fullscreen" : "fullscreen");
      fsButton.setAttribute("aria-label", full ? L.exitFullscreen : L.fullscreen);
      if (!full) unlockOrientation();
      coverCutout(fsElement() === root);
      // Keep focus in the player when it goes fullscreen; Android WebView
      // drops it just after, so look again a moment later.
      if (full) {
        var keep = function () { if (fsElement() === root && !root.contains(document.activeElement)) fsHome().focus({ preventScroll: true }); };
        keep();
        setTimeout(keep, 300);
      }
    }
    on(document, "fullscreenchange", showFullscreen);
    on(document, "webkitfullscreenchange", showFullscreen);
    video.addEventListener("webkitbeginfullscreen", showFullscreen);
    video.addEventListener("webkitendfullscreen", showFullscreen);
    fsButton.hidden = !(root.requestFullscreen || root.webkitRequestFullscreen || video.webkitEnterFullscreen);

    // Mute and volume, remembered in this browser.
    var muteBtn = root.querySelector('[data-action="mute"]');
    var volumeInput = root.querySelector(".player-volume");
    var VOLUME_KEY = "media.player.volume";
    try {
      var saved = JSON.parse(localStorage.getItem(VOLUME_KEY) || "null");
      if (saved && typeof saved.volume === "number") video.volume = Math.min(1, Math.max(0, saved.volume));
      if (saved && saved.muted) video.muted = true;
    } catch (_) {}
    function showVolume() {
      var silent = video.muted || video.volume === 0;
      icon(muteBtn, silent ? "muted" : "volume");
      muteBtn.setAttribute("aria-label", silent ? L.unmute : L.mute);
      volumeInput.value = String(silent ? 0 : video.volume);
    }
    function toggleMute() {
      if (video.muted || video.volume === 0) {
        if (video.volume === 0) video.volume = 0.5;
        video.muted = false;
      } else {
        video.muted = true;
      }
    }
    volumeInput.addEventListener("input", function () {
      var v = Number(volumeInput.value);
      video.volume = v;
      video.muted = v === 0;
    });
    video.addEventListener("volumechange", function () {
      showVolume();
      try { localStorage.setItem(VOLUME_KEY, JSON.stringify({ muted: video.muted, volume: video.volume })); } catch (_) {}
    });
    showVolume();

    // busy shows the spinner while the video waits for data.
    var spinner = root.querySelector(".player-spinner");
    function busy(on) {
      spinner.hidden = !on;
      root.classList.toggle("busy", on);
    }
    // Only a playing video can be waiting for data; a paused one just shows play.
    video.addEventListener("waiting", function () { if (!video.paused) busy(true); });
    video.addEventListener("stalled", function () { if (!video.paused && video.readyState < 3) busy(true); });
    video.addEventListener("play", function () { root.classList.add("is-playing"); });
    video.addEventListener("pause", function () { root.classList.remove("is-playing"); });
    ["playing", "canplay", "pause", "error"].forEach(function (ev) { video.addEventListener(ev, function () { busy(false); }); });

    root.addEventListener("click", function (e) {
      if (menuOpen() && !e.target.closest(".player-menu") && !e.target.closest('[data-action="settings"]')) {
        closeMenu();
        if (!e.target.closest("[data-action]")) return; // a tap beside the menu only closes it
      }
      var a = e.target.closest("[data-action]");
      if (!a) return; // taps on the picture are handled in the gestures below
      switch (a.dataset.action) {
        case "toggle": toggle(); break;
        case "back10": jump(-10); break;
        case "forward10": jump(10); break;
        case "fullscreen": fullscreen(); break;
        case "settings": if (menuOpen()) closeMenu(); else openMenu(); break;
        case "mute": toggleMute(); break;
        case "start-over": startOver(); break;
        case "stats": closeMenu(); settingsBtn.focus(); showStats(statsBox.hidden); break;
      }
    });

    // startOver forgets where this person is in it (it leaves Continue
    // watching and is unwatched again) and plays it from the beginning:
    // the first part of a movie in several.
    function startOver() {
      closeMenu();
      settingsBtn.focus();
      var f = new FormData();
      f.append("item", item);
      fetch("/progress/reset", { method: "POST", body: f, credentials: "same-origin" }).catch(function () {});
      lastSave = Date.now(); // the next save comes from the new place
      if (part !== 0) {
        // No save of the old place here: it could land after the reset.
        part = 0;
        load({ start: 0 });
        return;
      }
      video.currentTime = 0;
      setSeekUI(0);
      video.play().catch(function () {});
    }

    function keyboardFocused(el) {
      try { return el.matches(":focus-visible"); } catch (_) { return false; } // older Safari
    }

    // Up and Down walk between the picture, the seek bar and the buttons
    // (a remote has no mouse and no Tab), and leave the player at either
    // end: Down from the buttons to what follows it (the episode list), Up
    // from the picture to what precedes it (the header). the theme's remote navigation takes
    // over from there; it leaves keys alone while focus is in the player.
    // Left and Right walk along the buttons; on the picture and the seek
    // bar they scrub.
    var PRESSABLE = "a[href], button, summary, input, select, textarea, [tabindex]";
    function pressable(el) {
      if (root.contains(el) || el.disabled || el.tabIndex < 0 || el.closest("[hidden], [inert]")) return false;
      var r = el.getBoundingClientRect();
      if (r.width <= 0 || r.height <= 0) return false;
      var cs = getComputedStyle(el);
      return cs.visibility !== "hidden" && cs.display !== "none";
    }
    // outside picks the nearest pressable element after (or before) the
    // player in the page's order.
    function outside(after) {
      var side = after ? Node.DOCUMENT_POSITION_FOLLOWING : Node.DOCUMENT_POSITION_PRECEDING;
      var list = Array.prototype.filter.call(document.querySelectorAll(PRESSABLE), function (el) {
        return (root.compareDocumentPosition(el) & side) && pressable(el);
      });
      return after ? list[0] : list[list.length - 1];
    }
    function leave(el) {
      // Fullscreen only shows the player; the rest of the page is still
      // there, focusable but invisible, and OK on it would navigate away
      // mid-video. So focus stays inside the player.
      if (!el || fsElement()) return; // nothing that way (or fullscreen): stay
      el.focus({ preventScroll: true });
      el.scrollIntoView({ block: "nearest", inline: "nearest" });
    }
    function barStops() {
      return Array.prototype.filter.call(root.querySelectorAll(".player-bar button, .player-bar input"), function (el) {
        var r = el.getBoundingClientRect();
        return r.width > 0 && r.height > 0; // the narrow layout hides some
      });
    }
    function inControls(el) { return !!el.closest(".player-controls"); }
    function inBar(el) { return !!el.closest(".player-bar"); }
    function focusKeyboard(el) { if (el) el.focus({ preventScroll: true }); }
    function moveVertical(key) {
      var f = document.activeElement;
      if (key === "ArrowDown") {
        if (!inControls(f)) focusKeyboard(seek);
        else if (f === seek) focusKeyboard(root.querySelector('.player-bar [data-action="toggle"]') || barStops()[0]);
        else if (inBar(f)) leave(outside(true));
      } else {
        if (inBar(f)) focusKeyboard(seek);
        else if (inControls(f) || f.closest(".player-center")) focusKeyboard(root);
        else if (f === root) leave(outside(false));
      }
    }
    // The volume slider is passed over: on it Left and Right change the
    // volume, so a remote coming back from settings got stuck turning it
    // down, and a remote has its own volume. Mouse, touch and Tab still
    // reach it.
    function moveAlongBar(key, f) {
      var stops = barStops(), i = stops.indexOf(f), step = key === "ArrowRight" ? 1 : -1, j = i + step;
      while (stops[j] && stops[j].matches(".player-volume")) j += step;
      if (i >= 0 && stops[j]) focusKeyboard(stops[j]); // the ends stay put
    }

    on(document, "keydown", function (e) {
      if (e.ctrlKey || e.metaKey || e.altKey) return; // the browser's (Find, Back…)
      // An arrow someone else already handled (the theme's remote navigation) isn't ours too.
      if (e.defaultPrevented && /^Arrow/.test(e.key)) return;
      // The remote's media keys work wherever focus is on the watch page.
      // Play and Pause are separate keys on some remotes, so they don't toggle.
      var mediaKey = true;
      switch (e.key) {
        case "MediaPlayPause": toggle(); break;
        case "MediaPlay": if (video.paused) toggle(); break;
        case "MediaPause": if (!video.paused) toggle(); break;
        case "MediaFastForward": jump(10); flash("right", 10); break;
        case "MediaRewind": jump(-10); flash("left", -10); break;
        default: mediaKey = false;
      }
      if (mediaKey) { e.preventDefault(); wake(); return; }
      if (e.target.closest && e.target.closest("input, textarea, select, [contenteditable]")) {
        // The volume slider keeps Left and Right for the volume until its
        // end; Up and Down are how focus leaves it.
        if (e.target.matches && e.target.matches(".player-volume") && (e.key === "ArrowUp" || e.key === "ArrowDown")) {
          e.preventDefault(); wake(); moveVertical(e.key); return;
        }
        // At the end of its range a Right (or Left) can't change the volume
        // any more, so it moves on to the next button: without this the
        // buttons after the slider (settings, fullscreen) are out of reach.
        // The saved volume starts at the maximum, so Right usually passes at once.
        var vol = e.target;
        if (vol.matches && vol.matches(".player-volume") &&
            ((e.key === "ArrowRight" && +vol.value >= +vol.max) || (e.key === "ArrowLeft" && +vol.value <= +vol.min))) {
          e.preventDefault(); wake(); moveAlongBar(e.key, vol); return;
        }
        if (e.key !== "Escape") return;
      }
      // The page's own keys stay the page's: Space and arrows act on the
      // player only when it has focus (else they scroll, press a link…);
      // the letters also when nothing in particular has focus.
      var focus = document.activeElement;
      var inPlayer = focus && root.contains(focus);
      // In fullscreen only the player shows, but focus can be outside it:
      // Android WebView drops it when it moves the page into its fullscreen
      // view. Keys then go to the player, from its play/pause.
      if (!inPlayer && fsElement() === root) {
        fsHome().focus({ preventScroll: true });
        focus = document.activeElement;
        inPlayer = root.contains(focus);
      }
      var onPage = !focus || focus === document.body || focus === document.documentElement;
      if (!inPlayer && !(onPage && /^[kfmiKFMI]$/.test(e.key)) && !(e.key === "Escape" && menuOpen())) return;
      wake();
      if (e.key === "Escape" && menuOpen()) { e.preventDefault(); goBack(); return; }
      if (menuOpen() && menu.contains(document.activeElement)) {
        // Up/Down/Home/End move through the menu; Enter and Space choose
        // natively; Tab leaves it closed.
        var bs = menuButtons(), i = bs.indexOf(document.activeElement), next = -1;
        if (e.key === "ArrowDown") next = (i + 1) % bs.length;
        else if (e.key === "ArrowUp") next = (i - 1 + bs.length) % bs.length;
        else if (e.key === "Home") next = 0;
        else if (e.key === "End") next = bs.length - 1;
        else if ((e.key === "ArrowLeft" || e.key === "ArrowRight") && document.activeElement.dataset.label && document.activeElement.dataset.timing) {
          next = bs.indexOf(timingGroup.querySelector('button[data-timing="' + (e.key === "ArrowLeft" ? "-0.1" : "0.1") + '"]'));
        }
        else if ((e.key === "ArrowLeft" || e.key === "ArrowRight") && document.activeElement.dataset.size) {
          // Between − and +, as they sit side by side.
          next = bs.indexOf(sizeGroup.querySelector('button[data-size="' + (e.key === "ArrowLeft" ? "-10" : "10") + '"]'));
        }
        else if (e.key === "Tab") { closeMenu(); settingsBtn.focus(); e.preventDefault(); return; }
        if (next >= 0 && bs[next]) { e.preventDefault(); bs[next].focus(); }
        return;
      }
      // Space on a button reached with the keyboard presses it; after a
      // mouse click it still plays or pauses.
      if (e.key === " " && e.target.closest && e.target.closest("button") && keyboardFocused(e.target)) return;
      // A remote's OK (Enter) on the picture plays or pauses, as a click on
      // it does; on a button it stays that button's own press.
      if (e.key === "Enter" && scrubbing) { e.preventDefault(); endScrub(); return; } // OK: jump now
      if (e.key === "Enter" && (focus === root || focus === video)) { e.preventDefault(); toggle(); return; }
      if (inPlayer && (e.key === "ArrowUp" || e.key === "ArrowDown")) { e.preventDefault(); moveVertical(e.key); return; }
      if (inPlayer && (e.key === "ArrowLeft" || e.key === "ArrowRight") && inBar(focus)) { e.preventDefault(); moveAlongBar(e.key, focus); return; }
      switch (e.key) {
        case " ": case "k": e.preventDefault(); toggle(); break;
        case "ArrowLeft": e.preventDefault(); scrub(-1); break;
        case "ArrowRight": e.preventDefault(); scrub(1); break;
        case "f": case "F": e.preventDefault(); fullscreen(); break;
        case "m": case "M": e.preventDefault(); toggleMute(); break;
        case "i": case "I": e.preventDefault(); showStats(statsBox.hidden); break;
      }
    });

    // Controls hide after 3 seconds without input while playing, but not
    // while the menu is open or the seek bar is held.
    var idleTimer = null;
    // While the controls show, the subtitles move up above them (CSS, by
    // --sub-lift: the controls' height); they come back down when the
    // controls hide.
    var controlsBox = root.querySelector(".player-controls");
    function measureLift() {
      root.style.setProperty("--sub-lift", controlsBox.offsetHeight + "px");
    }
    measureLift();
    on(window, "resize", measureLift);
    on(document, "fullscreenchange", function () { requestAnimationFrame(measureLift); });
    on(document, "webkitfullscreenchange", function () { requestAnimationFrame(measureLift); });

    function wake() {
      root.classList.remove("idle");
      clearTimeout(idleTimer);
      idleTimer = setTimeout(function () {
        if (!video.paused && !menuOpen() && !dragging && !scrubbing) root.classList.add("idle");
      }, 3000);
    }
    function showControls() { wake(); }
    function hideControls() { clearTimeout(idleTimer); root.classList.add("idle"); }
    video.addEventListener("pause", function () { root.classList.remove("idle"); });
    // Start the hide timer when playback starts late, but don't bring
    // hidden controls back after a stall or a skip.
    video.addEventListener("playing", function () {
      root.classList.remove("loading");
      if (!root.classList.contains("idle")) wake();
    });
    // The menu's place depends on the controls' height; close it when the window changes.
    on(window, "resize", closeMenu);

    // flash shows "−10" / "+10" on one side; quick repeats add up.
    var flashes = { left: { el: root.querySelector(".player-flash.left"), sum: 0, timer: null },
      right: { el: root.querySelector(".player-flash.right"), sum: 0, timer: null } };
    function flash(side, seconds) {
      var f = flashes[side];
      f.sum += seconds;
      f.el.textContent = (f.sum < 0 ? "−" : "+") + Math.abs(f.sum);
      f.el.hidden = false;
      clearTimeout(f.timer);
      f.timer = setTimeout(function () { f.el.hidden = true; f.sum = 0; }, 600);
    }

    // Taps on the picture (not on a control). Touch: one tap shows or
    // hides the controls; two taps skip on the left or right third and
    // toggle fullscreen in the middle. Mouse: click plays or pauses,
    // double click toggles fullscreen.
    var TAP_MS = 250;
    var tapTimer = null, lastTapAt = 0, lastDoubleAt = 0, lastTouchAt = 0;
    function onSurface(el) {
      return !el.closest("button, a, input, .player-menu, .player-controls");
    }
    function sideOf(clientX) {
      var r = root.getBoundingClientRect();
      var f = (clientX - r.left) / (r.width || 1);
      return f < 1 / 3 ? "left" : f > 2 / 3 ? "right" : "middle";
    }
    function doubleTap(side) {
      if (side === "left") { jump(-10); flash("left", -10); }
      else if (side === "right") { jump(10); flash("right", 10); }
      else fullscreen();
    }
    root.addEventListener("pointerdown", function (e) {
      var touch = e.pointerType !== "mouse"; // touch and pen
      if (touch) lastTouchAt = Date.now();
      // Touching a control keeps the controls up; a tap on the picture
      // decides for itself once it is known to be single or double.
      if (!touch || !onSurface(e.target)) wake();
    }, { passive: true });
    root.addEventListener("mousemove", function () {
      if (Date.now() - lastTouchAt > 800) wake(); // browsers fake a mousemove after a tap
    }, { passive: true });
    root.addEventListener("pointerup", function (e) {
      if (e.button !== 0 || !onSurface(e.target) || menuOpen()) return;
      var now = Date.now();
      var touch = e.pointerType !== "mouse";
      var side = sideOf(e.clientX);
      // Further quick taps after a double tap keep skipping.
      if (touch && side !== "middle" && now - lastDoubleAt < 600) {
        clearTimeout(tapTimer); tapTimer = null;
        lastDoubleAt = now;
        doubleTap(side);
        return;
      }
      if (tapTimer && now - lastTapAt < TAP_MS) {
        clearTimeout(tapTimer); tapTimer = null;
        lastDoubleAt = touch && side !== "middle" ? now : 0; // only side skips chain
        if (touch) doubleTap(side); else fullscreen();
        return;
      }
      lastTapAt = now;
      tapTimer = setTimeout(function () {
        tapTimer = null;
        if (!touch) { toggle(); wake(); return; }
        if (root.classList.contains("idle")) showControls(); else hideControls();
      }, TAP_MS);
    });

    // Leaving through an htmx link: save before the next page is asked
    // for, so it shows the new size.
    on(document, "htmx:beforeRequest", saveSize);
    on(window, "pagehide", function () { saveSize(); if (!leaving) { leaving = true; save("stop"); } });

    // --- Playback stats (i, or Settings > Playback stats): what the browser
    // and Jellyfin see, to tell a slow network from a slow conversion or a
    // struggling decoder. Counted from each stream's start, so they're there
    // whenever the panel opens; the panel stays open from video to video.
    var STATS_KEY = "media.player.stats";
    var statsBox = root.querySelector(".player-stats");
    var st = null;     // this stream's counts
    var seekWait = false; // a wait for data that a seek caused, not a stall
    function resetStats() {
      st = { loadAt: performance.now(), startup: 0, stalls: 0, stallTime: 0, stallAt: 0, lastStall: 0,
        freezes: 0, lastT: -1, sameSince: 0, frozen: false, frags: [], errors: 0, lastError: "",
        samples: [], tc: null, tcAt: 0, tcBusy: false };
      seekWait = false;
    }
    resetStats();

    function watchHls(h) {
      var E = window.Hls.Events;
      h.on(E.FRAG_LOADED, function (_, data) {
        var f = data.frag, s = f && f.stats;
        if (!s || f.type !== "main" || !s.loading) return;
        st.frags.push({ dur: f.duration, bytes: s.loaded, ms: Math.max(1, s.loading.end - s.loading.start),
          ttfb: Math.max(0, s.loading.first - s.loading.start) });
        if (st.frags.length > 10) st.frags.shift();
      });
      h.on(E.ERROR, function (_, data) {
        st.errors++;
        st.lastError = data.details + (data.fatal ? " (fatal)" : "");
      });
    }

    function bufferEnd() {
      var b = video.buffered, t = video.currentTime;
      for (var i = 0; i < b.length; i++) if (b.start(i) <= t + 0.5 && b.end(i) >= t) return b.end(i);
      return t;
    }
    function frames() {
      if (video.getVideoPlaybackQuality) {
        var q = video.getVideoPlaybackQuality();
        return { dropped: q.droppedVideoFrames, total: q.totalVideoFrames };
      }
      return { dropped: video.webkitDroppedFrameCount || 0, total: video.webkitDecodedFrameCount || 0 };
    }

    video.addEventListener("seeking", function () { seekWait = true; st.samples = []; });
    video.addEventListener("seeked", function () { seekWait = false; });
    video.addEventListener("waiting", function () {
      if (!video.paused && !seekWait && st.startup && !st.stallAt) st.stallAt = performance.now();
    });
    function endStall() {
      if (!st.stallAt) return;
      var d = performance.now() - st.stallAt;
      st.stallAt = 0;
      st.stalls++;
      st.stallTime += d;
      st.lastStall = d;
    }
    video.addEventListener("playing", function () {
      if (!st.startup) st.startup = performance.now() - st.loadAt;
      endStall();
      seekWait = false;
    });
    video.addEventListener("pause", endStall);
    video.addEventListener("error", function () {
      st.errors++;
      st.lastError = "video " + (video.error ? video.error.code + " " + (video.error.message || "") : "");
    });

    // sample runs every second: the buffer's growth and dropped frames over
    // the last 5 seconds, and freezes: playing, not waiting for data, yet
    // the picture doesn't move (a stuck decoder or a buffer hls.js can't
    // get past, which the browser doesn't report as waiting).
    function sample() {
      var now = performance.now(), f = frames();
      st.samples.push({ t: now, end: bufferEnd(), dropped: f.dropped, total: f.total });
      while (st.samples.length > 6) st.samples.shift();
      var moving = video.currentTime !== st.lastT;
      st.lastT = video.currentTime;
      if (video.paused || video.seeking || st.stallAt || !st.startup || moving) {
        st.sameSince = 0;
        st.frozen = false;
      } else if (!st.sameSince) {
        st.sameSince = now;
      } else if (!st.frozen && now - st.sameSince > 2000) {
        st.frozen = true;
        st.freezes++;
      }
      if (!statsBox.hidden) {
        pollTranscode();
        renderStats();
      }
    }
    var statsTimer = setInterval(sample, 1000);

    // Jellyfin's conversion speed, every 2 seconds while the panel shows.
    function pollTranscode() {
      if (!session || session.direct || st.tcBusy || performance.now() - st.tcAt < 2000) return;
      var mine = st;
      mine.tcBusy = true;
      fetch("/play/" + parts[part].id + "/stats?ms=" + encodeURIComponent(session.mediaSourceId), { credentials: "same-origin" })
        .then(function (r) { return r.ok ? r.json() : null; })
        .then(function (t) { mine.tc = t; })
        .catch(noop)
        .then(function () { mine.tcBusy = false; mine.tcAt = performance.now(); });
    }

    function mbit(bps) { return (bps / 1e6).toFixed(bps < 1e7 ? 1 : 0) + " Mbit/s"; }
    function secs(ms) { return (ms / 1000).toFixed(1) + " s"; }
    function statRows() {
      var rows = [], info = (session && session.info) || {}, tc = st.tc;
      function row(k, v, bad) { rows.push([k, v, !!bad]); }
      var mode = !session ? "…" : session.direct ? "direct play" :
        "HLS via " + (nativeHls() ? "the browser" : "hls.js") +
        (tc && tc.active ? (tc.videoDirect ? ", video copied" : ", video converted") : "");
      row("Mode", mode);
      if (info.reasons && info.reasons.length) row("Why", info.reasons.join(", "));
      if (info.videoCodec) {
        row("Source", [info.videoCodec, info.width + "×" + info.height, info.fps ? info.fps.toFixed(3).replace(/\.?0+$/, "") + " fps" : "",
          info.videoRange, info.container, info.bitrate ? mbit(info.bitrate) : ""].filter(Boolean).join(" · "));
      }
      var screenSize = appScreen && appScreen.maxWidth ?
        appScreen.maxWidth + "×" + appScreen.maxHeight +
          (appScreen.width !== appScreen.maxWidth ? " (now " + appScreen.width + "×" + appScreen.height + ")" : "") :
        Math.round(screen.width * devicePixelRatio) + "×" + Math.round(screen.height * devicePixelRatio);
      var hdrKinds = appScreen && appScreen.hdr && appScreen.hdr.length ? " (" + appScreen.hdr.join(", ") + ")" : "";
      row("Showing", (video.videoWidth || 0) + "×" + (video.videoHeight || 0) + " on " + screenSize +
        (caps.hdr ? ", HDR screen" + hdrKinds : ", SDR screen"));

      var ahead = Math.max(0, bufferEnd() - video.currentTime);
      var sm = st.samples, grow = "";
      if (sm.length > 1) {
        var a = sm[0], z = sm[sm.length - 1], dt = (z.t - a.t) / 1000;
        if (dt > 0) grow = " · grows " + ((z.end - a.end) / dt).toFixed(2) + " s/s";
      }
      row("Buffer", ahead.toFixed(1) + " s ahead" + grow, !video.paused && ahead < 2);

      if (hls) {
        row("Bandwidth", "hls.js estimate " + mbit(hls.bandwidthEstimate || 0));
        if (st.frags.length) {
          var dur = 0, ms = 0, bytes = 0, ttfb = 0;
          st.frags.forEach(function (f) { dur += f.dur; ms += f.ms; bytes += f.bytes; ttfb += f.ttfb; });
          var x = dur * 1000 / ms;
          row("Segments", st.frags.length + " last: " + x.toFixed(1) + "× realtime · " + mbit(bytes * 8000 / ms) +
            " · stream " + mbit(bytes * 8 / dur) + " · first byte " + Math.round(ttfb / st.frags.length) + " ms", x < 1.2);
          var l = st.frags[st.frags.length - 1];
          row("Last segment", l.dur.toFixed(1) + " s of video, " + (l.bytes / 1e6).toFixed(1) + " MB in " + secs(l.ms) +
            " (first byte " + Math.round(l.ttfb) + " ms)");
        }
      }
      if (session && !session.direct) {
        if (!tc) row("Jellyfin", "…");
        else if (!tc.active) row("Jellyfin", "not converting now");
        else {
          var speed = info.fps && tc.fps ? tc.fps / info.fps : 0;
          var what = (tc.videoDirect ? "video copied" : "video to " + tc.videoCodec + (tc.hwAccel && tc.hwAccel !== "none" ? " (" + tc.hwAccel + ")" : " (CPU)")) +
            " · audio " + (tc.audioDirect ? "copied" : "to " + tc.audioCodec);
          row("Jellyfin", what);
          var done = tc.completion >= 99.9;
          row("Conversion", (tc.fps ? tc.fps.toFixed(0) + " fps" : "? fps") + (speed ? " = " + speed.toFixed(2) + "× realtime" : "") +
            " · " + (tc.completion || 0).toFixed(1) + "% done" + (tc.bitrate ? " · " + mbit(tc.bitrate) : ""), speed && speed < 1.05 && !done);
          if (tc.reasons && tc.reasons.length) row("Jellyfin why", tc.reasons.join(", "));
        }
      }
      var f = frames(), recent = sm.length > 1 ? f.dropped - sm[0].dropped : 0;
      row("Frames", "dropped " + f.dropped + " of " + f.total + (sm.length > 1 ? " · " + recent + " in last 5 s" : ""), recent > 0);
      var stalling = st.stallAt ? " · stalled now " + secs(performance.now() - st.stallAt) : "";
      row("Stalls", st.stalls + (st.stalls ? " · " + secs(st.stallTime) + " in all · last " + secs(st.lastStall) : "") + stalling,
        st.stalls > 0 || st.stallAt);
      row("Freezes", st.freezes + (st.frozen ? " · frozen now" : "") + " (picture stopped without waiting for data)", st.freezes > 0);
      row("Started in", !st.startup ? "…" : st.startup < 1000 ? Math.round(st.startup) + " ms" : secs(st.startup));
      row("State", "readyState " + video.readyState + " · networkState " + video.networkState + (video.paused ? " · paused" : ""));
      if (st.errors) row("Errors", st.errors + " · last " + st.lastError, true);
      return rows;
    }
    function renderStats() {
      statsBox.replaceChildren.apply(statsBox, statRows().map(function (r) {
        var div = document.createElement("div"), k = document.createElement("span"), v = document.createElement("span");
        k.className = "k";
        k.textContent = r[0];
        v.textContent = r[1];
        if (r[2]) v.className = "bad";
        div.appendChild(k);
        div.appendChild(v);
        return div;
      }));
    }
    function showStats(on) {
      statsBox.hidden = !on;
      try { if (on) localStorage.setItem(STATS_KEY, "1"); else localStorage.removeItem(STATS_KEY); } catch (_) {}
      if (on) { st.tcAt = 0; pollTranscode(); renderStats(); }
    }
    try { if (localStorage.getItem(STATS_KEY)) showStats(true); } catch (_) {}

    // Focus starts on the fullscreen button: on a TV remote OK then goes
    // fullscreen, and the arrows reach the other controls from there. The
    // player itself (when there's no such button) takes it otherwise.
    (fsButton.hidden ? root : fsButton).focus({ preventScroll: true });
    // In the app (TV and phone) the video opens fullscreen. The press that
    // opened the page is what lets it ask; when the browser refuses (no
    // recent press, e.g. a reload), the player just stays on the page.
    if (window.HomeServerApp && !fsButton.hidden && !fsElement()) {
      var asked = fullscreen();
      if (asked) asked.then(function () { if (fsElement() === root) fsHome().focus({ preventScroll: true }); });
    }
    wake();
    load({ start: startAt });

    return function teardown() {
      dead = true;
      coverCutout(false);
      saveSize();
      cueStyle.remove();
      if (!leaving) {
        leaving = true;
        save("stop");
      }
      listeners.forEach(function (l) { l[0].removeEventListener(l[1], l[2], l[3]); });
      clearTimeout(idleTimer);
      clearTimeout(tapTimer);
      clearTimeout(scrubTimer);
      clearInterval(dlTimer);
      clearInterval(statsTimer);
      clearTimeout(flashes.left.timer);
      clearTimeout(flashes.right.timer);
      if (hls) { hls.destroy(); hls = null; }
      video.pause();
      video.removeAttribute("src");
      video.load();
    };
  }
})();
