(function () {
  var cache = {};

  function parseRoute(path) {
    var parts = String(path || "/")
      .replace(/\.md$/i, "")
      .replace(/\/+/g, "/")
      .replace(/\/$/, "")
      .split("/")
      .filter(Boolean);
    if (!parts.length) return null;
    var slug = parts[0];
    var version = null;
    var restStart = 1;
    if (parts.length > 1 && /^\d+\.\d+(\.\d+)?$/.test(parts[1])) {
      version = parts[1];
      restStart = 2;
    }
    return {
      slug: slug,
      version: version,
      rest: parts.slice(restStart).join("/"),
    };
  }

  function fetchMeta(slug) {
    if (cache[slug]) return cache[slug];
    cache[slug] = fetch("/" + slug + "/meta.json")
      .then(function (r) {
        if (!r.ok) throw new Error("meta " + r.status);
        return r.json();
      })
      .catch(function () {
        delete cache[slug];
        return null;
      });
    return cache[slug];
  }

  function targetPath(meta, selected, rest) {
    var base;
    if (selected === meta.latest) {
      base = "/" + meta.slug;
    } else {
      base = "/" + meta.slug + "/" + selected;
    }
    if (rest) return base + "/" + rest;
    return base + "/";
  }

  function removeBar() {
    document.querySelectorAll(".provider-nav").forEach(function (el) {
      el.remove();
    });
  }

  function mountBrandIcon() {
    var link =
      document.querySelector(".app-name-link") ||
      document.querySelector(".app-name a") ||
      document.querySelector(".app-name");
    if (!link || link.querySelector(".app-name__icon")) return;
    var img = document.createElement("img");
    img.className = "app-name__icon";
    img.src = "/favicon.svg";
    img.alt = "";
    img.width = 22;
    img.height = 22;
    link.insertBefore(img, link.firstChild);
  }

  function mountBar(meta, route) {
    removeBar();
    var current = route.version || meta.latest || "";
    var bar = document.createElement("div");
    bar.className = "provider-nav";

    var crumb = document.createElement("nav");
    crumb.className = "provider-nav__crumb";
    crumb.setAttribute("aria-label", "Breadcrumb");

    var aProviders = document.createElement("a");
    aProviders.href = "/";
    aProviders.textContent = "Providers";
    crumb.appendChild(aProviders);

    crumb.appendChild(document.createTextNode(" / "));

    var aName = document.createElement("a");
    aName.href = "/" + meta.slug + "/";
    aName.textContent = meta.title || meta.slug;
    crumb.appendChild(aName);

    if (current) {
      crumb.appendChild(document.createTextNode(" / "));
      var verSpan = document.createElement("span");
      verSpan.className = "provider-nav__ver";
      verSpan.textContent = current;
      crumb.appendChild(verSpan);
    }

    bar.appendChild(crumb);

    if (meta.versions && meta.versions.length) {
      var select = document.createElement("select");
      select.className = "provider-nav__select";
      select.setAttribute("aria-label", "Provider version");
      meta.versions.forEach(function (v) {
        var opt = document.createElement("option");
        opt.value = v;
        opt.textContent = v === meta.latest ? v + " (latest)" : v;
        if (v === current) opt.selected = true;
        select.appendChild(opt);
      });
      select.addEventListener("change", function () {
        var next = targetPath(meta, select.value, route.rest);
        window.location.assign(next);
      });
      bar.appendChild(select);
    }

    // Mount inside the article column so chrome shares document padding.
    var article =
      document.querySelector("article.markdown-section") ||
      document.querySelector(".markdown-section");
    if (article) {
      article.insertBefore(bar, article.firstChild);
    } else {
      var content =
        document.querySelector("section.content") ||
        document.querySelector(".content");
      if (content) content.insertBefore(bar, content.firstChild);
    }
  }

  function update() {
    mountBrandIcon();
    var path = window.location.pathname || "/";
    var route = parseRoute(path);
    if (!route) {
      removeBar();
      return;
    }
    fetchMeta(route.slug).then(function (meta) {
      if (!meta) {
        removeBar();
        return;
      }
      mountBar(meta, route);
    });
  }

  function install(hook) {
    hook.doneEach(update);
  }

  window.$docsify = window.$docsify || {};
  window.$docsify.plugins = (window.$docsify.plugins || []).concat(install);
})();
