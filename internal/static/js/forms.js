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

// Several .torrent files on the Add page: instead of the one subtitle
// field, a row per torrent with the episode code read from its file name
// and its own subtitle input, sent as subtitles_<i> (i = the file's place
// in the torrent input, as the server counts them).
(function () {
  "use strict";
  if (window.mediaFormsTorrentRows) return;
  window.mediaFormsTorrentRows = true;

  // The same patterns as subtitles.EpisodeCode (internal/subtitles).
  var sxxeyy = /(?:^|[^a-z0-9])s(\d{1,2})[ ._-]?e(\d{1,3})(?:[^0-9]|$)/i;
  var nxnn = /(?:^|[^a-z0-9])(\d{1,2})x(\d{2,3})(?:[^0-9a-z]|$)/i;

  function two(n) {
    n = String(parseInt(n, 10));
    return n.length < 2 ? "0" + n : n;
  }

  function episodeCode(name) {
    var m = sxxeyy.exec(name) || nxnn.exec(name);
    return m ? "S" + two(m[1]) + "E" + two(m[2]) : "";
  }

  function setShown(el, shown) {
    if (el) el.hidden = !shown;
  }

  document.addEventListener("change", function (e) {
    var input = e.target;
    if (!input || input.id !== "torrent" || !input.form) return;
    var form = input.form;
    var rows = form.querySelector("#torrent-rows");
    var single = form.querySelector("[data-single-subs]");
    var singleInput = single && single.querySelector('input[type="file"]');
    var langBlock = form.querySelector('[data-shown-by="subtitles"]');
    var list = rows && rows.querySelector(".torrent-rows-list");
    if (!list) return;
    var files = input.files || [];
    list.textContent = "";
    if (files.length < 2) {
      setShown(rows, false);
      setShown(single, true);
      setShown(langBlock, !!(singleInput && singleInput.files && singleInput.files.length));
      return;
    }
    if (singleInput) singleInput.value = "";
    setShown(single, false);
    var accept = rows.getAttribute("data-sub-accept") || "";
    for (var i = 0; i < files.length; i++) {
      var row = document.createElement("div");
      row.className = "torrent-row";
      // One label holds the code and the name, so a screen reader reads
      // both for the input; the rows' title says what the input is for.
      var label = document.createElement("label");
      label.className = "torrent-row-label";
      label.htmlFor = "torrent-subs-" + i;
      var code = document.createElement("span");
      code.className = "torrent-row-code";
      code.textContent = episodeCode(files[i].name) || "—";
      var name = document.createElement("span");
      name.className = "torrent-row-name";
      name.textContent = files[i].name;
      label.appendChild(code);
      label.appendChild(document.createTextNode(" ")); // read as two words
      label.appendChild(name);
      var subs = document.createElement("input");
      subs.type = "file";
      subs.id = "torrent-subs-" + i;
      subs.name = "subtitles_" + i;
      subs.multiple = true;
      subs.accept = accept;
      subs.setAttribute("aria-describedby", "torrent-rows-title");
      row.appendChild(label);
      row.appendChild(subs);
      list.appendChild(row);
    }
    setShown(rows, true);
    setShown(langBlock, true);
  });
})();
