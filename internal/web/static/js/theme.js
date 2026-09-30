// theme.js — runs before the first paint (task 11.1). It puts the theme
// on <html data-theme>: the one this browser's viewer picked in the theme
// menu, or, on "Match the system", high contrast when the system asks for
// more contrast, else the system's light or dark. Loaded as a file and not
// deferred, so no page flashes the other theme and the CSP (default-src
// 'self') needs no inline script. shell.js keeps it current afterwards.
(function () {
  var pick = "system";
  try { pick = localStorage.getItem("sift-theme") || "system"; } catch (e) { /* storage blocked: follow the system */ }
  var media = function (q) { try { return window.matchMedia(q).matches; } catch (e) { return false; } };
  var theme = pick;
  if (theme !== "light" && theme !== "dark" && theme !== "contrast") {
    pick = "system";
    theme = media("(prefers-contrast: more)") ? "contrast" : media("(prefers-color-scheme: dark)") ? "dark" : "light";
  }
  document.documentElement.setAttribute("data-theme", theme);
  document.documentElement.setAttribute("data-theme-pick", pick);
})();
