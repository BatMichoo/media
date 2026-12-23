// A part of a form marked data-shown-by="<file input id>" shows only while
// that input has a file chosen: the subtitle language waits for a
// subtitle file. One listener on the document covers forms htmx swaps in.
(function () {
  "use strict";
  if (window.mediaFormsShownBy) return; // htmx may run this file again
  window.mediaFormsShownBy = true;

  document.addEventListener("change", function (e) {
    var input = e.target;
    if (!input || input.type !== "file" || !input.id) return;
    var has = input.files && input.files.length > 0;
    document.querySelectorAll('[data-shown-by="' + input.id + '"]').forEach(function (el) {
      el.hidden = !has;
    });
  });
})();
