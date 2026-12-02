/* RouteNest website — interactions.
   No framework, no runtime backend, no third-party requests.
   All untrusted release text is inserted with textContent, never as HTML. */
(function () {
  'use strict';

  var BASE = '/RouteNest/';
  var THEME_KEY = 'routenest-site-theme';
  var root = document.documentElement;

  function $(sel, ctx) { return (ctx || document).querySelector(sel); }
  function $all(sel, ctx) { return Array.prototype.slice.call((ctx || document).querySelectorAll(sel)); }
  function text(value, fallback) {
    return (typeof value === 'string' && value.trim()) ? value.trim() : (fallback || '');
  }

  /* ---------- Theme ---------- */
  function setTheme(theme, persist) {
    if (theme !== 'light' && theme !== 'dark') return;
    root.setAttribute('data-theme', theme);
    $all('[data-theme-toggle]').forEach(function (btn) {
      btn.setAttribute('aria-label', theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme');
      btn.setAttribute('aria-pressed', theme === 'dark' ? 'true' : 'false');
    });
    if (persist) {
      try { localStorage.setItem(THEME_KEY, theme); } catch (e) { /* ignore */ }
    }
  }
  setTheme(root.getAttribute('data-theme') === 'dark' ? 'dark' : 'light', false);
  $all('[data-theme-toggle]').forEach(function (btn) {
    btn.addEventListener('click', function () {
      setTheme(root.getAttribute('data-theme') === 'dark' ? 'light' : 'dark', true);
    });
  });

  /* ---------- Mobile navigation ---------- */
  var navToggle = $('[data-nav-toggle]');
  var nav = $('#site-nav');
  var navPanel = null;

  function closeNav(returnFocus) {
    if (!nav || !nav.classList.contains('open')) return;
    nav.classList.remove('open');
    if (navToggle) navToggle.setAttribute('aria-expanded', 'false');
    navPanel = null;
    if (returnFocus && navToggle) navToggle.focus();
  }

  function openNav() {
    if (!nav || !navToggle) return;
    nav.classList.add('open');
    navToggle.setAttribute('aria-expanded', 'true');
    var first = nav.querySelector('a');
    navPanel = nav;
    if (first) {
      // Defer focus so the active-element change happens after the open state is visible.
      window.requestAnimationFrame(function () { first.focus(); });
    }
  }

  function isMediaMobile() {
    return window.matchMedia('(max-width: 900px)').matches;
  }

  function canShowMenu() {
    return isMediaMobile() && nav.classList.contains('open');
  }

  function applyMediaState() {
    if (!isMediaMobile()) {
      nav.classList.remove('open');
      if (navToggle) navToggle.setAttribute('aria-expanded', 'false');
      if (navToggle) navToggle.style.display = '';
    } else {
      if (navToggle) navToggle.style.display = '';
    }
  }

  if (navToggle && nav) {
    applyMediaState();
    window.matchMedia('(max-width: 900px)').addEventListener('change', applyMediaState);

    navToggle.addEventListener('click', function () {
      if (nav.classList.contains('open')) {
        closeNav(true);
      } else {
        openNav();
      }
    });
    nav.addEventListener('click', function (e) {
      var link = e.target.closest('a');
      if (!link) return;
      closeNav(false);
    });
    document.addEventListener('keydown', function (e) {
      if (e.key === 'Escape' && canShowMenu()) {
        closeNav(true);
      }
    });
    document.addEventListener('click', function (e) {
      if (canShowMenu() && !nav.contains(e.target) && !navToggle.contains(e.target)) {
        closeNav(false);
      }
    });
    if (nav.classList.contains('open')) {
      navToggle.setAttribute('aria-expanded', 'true');
    }
  }

  /* ---------- Mobile nav scrim ---------- */
  var scrim = $('.scrim');

  function showScrim(show) {
    if (!scrim) return;
    scrim.classList.toggle('is-open', !!show);
  }

  // Wire the scrim to the mobile menu state so the page dims whenever the
  // hamburger menu is open.
  var origCloseNav = closeNav;
  closeNav = function (returnFocus) {
    var wasOpen = !!nav && nav.classList.contains('open');
    origCloseNav(returnFocus);
    if (wasOpen) showScrim(false);
  };
  var origOpenNav = openNav;
  openNav = function () {
    origOpenNav();
    if (nav && nav.classList.contains('open') && canShowMenu()) showScrim(true);
  };

  // The hamburger menu is only visible on small screens. On desktop the CSS
  // hides it, but we also keep our internal state in sync so app-level listeners
  // never act on a stale open menu.
  applyMediaState();
  window.matchMedia('(max-width: 900px)').addEventListener('change', applyMediaState);

  /* ---------- Header state and scroll reveal ---------- */
  var siteHeader = $('.site-header');
  if (siteHeader) {
    function syncHeader() { siteHeader.classList.toggle('is-scrolled', window.scrollY > 8); }
    window.addEventListener('scroll', syncHeader, { passive: true });
    syncHeader();
  }
  if ('IntersectionObserver' in window) {
    var revealObserver = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) {
        if (entry.isIntersecting) {
          entry.target.classList.add('is-visible');
          revealObserver.unobserve(entry.target);
        }
      });
    }, { rootMargin: '0px 0px -8% 0px', threshold: 0.08 });
    $all('.reveal').forEach(function (el) { revealObserver.observe(el); });
  } else {
    $all('.reveal').forEach(function (el) { el.classList.add('is-visible'); });
  }

  /* ---------- Back to top ---------- */
  var backTop = $('#back-top');
  if (backTop) {
    function syncBackTop() {
      backTop.classList.toggle('show', window.scrollY > 640);
    }
    window.addEventListener('scroll', syncBackTop, { passive: true });
    syncBackTop();
    backTop.addEventListener('click', function () {
      window.scrollTo({ top: 0, behavior: matchMedia('(prefers-reduced-motion: reduce)').matches ? 'auto' : 'smooth' });
    });
  }

  /* ---------- Copy buttons ---------- */
  $all('.copy-btn').forEach(function (btn) {
    btn.addEventListener('click', function () {
      var code = btn.closest('.code');
      var pre = code && code.querySelector('pre');
      if (!pre) return;
      var text = pre.innerText;
      function done() {
        var label = btn.querySelector('.copy-label');
        var original = label ? label.textContent : '';
        btn.classList.add('copied');
        if (label) label.textContent = 'Copied';
        setTimeout(function () {
          btn.classList.remove('copied');
          if (label) label.textContent = original || 'Copy';
        }, 1600);
      }
      if (navigator.clipboard && navigator.clipboard.writeText) {
        navigator.clipboard.writeText(text).then(done).catch(function () { fallbackCopy(text); done(); });
      } else {
        fallbackCopy(text);
        done();
      }
    });
  });
  function fallbackCopy(text) {
    var ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    try { document.execCommand('copy'); } catch (e) { /* ignore */ }
    document.body.removeChild(ta);
  }

  /* ---------- Docs scrollspy ---------- */
  var docsNav = $('#docs-nav');
  if (docsNav && 'IntersectionObserver' in window) {
    var links = $all('a[href^="#"]', docsNav);
    var byId = {};
    links.forEach(function (a) {
      var id = a.getAttribute('href').slice(1);
      if (id) byId[id] = a;
    });
    var visible = {};
    var observer = new IntersectionObserver(function (entries) {
      entries.forEach(function (entry) { visible[entry.target.id] = entry.isIntersecting; });
      var active = null;
      Object.keys(byId).some(function (id) { if (visible[id]) { active = id; return true; } return false; });
      if (!active) {
        var firstVisible = Object.keys(visible).filter(function (id) { return visible[id]; })[0];
        active = firstVisible || null;
      }
      links.forEach(function (a) { a.classList.toggle('active', a === byId[active]); });
    }, { rootMargin: '-20% 0px -65% 0px', threshold: 0 });
    Object.keys(byId).forEach(function (id) {
      var section = document.getElementById(id);
      if (section) observer.observe(section);
    });
  }

  /* ---------- Updates ---------- */
  var releaseList = $('#release-list');
  if (releaseList) {
    var allReleases = [];
    var activeFilter = 'all';
    var filterGroup = $('#release-filters');

    function safeUrl(url) {
      if (typeof url !== 'string') return '';
      try {
        var parsed = new URL(url, window.location.origin);
        if (parsed.protocol === 'https:' && parsed.hostname === 'github.com') return parsed.href;
      } catch (e) { /* ignore */ }
      return '';
    }
    function formatDate(value) {
      if (!value) return '';
      var d = new Date(value);
      if (isNaN(d.getTime())) return '';
      try {
        return new Intl.DateTimeFormat(undefined, { year: 'numeric', month: 'short', day: 'numeric' }).format(d);
      } catch (e) { return d.toISOString().slice(0, 10); }
    }
    function stripInline(line) {
      return line
        .replace(/!\[([^\]]*)\]\([^)]*\)/g, '$1')
        .replace(/\[([^\]]+)\]\([^)]*\)/g, '$1')
        .replace(/[*_~`]+/g, '')
        .replace(/^>\s?/, '')
        .replace(/&amp;/g, '&')
        .replace(/&lt;/g, '<')
        .replace(/&gt;/g, '>');
    }
    function renderBody(host, body) {
      host.textContent = '';
      if (!body) return;
      var lines = String(body).replace(/\r\n/g, '\n').split('\n');
      var paragraph = [];
      var list = null;
      function flushParagraph() {
        if (!paragraph.length) return;
        var p = document.createElement('p');
        p.textContent = paragraph.join(' ');
        host.appendChild(p);
        paragraph = [];
        list = null;
      }
      function flushList() { list = null; }
      function tableCells(line) {
        return line.replace(/^\s*\|/, '').replace(/\|\s*$/, '').split('|').map(function (cell) {
          return stripInline(cell.trim());
        });
      }
      for (var i = 0; i < lines.length; i++) {
        var line = lines[i].replace(/\s+$/, '');
        if (/^```/.test(line)) {
          flushParagraph();
          flushList();
          var codeLines = [];
          i++;
          while (i < lines.length && !/^```/.test(lines[i])) {
            codeLines.push(lines[i]);
            i++;
          }
          if (codeLines.length) {
            var pre = document.createElement('pre');
            pre.className = 'release-code';
            var code = document.createElement('code');
            code.textContent = codeLines.join('\n');
            pre.appendChild(code);
            host.appendChild(pre);
          }
          continue;
        }
        var heading = line.match(/^(#{1,6})\s+(.*)$/);
        if (heading) {
          flushParagraph();
          var tag = heading[1].length <= 2 ? 'h4' : 'h5';
          var h = document.createElement(tag);
          h.textContent = stripInline(heading[2]);
          host.appendChild(h);
          continue;
        }
        // Markdown table: a pipe row followed by a |---| separator row.
        if (/^\s*\|/.test(line) && i + 1 < lines.length && /^\s*\|?[\s:|-]+\|[\s:|-]*$/.test(lines[i + 1]) && /-/.test(lines[i + 1])) {
          flushParagraph();
          flushList();
          var wrap = document.createElement('div');
          wrap.className = 'table-wrap';
          var table = document.createElement('table');
          var thead = document.createElement('thead');
          var headRow = document.createElement('tr');
          tableCells(line).forEach(function (value) {
            var th = document.createElement('th');
            th.scope = 'col';
            th.textContent = value;
            headRow.appendChild(th);
          });
          thead.appendChild(headRow);
          table.appendChild(thead);
          var tbody = document.createElement('tbody');
          i += 2;
          while (i < lines.length && /^\s*\|/.test(lines[i])) {
            var tr = document.createElement('tr');
            tableCells(lines[i]).forEach(function (value) {
              var td = document.createElement('td');
              td.textContent = value;
              tr.appendChild(td);
            });
            tbody.appendChild(tr);
            i++;
          }
          i--;
          table.appendChild(tbody);
          wrap.appendChild(table);
          host.appendChild(wrap);
          continue;
        }
        var ordered = line.match(/^\s*(\d+)[.)]\s+(.*)$/);
        var bullet = line.match(/^\s*[-*+]\s+(.*)$/);
        if (ordered || bullet) {
          flushParagraph();
          var want = ordered ? 'ol' : 'ul';
          if (!list || list.tagName.toLowerCase() !== want) {
            list = document.createElement(want);
            host.appendChild(list);
          }
          var li = document.createElement('li');
          li.textContent = stripInline(ordered ? ordered[2] : bullet[1]);
          list.appendChild(li);
          continue;
        }
        if (!line.trim()) { flushParagraph(); flushList(); continue; }
        paragraph.push(stripInline(line));
      }
      flushParagraph();
    }

    function buildRelease(release) {
      var isPre = release.prerelease === true;
      var article = document.createElement('article');
      article.className = 'release ' + (isPre ? 'prerelease' : 'stable');

      var card = document.createElement('div');
      card.className = 'release-card';

      var top = document.createElement('div');
      top.className = 'release-top';
      var version = document.createElement('span');
      version.className = 'release-version';
      version.textContent = text(release.tag, 'Unnamed release');
      top.appendChild(version);
      var badge = document.createElement('span');
      badge.className = 'tag ' + (isPre ? 'warning' : 'success');
      badge.textContent = isPre ? 'Prerelease' : 'Stable';
      top.appendChild(badge);
      var date = document.createElement('span');
      date.className = 'release-date';
      date.textContent = formatDate(release.date);
      if (date.textContent) top.appendChild(date);
      card.appendChild(top);

      var name = text(release.name);
      if (name && name !== text(release.tag)) {
        var nameEl = document.createElement('p');
        nameEl.className = 'release-name';
        nameEl.textContent = name;
        card.appendChild(nameEl);
      }

      var body = document.createElement('div');
      body.className = 'release-body';
      renderBody(body, release.body);
      if (body.childNodes.length) {
        var details = document.createElement('details');
        details.className = 'release-notes';
        var summary = document.createElement('summary');
        summary.textContent = 'Release notes';
        details.appendChild(summary);
        details.appendChild(body);
        card.appendChild(details);
      }

      var assets = Array.isArray(release.assets) ? release.assets.filter(function (a) { return typeof a === 'string' && a; }) : [];
      if (assets.length) {
        var assetWrap = document.createElement('div');
        assetWrap.className = 'release-assets';
        assets.forEach(function (asset) {
          var href = 'https://github.com/dhananjaym182/RouteNest/releases/download/' + encodeURIComponent(text(release.tag)) + '/' + encodeURIComponent(asset);
          var a = document.createElement('a');
          a.href = href;
          a.textContent = asset;
          assetWrap.appendChild(a);
        });
        card.appendChild(assetWrap);
      }

      var pageUrl = safeUrl(release.url);
      if (pageUrl) {
        var actions = document.createElement('div');
        actions.className = 'release-actions';
        var link = document.createElement('a');
        link.className = 'btn btn-sm';
        link.href = pageUrl;
        link.rel = 'noopener noreferrer';
        link.target = '_blank';
        link.textContent = 'View release on GitHub';
        actions.appendChild(link);
        card.appendChild(actions);
      }

      article.appendChild(card);
      return article;
    }

    function renderReleases() {
      releaseList.textContent = '';
      var filtered = allReleases.filter(function (r) {
        if (activeFilter === 'stable') return r.prerelease !== true;
        if (activeFilter === 'prerelease') return r.prerelease === true;
        return true;
      });
      if (!filtered.length) {
        var empty = document.createElement('div');
        empty.className = 'empty-note';
        empty.textContent = allReleases.length
          ? 'No releases match this filter.'
          : 'No published releases are available in the embedded data yet. See the GitHub releases page for the authoritative list.';
        releaseList.appendChild(empty);
        return;
      }
      filtered.forEach(function (release) { releaseList.appendChild(buildRelease(release)); });
    }

    if (filterGroup) {
      $all('[data-filter]', filterGroup).forEach(function (btn) {
        btn.addEventListener('click', function () {
          activeFilter = btn.getAttribute('data-filter') || 'all';
          $all('[data-filter]', filterGroup).forEach(function (b) {
            var on = b === btn;
            b.classList.toggle('active', on);
            b.setAttribute('aria-pressed', on ? 'true' : 'false');
          });
          renderReleases();
        });
      });
    }

    fetch(BASE + 'assets/data/releases.json', { cache: 'no-store' })
      .then(function (res) { if (!res.ok) throw new Error('unavailable'); return res.json(); })
      .then(function (data) {
        allReleases = (data && Array.isArray(data.releases) ? data.releases : [])
          .filter(function (r) { return r && typeof r === 'object'; })
          .sort(function (a, b) { return new Date(b.date || 0) - new Date(a.date || 0); });
      })
      .catch(function () { allReleases = []; })
      .then(function () {
        renderReleases();
        var meta = $('#releases-meta');
        if (meta && allReleases.length) {
          meta.textContent = allReleases.length + (allReleases.length === 1 ? ' published release.' : ' published releases.');
        }
      });
  }

  /* ---------- Release metadata hydration ---------- */
  var releaseDataPromise = null;
  function loadReleaseData() {
    if (!releaseDataPromise) {
      releaseDataPromise = fetch(BASE + 'assets/data/releases.json', { cache: 'no-store' })
        .then(function (res) { if (!res.ok) throw new Error('unavailable'); return res.json(); })
        .then(function (data) {
          return (data && Array.isArray(data.releases) ? data.releases : [])
            .filter(function (r) { return r && typeof r.tag === 'string' && r.tag; })
            .sort(function (a, b) { return new Date(b.date || 0) - new Date(a.date || 0); });
        });
    }
    return releaseDataPromise;
  }
  function latestStableRelease(releases) {
    for (var i = 0; i < releases.length; i++) {
      if (releases[i].prerelease !== true) return releases[i];
    }
    return releases.length ? releases[0] : null;
  }
  function releaseDateText(value) {
    if (!value) return '';
    var d = new Date(value);
    if (isNaN(d.getTime())) return '';
    try {
      return new Intl.DateTimeFormat(undefined, { year: 'numeric', month: 'short', day: 'numeric' }).format(d);
    } catch (e) { return d.toISOString().slice(0, 10); }
  }
  function releaseLinkUrl(value) {
    if (typeof value !== 'string') return '';
    try {
      var parsed = new URL(value, window.location.origin);
      if (parsed.protocol === 'https:' && parsed.hostname === 'github.com') return parsed.href;
    } catch (e) { /* ignore */ }
    return '';
  }
  function releaseAssetLabel(suffix) {
    if (/\.tar\.gz$/.test(suffix)) return 'Download .tar.gz';
    if (/\.zip$/.test(suffix)) return 'Download .zip';
    if (/\.(deb|rpm)$/.test(suffix)) return 'Download package';
    return 'Download binary';
  }
  var releaseBindings = $all('[data-release-version], [data-release-version-number], [data-release-status], [data-release-date], [data-release-url], [data-release-doc], [data-release-asset], [data-release-filename], [data-release-raw-asset]');
  if (releaseBindings.length) {
    loadReleaseData()
      .then(function (releases) {
        var latest = latestStableRelease(releases);
        if (!latest) return;
        var version = latest.tag.replace(/^v/, '');
        var releaseUrl = releaseLinkUrl(latest.url) || 'https://github.com/dhananjaym182/RouteNest/releases/tag/' + encodeURIComponent(latest.tag);
        var date = releaseDateText(latest.date);

        $all('[data-release-version]').forEach(function (el) { el.textContent = latest.tag; });
        $all('[data-release-version-number]').forEach(function (el) { el.textContent = version; });
        $all('[data-release-status]').forEach(function (el) { el.textContent = latest.prerelease ? 'Prerelease' : 'Stable'; });
        if (date) $all('[data-release-date]').forEach(function (el) { el.textContent = date; });
        $all('[data-release-url]').forEach(function (el) { el.href = releaseUrl; });
        $all('[data-release-doc]').forEach(function (el) {
          var file = el.getAttribute('data-release-doc');
          if (!file) return;
          var parts = file.split('#');
          var encodedPath = parts[0].split('/').map(encodeURIComponent).join('/');
          el.href = 'https://github.com/dhananjaym182/RouteNest/blob/' + encodeURIComponent(latest.tag) + '/' + encodedPath +
            (parts[1] ? '#' + parts[1] : '');
        });
        $all('[data-release-filename]').forEach(function (el) {
          var suffix = el.getAttribute('data-release-filename');
          if (suffix) el.textContent = 'routenest_' + version + '_' + suffix;
        });

        var assets = Array.isArray(latest.assets) ? latest.assets : [];
        function downloadUrl(name) {
          return 'https://github.com/dhananjaym182/RouteNest/releases/download/' +
            encodeURIComponent(latest.tag) + '/' + encodeURIComponent(name);
        }
        $all('[data-release-asset]').forEach(function (slot) {
          var suffix = slot.getAttribute('data-release-asset') || '';
          if (!suffix) return;
          var name = 'routenest_' + version + '_' + suffix;
          var available = assets.indexOf(name) !== -1;
          slot.classList.toggle('is-missing', !available);
          var status = slot.querySelector('[data-asset-status]');
          var link = slot.querySelector('[data-asset-link]');
          if (available) {
            if (status) {
              status.textContent = 'Published';
              status.className = 'status-note live';
            }
            if (link) {
              link.href = downloadUrl(name);
              link.textContent = releaseAssetLabel(suffix);
              link.target = '_blank';
              link.rel = 'noopener noreferrer';
            }
          } else {
            if (status) {
              status.textContent = 'Not in ' + latest.tag;
              status.className = 'status-note planned';
            }
            if (link) {
              link.href = releaseUrl;
              link.textContent = 'View release';
              link.target = '_blank';
              link.rel = 'noopener noreferrer';
            }
          }
        });
        $all('[data-release-raw-asset]').forEach(function (el) {
          var name = el.getAttribute('data-release-raw-asset');
          if (!name) return;
          var available = assets.indexOf(name) !== -1;
          el.classList.toggle('is-missing', !available);
          if (available) {
            el.href = downloadUrl(name);
            el.target = '_blank';
            el.rel = 'noopener noreferrer';
          } else {
            el.href = releaseUrl;
            el.textContent = 'Open release page';
            el.target = '_blank';
            el.rel = 'noopener noreferrer';
          }
        });
      })
      .catch(function () { /* keep the static release links and asset names */ });
  }

  /* ---------- Installation selector ---------- */
  var installRoot = $('[data-install]');
  if (installRoot) {
    var installTabs = $all('[data-install-tab]', installRoot);
    var installPanels = $all('[data-install-panel]', installRoot);

    function activateInstallTab(id, moveFocus) {
      installTabs.forEach(function (tab) {
        var active = tab.getAttribute('data-install-tab') === id;
        tab.setAttribute('aria-selected', active ? 'true' : 'false');
        tab.tabIndex = active ? 0 : -1;
        tab.classList.toggle('is-active', active);
        if (active && moveFocus) tab.focus();
      });
      installPanels.forEach(function (panel) {
        panel.hidden = panel.getAttribute('data-install-panel') !== id;
      });
    }

    installTabs.forEach(function (tab, index) {
      tab.addEventListener('click', function () {
        activateInstallTab(tab.getAttribute('data-install-tab'), false);
      });
      tab.addEventListener('keydown', function (event) {
        var next = null;
        if (event.key === 'ArrowRight' || event.key === 'ArrowDown') next = (index + 1) % installTabs.length;
        else if (event.key === 'ArrowLeft' || event.key === 'ArrowUp') next = (index - 1 + installTabs.length) % installTabs.length;
        else if (event.key === 'Home') next = 0;
        else if (event.key === 'End') next = installTabs.length - 1;
        if (next !== null) {
          event.preventDefault();
          activateInstallTab(installTabs[next].getAttribute('data-install-tab'), true);
        }
      });
    });

    if (installTabs.length) activateInstallTab(installTabs[0].getAttribute('data-install-tab'), false);

    loadReleaseData().then(function () {
      installPanels.forEach(function (panel) {
        if (panel.hasAttribute('data-install-source')) return;
        var options = $all('[data-install-option]', panel);
        if (!options.length) return;
        var visible = options.filter(function (option) {
          return !option.classList.contains('is-missing') && !option.hidden;
        });
        var empty = $('[data-install-empty]', panel);
        if (empty) empty.hidden = visible.length > 0;
      });
    }).catch(function () { /* keep the static release fallback */ });
  }

  /* ---------- Curated development updates ---------- */
  var devHost = $('#dev-updates');
  if (devHost) {
    fetch(BASE + 'assets/data/updates.json', { cache: 'no-store' })
      .then(function (res) { if (!res.ok) throw new Error('unavailable'); return res.json(); })
      .then(function (data) {
        var entries = (data && Array.isArray(data.entries) ? data.entries : [])
          .filter(function (e) { return e && typeof e === 'object'; })
          .sort(function (a, b) { return new Date(b.date || 0) - new Date(a.date || 0); });
        devHost.textContent = '';
        if (!entries.length) {
          var empty = document.createElement('p');
          empty.className = 'muted small';
          empty.textContent = 'No development notes have been published yet.';
          devHost.appendChild(empty);
          return;
        }
        entries.forEach(function (entry) {
          var item = document.createElement('article');
          item.className = 'dev-update';
          var date = document.createElement('span');
          date.className = 'dev-date';
          var d = new Date(entry.date || '');
          date.textContent = isNaN(d.getTime()) ? text(entry.date) : d.toISOString().slice(0, 10);
          var title = document.createElement('h3');
          title.textContent = text(entry.title, 'Update');
          var body = document.createElement('p');
          body.textContent = text(entry.body);
          item.appendChild(date);
          item.appendChild(title);
          item.appendChild(body);
          devHost.appendChild(item);
        });
      })
      .catch(function () {
        devHost.textContent = '';
        var empty = document.createElement('p');
        empty.className = 'muted small';
        empty.textContent = 'Development notes are unavailable right now.';
        devHost.appendChild(empty);
      });
  }

  /* ---------- Footer year ---------- */
  $all('[data-year]').forEach(function (el) { el.textContent = String(new Date().getFullYear()); });
})();
