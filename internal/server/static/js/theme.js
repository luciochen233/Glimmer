// Theme switch. Loaded in <head> so the stored choice applies before first
// paint. Dark is the default; light follows the OS unless the visitor chose.
(function() {
    'use strict';
    var KEY = 'glimmer-theme';
    var root = document.documentElement;
    try {
        var t = localStorage.getItem(KEY);
        if (t === 'light' || t === 'dark') root.setAttribute('data-theme', t);
    } catch (e) {}

    document.addEventListener('click', function(e) {
        var btn = e.target && e.target.closest && e.target.closest('.theme-toggle');
        if (!btn) return;
        var current = root.getAttribute('data-theme') ||
            (window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark');
        var next = current === 'light' ? 'dark' : 'light';
        root.setAttribute('data-theme', next);
        try { localStorage.setItem(KEY, next); } catch (e2) {}
    });
})();
