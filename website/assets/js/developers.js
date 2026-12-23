/* RouteNest developer reference — local provider directory and routing samples.
   Reads only same-origin static JSON. Makes no provider or third-party request. */
(function () {
  'use strict';

  var BASE = '/RouteNest/';

  function $(sel, ctx) { return (ctx || document).querySelector(sel); }
  function $all(sel, ctx) { return Array.prototype.slice.call((ctx || document).querySelectorAll(sel)); }
  function el(tag, className, textValue) {
    var node = document.createElement(tag);
    if (className) node.className = className;
    if (typeof textValue === 'string') node.textContent = textValue;
    return node;
  }

  /* ---------- Provider directory ---------- */
  var grid = $('#provider-grid');
  if (grid) {
    var search = $('[data-provider-search]');
    var filters = $all('[data-provider-filter]');
    var count = $('[data-provider-count]');
    var empty = $('[data-provider-empty]');
    var allProviders = [];
    var activeFilter = 'all';

    var capabilityLabels = {
      contextCompaction: 'Context compaction',
      credentialRotation: 'Credential rotation',
      egressPool: 'Egress pool',
      freeModelDetection: 'Free-model detection',
      modelDiscovery: 'Model discovery',
      proactiveQuota: 'Proactive quota',
      quotaResetDetection: 'Quota reset detection',
      reactiveQuota: 'Reactive quota',
      removedModelDetection: 'Removed-model detection'
    };

    function definitionUrl(file) {
      return 'https://github.com/dhananjaym182/RouteNest/blob/main/' +
        String(file).split('/').map(encodeURIComponent).join('/');
    }

    function modelsLabel(provider) {
      if (provider.modelSource === 'endpoint') return 'Catalogue endpoint declared; fetched only after you configure the provider.';
      if (provider.modelSource === 'seed') return provider.modelIds.length + ' bundled seed ID' + (provider.modelIds.length === 1 ? '' : 's') + '; not a live catalogue.';
      return 'Not bundled; discover or add models in the console.';
    }

    function addMeta(dl, label, value, isCode, muted) {
      var row = el('div', '');
      row.appendChild(el('dt', '', label));
      var dd = el('dd', muted ? 'provider-unknown' : '');
      if (isCode) {
        dd.appendChild(el('code', '', value));
      } else {
        dd.textContent = value;
      }
      row.appendChild(dd);
      dl.appendChild(row);
    }

    function buildCard(provider) {
      var card = el('article', 'provider-card');
      card.id = 'provider-' + provider.id;

      var head = el('div', 'provider-card-head');
      var mark = el('span', 'provider-mark', (provider.name || provider.id).trim().charAt(0));
      mark.setAttribute('aria-hidden', 'true');
      head.appendChild(mark);
      var title = el('div', '');
      title.appendChild(el('h3', '', provider.name));
      title.appendChild(el('p', 'provider-id', provider.id));
      head.appendChild(title);
      card.appendChild(head);

      var badges = el('div', 'provider-badges');
      badges.appendChild(el('span', 'tag ' + (provider.runtime ? 'accent' : ''), provider.runtime ? 'Runtime integration' : 'Preset template'));
      if (provider.featured) {
        var featured = el('span', 'tag accent', 'Featured');
        featured.title = 'Pinned provider.';
        badges.appendChild(featured);
      }
      if (provider.freeTier) {
        var free = el('span', 'tag warning', 'Free-tier hint');
        free.title = 'Provider-level display hint, not a cost guarantee.';
        badges.appendChild(free);
      }
      if (provider.loginFlow) badges.appendChild(el('span', 'tag', 'Login flow'));
      if (provider.kind === 'local') badges.appendChild(el('span', 'tag', 'Local'));
      card.appendChild(badges);

      var meta = el('dl', 'provider-meta');
      addMeta(meta, 'Protocol', provider.protocolLabel);
      addMeta(meta, 'Base URL', provider.baseURL, true);
      addMeta(meta, 'Authentication', provider.auth);
      addMeta(meta, 'Models', modelsLabel(provider), false, provider.modelSource === 'none');
      card.appendChild(meta);
      card.appendChild(el('p', 'provider-unknown-note', 'Pricing, quotas and modalities: unknown.'));

      if (provider.modelSource === 'seed' && provider.modelIds.length) {
        var modelDetails = el('details', 'provider-models');
        modelDetails.appendChild(el('summary', '', 'Bundled seed IDs (' + provider.modelIds.length + ')'));
        var modelList = el('ul', '');
        provider.modelIds.forEach(function (id) {
          var item = el('li', '');
          item.appendChild(el('code', '', id));
          modelList.appendChild(item);
        });
        modelDetails.appendChild(modelList);
        card.appendChild(modelDetails);
      }

      var caps = el('div', 'provider-caps');
      if (provider.capabilitiesDeclared) {
        caps.appendChild(el('span', 'mono-label', 'Declared capabilities'));
        var chips = el('div', 'chips');
        var unsupported = [];
        Object.keys(provider.capabilities).forEach(function (key) {
          var label = capabilityLabels[key] || key;
          if (provider.capabilities[key] === 'supported') {
            chips.appendChild(el('span', 'tag success', label));
          } else if (provider.capabilities[key] === 'unsupported') {
            unsupported.push(label);
          }
        });
        caps.appendChild(chips);
        if (unsupported.length) {
          caps.appendChild(el('p', 'provider-caps-none', 'Declared unsupported: ' + unsupported.join(', ') + '.'));
        }
      } else {
        caps.appendChild(el('p', 'provider-caps-none', 'No capability metadata is declared for this preset.'));
      }
      card.appendChild(caps);

      var source = el('a', 'provider-def', 'Registry definition');
      source.href = definitionUrl(provider.definitionPath);
      source.target = '_blank';
      source.rel = 'noopener noreferrer';
      card.appendChild(source);
      return card;
    }

    function matches(provider) {
      var query = search ? search.value.trim().toLowerCase() : '';
      if (query) {
        var haystack = [provider.name, provider.id, provider.baseURL, provider.protocolLabel, provider.auth, provider.kind].join(' ').toLowerCase();
        if (haystack.indexOf(query) === -1) return false;
      }
      if (activeFilter === 'runtime') return provider.runtime;
      if (activeFilter === 'free') return provider.freeTier;
      if (activeFilter === 'login') return provider.loginFlow;
      if (activeFilter === 'local') return provider.kind === 'local';
      if (activeFilter === 'catalogue') return provider.modelSource !== 'none';
      return true;
    }

    function render() {
      var selected = allProviders.filter(matches);
      grid.textContent = '';
      selected.forEach(function (provider) { grid.appendChild(buildCard(provider)); });
      var total = allProviders.length;
      if (count) {
        count.textContent = selected.length === total
          ? 'Showing all ' + total + ' provider definitions.'
          : 'Showing ' + selected.length + ' of ' + total + ' provider definitions.';
      }
      if (empty) empty.hidden = selected.length !== 0;
      grid.setAttribute('aria-busy', 'false');
    }

    function showUnavailable() {
      grid.textContent = '';
      grid.setAttribute('aria-busy', 'false');
      if (count) {
        count.textContent = 'The provider directory could not be loaded.';
        count.classList.add('catalog-error');
      }
      if (empty) {
        empty.hidden = false;
        empty.textContent = 'The local provider directory is unavailable. Read provider coverage on GitHub for the registry summary and caveats.';
        var link = el('a', '', 'Provider coverage');
        link.href = 'https://github.com/dhananjaym182/RouteNest/blob/main/README.md#provider-coverage';
        link.target = '_blank';
        link.rel = 'noopener noreferrer';
        empty.appendChild(document.createTextNode(' '));
        empty.appendChild(link);
      }
    }

    filters.forEach(function (button) {
      button.addEventListener('click', function () {
        activeFilter = button.getAttribute('data-provider-filter') || 'all';
        filters.forEach(function (other) {
          var active = other === button;
          other.classList.toggle('is-active', active);
          other.setAttribute('aria-pressed', active ? 'true' : 'false');
        });
        render();
      });
    });
    if (search) {
      search.addEventListener('input', render);
    }

    fetch(BASE + 'assets/data/providers.json', { cache: 'no-store' })
      .then(function (res) {
        if (!res.ok) throw new Error('unavailable');
        return res.json();
      })
      .then(function (data) {
        allProviders = (data && Array.isArray(data.providers) ? data.providers : [])
          .filter(function (provider) { return provider && typeof provider.id === 'string' && typeof provider.name === 'string'; });
        if (data && data.stats) {
          $all('[data-provider-stat]').forEach(function (node) {
            var key = node.getAttribute('data-provider-stat');
            if (typeof data.stats[key] === 'number') node.textContent = String(data.stats[key]);
          });
        }
        render();
      })
      .catch(showUnavailable);
  }

  /* ---------- Routing illustration ---------- */
  var simOutput = $('#sim-output');
  if (simOutput) {
    var simButtons = $all('[data-sim-scenario]');
    var scenarios = {
      free: {
        label: 'Free route ready',
        summary: 'A sample free-first candidate is active and not cooling, so the request is served there without a fallback attempt.',
        steps: [
          { tone: 'ok', title: 'Resolve model', detail: 'example-model resolves to the sample combo.' },
          { tone: 'ok', title: 'Build candidate order', detail: 'Free-first candidate A is followed by the configured fallback.' },
          { tone: 'ok', title: 'Select candidate', detail: 'Candidate A is active, enabled, not cooling and allowed by policy.' }
        ],
        outcome: { tone: 'success', text: 'HTTP 200 from the free route; no fallback is used.' }
      },
      limited: {
        label: 'Free route limited',
        summary: 'The free-first candidate returns 429. The sample policy records a cooldown and moves to the configured fallback entry.',
        steps: [
          { tone: 'ok', title: 'Resolve model', detail: 'example-model resolves to the sample combo.' },
          { tone: 'ok', title: 'Select free-first candidate', detail: 'Candidate A is eligible at the start of the attempt.' },
          { tone: 'skip', title: 'Receive 429', detail: 'Candidate A reports rate limiting; a cooldown is applied for the sample model.' },
          { tone: 'ok', title: 'Try the next entry', detail: 'The configured fallback entry is allowed and eligible.' }
        ],
        outcome: { tone: 'warning', text: 'HTTP 200 from the fallback; the first attempt and cooldown are recorded.' }
      },
      cooldown: {
        label: 'Account cooldown',
        summary: 'One account in the sample pool is cooling down. It is skipped instead of being tried, and the next account is selected.',
        steps: [
          { tone: 'ok', title: 'Resolve pooled model', detail: 'example-model resolves to a sample account pool.' },
          { tone: 'skip', title: 'Skip account 1', detail: 'Account 1 is in cooldown and is excluded from the candidate list.' },
          { tone: 'ok', title: 'Select account 2', detail: 'Account 2 is active and not cooling for this model.' }
        ],
        outcome: { tone: 'success', text: 'HTTP 200 from account 2; the excluded account remains visible in the attempt trace.' }
      },
      exhausted: {
        label: 'No eligible candidate',
        summary: 'No sample candidate is eligible after cooldowns and policy filtering. The request fails instead of bypassing the configured policy.',
        steps: [
          { tone: 'ok', title: 'Resolve model', detail: 'example-model resolves to the sample combo.' },
          { tone: 'skip', title: 'Free-first candidate', detail: 'Candidate A is unavailable for this sample request.' },
          { tone: 'skip', title: 'Fallback entries', detail: 'The remaining sample entries are cooling or disabled.' },
          { tone: 'fail', title: 'No eligible upstream', detail: 'The gateway stops and records the failure.' }
        ],
        outcome: { tone: 'fail', text: 'HTTP 503 with no eligible upstream; no provider is invented or tried outside policy.' }
      }
    };

    function renderScenario(id) {
      var scenario = scenarios[id] || scenarios.free;
      simButtons.forEach(function (button) {
        var active = button.getAttribute('data-sim-scenario') === id;
        button.classList.toggle('is-active', active);
        button.setAttribute('aria-pressed', active ? 'true' : 'false');
      });
      simOutput.textContent = '';

      var summary = el('p', 'sim-summary');
      summary.appendChild(el('strong', '', scenario.label + '.'));
      summary.appendChild(document.createTextNode(' ' + scenario.summary));
      simOutput.appendChild(summary);

      var list = el('ol', 'sim-steps');
      scenario.steps.forEach(function (step) {
        var item = el('li', 'sim-step ' + step.tone);
        item.appendChild(el('span', 'sim-dot'));
        var body = el('div', '');
        body.appendChild(el('b', '', step.title));
        body.appendChild(el('span', '', step.detail));
        item.appendChild(body);
        list.appendChild(item);
      });
      simOutput.appendChild(list);

      var outcome = el('p', 'sim-outcome ' + scenario.outcome.tone);
      outcome.appendChild(el('strong', '', 'Result:'));
      outcome.appendChild(document.createTextNode(' ' + scenario.outcome.text));
      simOutput.appendChild(outcome);
    }

    simButtons.forEach(function (button) {
      button.addEventListener('click', function () {
        renderScenario(button.getAttribute('data-sim-scenario'));
      });
    });
    renderScenario('free');
  }

  /* ---------- Troubleshooting filter ---------- */
  var troubleGrid = $('[data-trouble-grid]');
  if (troubleGrid) {
    var troubleCards = $all('.trouble-card', troubleGrid);
    var troubleSearch = $('[data-trouble-search]');
    var troubleFilters = $all('[data-trouble-filter]');
    var troubleCount = $('[data-trouble-count]');
    var troubleEmpty = $('[data-trouble-empty]');
    var troubleFilter = 'all';
    troubleCards.forEach(function (card) {
      card._searchText = card.textContent.toLowerCase();
    });

    function renderTrouble() {
      var query = troubleSearch ? troubleSearch.value.trim().toLowerCase() : '';
      var shown = 0;
      troubleCards.forEach(function (card) {
        var matchFilter = troubleFilter === 'all' || card.getAttribute('data-trouble-cat') === troubleFilter;
        var matchQuery = !query || card._searchText.indexOf(query) !== -1;
        var visible = matchFilter && matchQuery;
        card.hidden = !visible;
        if (visible) shown += 1;
      });
      if (troubleCount) {
        troubleCount.textContent = shown === troubleCards.length
          ? 'Showing all ' + troubleCards.length + ' checks.'
          : 'Showing ' + shown + ' of ' + troubleCards.length + ' checks.';
      }
      if (troubleEmpty) troubleEmpty.hidden = shown !== 0;
    }

    troubleFilters.forEach(function (button) {
      button.addEventListener('click', function () {
        troubleFilter = button.getAttribute('data-trouble-filter') || 'all';
        troubleFilters.forEach(function (other) {
          var active = other === button;
          other.classList.toggle('is-active', active);
          other.setAttribute('aria-pressed', active ? 'true' : 'false');
        });
        renderTrouble();
      });
    });
    if (troubleSearch) troubleSearch.addEventListener('input', renderTrouble);
    renderTrouble();
  }
})();
