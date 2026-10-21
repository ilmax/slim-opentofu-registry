/* Map docs fences (```terraform / ```shell) onto Prism grammars we vendor. */
(function () {
  if (!window.Prism || !Prism.languages) return;
  if (Prism.languages.hcl) {
    Prism.languages.terraform = Prism.languages.hcl;
  }
  if (Prism.languages.bash) {
    Prism.languages.shell = Prism.languages.bash;
  }
})();
