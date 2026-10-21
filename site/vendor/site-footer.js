(function () {
  function builtLabel(created) {
    if (!created) return "";
    var m = String(created).match(/^(\d{4}-\d{2}-\d{2})/);
    return m ? m[1] : created;
  }

  function render(info) {
    var el = document.getElementById("site-footer");
    if (!el) {
      el = document.createElement("footer");
      el.id = "site-footer";
      el.className = "site-footer";
      document.body.appendChild(el);
    }
    var chart = (info && (info.chart || info.version)) || "dev";
    var built = builtLabel(info && info.created);
    var text = "slim-opentofu-registry v" + chart;
    if (built) text += " · built " + built;
    el.textContent = text;
  }

  function install(hook) {
    hook.ready(function () {
      fetch("/version.json")
        .then(function (r) {
          if (!r.ok) throw new Error(r.status);
          return r.json();
        })
        .then(render)
        .catch(function () {
          render({ chart: "dev", created: "" });
        });
    });
  }

  window.$docsify = window.$docsify || {};
  window.$docsify.plugins = (window.$docsify.plugins || []).concat(install);
})();
