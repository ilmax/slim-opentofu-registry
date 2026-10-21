// Sidebar filter: hides non-matching sidebar entries and highlights the match.
(function () {
  var query = "";

  function nav() {
    return document.querySelector(".sidebar-nav");
  }

  function unmark(a) {
    a.querySelectorAll("mark").forEach(function (m) {
      m.replaceWith(document.createTextNode(m.textContent));
    });
    a.normalize();
  }

  function mark(a, q) {
    var w = document.createTreeWalker(a, NodeFilter.SHOW_TEXT);
    var n = w.nextNode();
    while (n) {
      var i = n.data.toLowerCase().indexOf(q);
      if (i >= 0) {
        var hit = n.splitText(i);
        hit.splitText(q.length);
        var m = document.createElement("mark");
        hit.replaceWith(m);
        m.appendChild(hit);
        return;
      }
      n = w.nextNode();
    }
  }

  // Returns true when the <li> or any descendant matches.
  function filterItem(li, q) {
    var a = li.querySelector(":scope > a");
    var self = false;
    if (a) {
      unmark(a);
      self = !q || a.textContent.toLowerCase().indexOf(q) >= 0;
      if (q && self) mark(a, q);
    }
    var kids = false;
    li.querySelectorAll(":scope > ul > li").forEach(function (c) {
      if (filterItem(c, q)) kids = true;
    });
    var show = self || kids;
    li.hidden = !show;
    return show;
  }

  function apply() {
    var n = nav();
    if (!n) return;
    var q = query.trim().toLowerCase();
    n.querySelectorAll(":scope > ul > li").forEach(function (li) {
      filterItem(li, q);
    });
  }

  function mount() {
    var n = nav();
    var box = document.querySelector(".sidebar-filter");
    var hasItems = n && n.querySelector("li");
    if (!hasItems) {
      if (box) box.remove();
      return;
    }
    if (!box) {
      box = document.createElement("div");
      box.className = "sidebar-filter";
      var input = document.createElement("input");
      input.type = "search";
      input.placeholder = "Search resources...";
      input.setAttribute("aria-label", "Filter sidebar");
      input.addEventListener("input", function () {
        query = input.value;
        apply();
      });
      box.appendChild(input);
      n.parentNode.insertBefore(box, n);
    }
    box.querySelector("input").value = query;
    apply();
  }

  function install(hook) {
    hook.doneEach(function () {
      query = "";
      mount();
    });
  }

  window.$docsify = window.$docsify || {};
  window.$docsify.plugins = (window.$docsify.plugins || []).concat(install);
})();
