(function () {
  function slugify(text) {
    return String(text || "")
      .trim()
      .toLowerCase()
      .replace(/[^\w\s-]/g, "")
      .replace(/\s+/g, "-");
  }

  function ensureId(el) {
    if (el.id) return el.id;
    var id = slugify(el.textContent);
    var base = id || "section";
    var n = 0;
    while (document.getElementById(id)) {
      n += 1;
      id = base + "-" + n;
    }
    el.id = id;
    return id;
  }

  function buildToc(article) {
    var headings = article.querySelectorAll("h2, h3");
    if (!headings.length) return null;

    var aside = document.createElement("aside");
    aside.className = "page-toc";
    aside.setAttribute("aria-label", "On this page");

    var title = document.createElement("div");
    title.className = "page-toc__title";
    title.textContent = "On this page";
    aside.appendChild(title);

    var ul = document.createElement("ul");
    headings.forEach(function (h) {
      var id = ensureId(h);
      var li = document.createElement("li");
      li.className = h.tagName === "H3" ? "toc-h3" : "toc-h2";
      var a = document.createElement("a");
      // Docsify history mode addresses headings as ?id=<slug>.
      a.href = window.location.pathname + "?id=" + id;
      a.dataset.id = id;
      a.textContent = (h.textContent || "").trim();
      a.addEventListener("click", function (ev) {
        ev.preventDefault();
        ev.stopPropagation(); // keep Docsify's own link router out of it
        h.scrollIntoView({ behavior: "smooth", block: "start" });
        history.replaceState(null, "", a.href);
        setActive(aside, a);
      });
      li.appendChild(a);
      ul.appendChild(li);
    });
    aside.appendChild(ul);
    return aside;
  }

  function setActive(aside, activeLink) {
    aside.querySelectorAll("a").forEach(function (a) {
      a.classList.toggle("active", a === activeLink);
    });
  }

  function mountToc() {
    document.querySelectorAll(".page-toc").forEach(function (el) {
      el.remove();
    });

    var article =
      document.querySelector("article.markdown-section") ||
      document.querySelector("#main") ||
      document.querySelector(".content");
    if (!article) return;

    var toc = buildToc(article);
    if (!toc) return;

    // Desktop: fixed aside (CSS). Mobile: insert above article body.
    if (window.matchMedia("(max-width: 1099px)").matches) {
      article.insertBefore(toc, article.firstChild);
    } else {
      document.body.appendChild(toc);
    }

    // Highlight section while scrolling.
    var links = [...toc.querySelectorAll("a")];
    var observer = new IntersectionObserver(
      function (entries) {
        entries.forEach(function (entry) {
          if (!entry.isIntersecting) return;
          var id = entry.target.id;
          var link = links.find(function (a) {
            return a.dataset.id === id;
          });
          if (link) setActive(toc, link);
        });
      },
      { rootMargin: "0px 0px -70% 0px", threshold: 0 }
    );
    article.querySelectorAll("h2, h3").forEach(function (h) {
      observer.observe(h);
    });
  }

  function install(hook) {
    hook.doneEach(mountToc);
  }

  window.$docsify = window.$docsify || {};
  window.$docsify.plugins = (window.$docsify.plugins || []).concat(install);
})();
