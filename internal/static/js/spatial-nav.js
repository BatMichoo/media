// Arrow-key navigation for the browsing pages: a TV remote's D-pad (and a
// keyboard) moves focus to the nearest link or button in the pressed
// direction, so every card and button can be reached without a mouse or Tab.
//
// It stays out of the way of keys that already mean something: a text
// field keeps Left/Right (caret), a select Up/Down, a slider Left/Right,
// and the player owns every arrow inside it.
(function () {
  "use strict";
  // htmx runs this file again each time it swaps a page in; the listener is
  // on the document and outlives every swap, so one copy is enough.
  if (window.mediaSpatialNav) return;
  window.mediaSpatialNav = true;

  var FOCUSABLE = 'a[href], button, summary, input, select, textarea, [tabindex]';
  // How far apart (px) two things can start and still count as one row.
  var ROW_SLACK = 24;
  var DIRECTIONS = { ArrowLeft: "left", ArrowRight: "right", ArrowUp: "up", ArrowDown: "down" };

  // reachable: on screen as something a person could see and press. Hidden,
  // disabled or zero-sized elements (a closed <details>' form, the narrow
  // layout's dropped buttons) must not catch focus.
  function reachable(el) {
    if (el.disabled || el.tabIndex < 0 || el.closest("[hidden], [inert]")) return false;
    if (el.tagName === "INPUT" && el.type === "hidden") return false;
    // A closed <details> (the header's Settings menu) hides its content but
    // newer browsers still give it a size and place, so without this the
    // nearest pick can be a button that can't take focus, and focus stays
    // stuck. Its own <summary> stays reachable.
    var closed = el.closest("details:not([open])");
    if (closed && !(el.tagName === "SUMMARY" && el.parentElement === closed)) return false;
    if (el.checkVisibility && !el.checkVisibility()) return false;
    var r = el.getBoundingClientRect();
    if (r.width <= 0 || r.height <= 0) return false;
    var cs = getComputedStyle(el);
    return cs.visibility !== "hidden" && cs.display !== "none";
  }

  var TEXT_INPUT = /^(text|search|email|number|password|url|tel)$/;

  // usesKey: the focused field needs this arrow for itself. Text fields use
  // Left and Right (caret), a select uses Up and Down (options); everything
  // else (file, checkbox, button inputs, links) hands every arrow to us, or
  // focus would be trapped in the subtitle upload form.
  function usesKey(el, dir) {
    var horizontal = dir === "left" || dir === "right";
    if (el.isContentEditable) return true;
    if (el.tagName === "TEXTAREA") return true;
    if (el.tagName === "SELECT") return !horizontal;
    if (el.tagName === "INPUT") {
      if (el.type === "range") return horizontal;
      return TEXT_INPUT.test(el.type) && horizontal;
    }
    return false;
  }

  function candidates() {
    return Array.prototype.filter.call(document.querySelectorAll(FOCUSABLE), reachable);
  }

  // best picks the candidate nearest to `from` in `dir`. The pages are rows
  // of cards: Up and Down go to the nearest row, Left and Right stay in the
  // same row when anything there lies that way (sideways drift counts twice,
  // and leaving the row costs more than any distance on screen).
  function best(from, list, dir) {
    var a = from.getBoundingClientRect();
    var ax = a.left + a.width / 2, ay = a.top + a.height / 2;
    var pick = null, pickScore = Infinity, near = [];
    list.forEach(function (el) {
      if (el === from || from.contains(el) || el.contains(from)) return;
      var b = el.getBoundingClientRect();
      var bx = b.left + b.width / 2, by = b.top + b.height / 2;
      var along, across;
      if (dir === "right") { if (bx <= ax) return; along = Math.max(0, b.left - a.right); across = Math.abs(by - ay); }
      else if (dir === "left") { if (bx >= ax) return; along = Math.max(0, a.left - b.right); across = Math.abs(by - ay); }
      // Up and Down need the other element to start beyond this one's edge
      // (give or take a little): a card in the same row sits a fraction of a
      // pixel higher or lower while the focused card is scaled up, and a
      // tall element beside this one isn't below or above it.
      else if (dir === "down") { if (b.top < a.bottom - ROW_SLACK) return; along = Math.max(0, b.top - a.bottom); across = Math.abs(bx - ax); }
      else { if (b.bottom > a.top + ROW_SLACK) return; along = Math.max(0, a.top - b.bottom); across = Math.abs(bx - ax); }
      if (dir === "left" || dir === "right") {
        var sameRow = b.top < a.bottom && b.bottom > a.top;
        var score = along + 2 * across + (sameRow ? 0 : 1e6);
        if (score < pickScore) { pick = el; pickScore = score; }
      } else {
        near.push({ el: el, along: along, across: across });
      }
    });
    if (dir === "left" || dir === "right") return pick;
    // Up and Down go to the nearest row: whatever starts closest that way
    // (and anything level with it), then the one most in line. A row with a
    // single card far to the side still comes before a farther row's link
    // right underneath.
    var closest = Infinity;
    near.forEach(function (n) { if (n.along < closest) closest = n.along; });
    near.forEach(function (n) {
      if (n.along <= closest + ROW_SLACK && n.across < pickScore) { pick = n.el; pickScore = n.across; }
    });
    return pick;
  }

  // first is where focus lands when nothing has it yet: the page's own
  // content before the header, topmost then leftmost among what is on screen.
  function first(list) {
    var inView = list.filter(function (el) {
      var r = el.getBoundingClientRect();
      return r.bottom > 0 && r.top < window.innerHeight;
    });
    var main = inView.filter(function (el) { return el.closest("main"); });
    var pool = main.length ? main : inView.length ? inView : list;
    pool.sort(function (x, y) {
      var a = x.getBoundingClientRect(), b = y.getBoundingClientRect();
      return a.top - b.top || a.left - b.left;
    });
    return pool[0] || null;
  }

  // entry is where Up or Down lands in a row of cards: its leftmost card
  // that is wholly in view (where the row was left), not whichever card
  // happens to sit under the one focus came from.
  function entry(next, from, list) {
    // Coming into a row section from outside it lands on its cards, not on
    // its heading's "See all" (Up from the cards reaches that).
    var section = next.closest(".row");
    if (section && !section.contains(from) && !next.closest(".row-cards")) {
      var cards = section.querySelector(".row-cards");
      if (cards) next = cards.querySelector(".card-link") || next;
    }
    var row = next.closest(".row-cards");
    if (!row || row.contains(from)) return next;
    var edge = row.getBoundingClientRect().left;
    var inRow = list.filter(function (el) { return row.contains(el) && el.closest(".media-card"); });
    var left = function (el) { return el.closest(".media-card").getBoundingClientRect().left; };
    inRow.sort(function (x, y) { return left(x) - left(y); });
    for (var i = 0; i < inRow.length; i++) if (left(inRow[i]) >= edge - 1) return inRow[i];
    return inRow[0] || next;
  }

  var smooth = !(window.matchMedia && window.matchMedia("(prefers-reduced-motion: reduce)").matches);

  // focus moves focus and scrolls it into view in one smooth motion. A card
  // in a row lines its row up to a card's start, where the row's scroll
  // snapping would end anyway, so the snap doesn't move it a second time;
  // the page then brings the row's heading up under the header.
  function focus(el) {
    el.focus({ preventScroll: true });
    var behavior = smooth ? "smooth" : "auto";
    var card = el.closest(".row-cards > .media-card");
    if (!card) {
      var section = el.closest(".row");
      if (section) showRow(section, behavior);
      else el.scrollIntoView({ block: "nearest", inline: "nearest", behavior: behavior });
      return;
    }
    var row = card.parentElement;
    var pad = parseFloat(getComputedStyle(row).scrollPaddingInlineStart) || 0;
    var r = row.getBoundingClientRect();
    // Where each card starts in the row's content: the row's snap points.
    var starts = Array.prototype.map.call(row.children, function (k) {
      return k.getBoundingClientRect().left - r.left + row.scrollLeft - pad;
    });
    var c = card.getBoundingClientRect();
    var mine = c.left - r.left + row.scrollLeft - pad;
    var target = null;
    if (c.left < r.left + pad) {
      target = mine;
    } else if (c.right > r.right - pad) {
      // The first snap point that shows the whole card.
      var need = mine + c.width + 2 * pad - row.clientWidth;
      for (var i = 0; i < starts.length; i++) {
        if (starts[i] >= need - 1) { target = starts[i]; break; }
      }
      if (target === null) target = need;
    }
    if (target !== null) row.scrollTo({ left: Math.max(0, target), behavior: behavior });
    showRow(row.closest(".row") || row, behavior);
  }

  // showRow scrolls the page so a row's heading (Continue watching, Movies,
  // Shows) sits just under the header, so the row in use is always in the
  // same place on a TV. The page's end can stop it short.
  function showRow(section, behavior) {
    var header = document.getElementById("header");
    var top = header && getComputedStyle(header).position === "sticky" ? header.getBoundingClientRect().bottom : 0;
    var y = section.getBoundingClientRect().top + window.scrollY - top - 12;
    if (Math.abs(y - window.scrollY) > 1) window.scrollTo({ top: Math.max(0, y), behavior: behavior });
  }

  document.addEventListener("keydown", function (e) {
    var dir = DIRECTIONS[e.key];
    if (!dir || e.defaultPrevented || e.ctrlKey || e.metaKey || e.altKey || e.shiftKey) return;
    // While anything is fullscreen (the player), the rest of the page is
    // hidden, so moving focus to it would put it out of sight.
    if (document.fullscreenElement || document.webkitFullscreenElement) return;
    var f = document.activeElement;
    if (f && f.closest && f.closest(".player")) return;
    if (f && usesKey(f, dir)) return;
    var list = candidates();
    var onPage = !f || f === document.body || f === document.documentElement;
    var next = onPage ? first(list) : best(f, list, dir);
    if (next && !onPage && (dir === "up" || dir === "down")) next = entry(next, f, list);
    // Nothing further that way: leave the key alone so the page can scroll.
    if (!next) return;
    e.preventDefault();
    focus(next);
  });
})();
