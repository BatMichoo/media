// A mouse wheel over a row of cards (Continue watching, Movies, Shows)
// scrolls the row sideways instead of the page, while the row can still
// move that way; at its ends the page scrolls as usual. A touchpad's own
// sideways swipes are left alone.
(function () {
  "use strict";
  // htmx may run this file again when it swaps a page in; one listener on
  // the document is enough.
  if (window.mediaRowWheel) return;
  window.mediaRowWheel = true;

  document.addEventListener("wheel", function (e) {
    if (e.ctrlKey || e.shiftKey || Math.abs(e.deltaX) >= Math.abs(e.deltaY)) return;
    var row = e.target.closest && e.target.closest("[data-nav-row]");
    if (!row || row.scrollWidth <= row.clientWidth) return;
    // Lines or pages (older mice and browsers) in pixels, roughly.
    var dy = e.deltaY * (e.deltaMode === 1 ? 40 : e.deltaMode === 2 ? row.clientWidth : 1);
    var max = row.scrollWidth - row.clientWidth;
    if ((dy < 0 && row.scrollLeft <= 0) || (dy > 0 && row.scrollLeft >= max - 1)) return;
    e.preventDefault();
    row.scrollBy({ left: dy, behavior: "auto" });
  }, { passive: false });
})();
