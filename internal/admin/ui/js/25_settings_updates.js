// ========== Settings page and application updates ==========
const RELEASES_PAGE_URL = 'https://github.com/dhananjaym182/RouteNest/releases';

function updateDateFormat(value) {
  if (!value) return '—';
  const date = new Date(value);
  if (Number.isNaN(date.getTime()) || date.getFullYear() < 2000) return String(value);
  const locale = typeof LC === 'function' ? LC() : undefined;
  return date.toLocaleString(locale, { hour12: false });
}

function applyVersionSnapshot(version) {
  if (!version) return;
  if (_('aboutVersion')) _('aboutVersion').textContent = t('版本 ') + version;
  if (_('updatesCurrentVersion')) _('updatesCurrentVersion').textContent = version;
}

function syncSettingsPage() {
  const cfg = typeof _lastAdminConfig !== 'undefined' && _lastAdminConfig ? _lastAdminConfig : null;
  const fallback = cfg
    ? (cfg.modelScope || (cfg.onlyFree ? 'free' : 'all'))
    : ((_('modelScopeSwitch') && _('modelScopeSwitch').value) || 'all');
  if (typeof applyModelScopeUI === 'function') applyModelScopeUI(fallback);
  if (typeof adminHasPermission === 'function' && !adminHasPermission('provider.write')) return;
  if (typeof loadConfig === 'function') loadConfig({ preserveEdits: true });
}

function setUpdatesBadge(label, tone) {
  const badge = _('updatesStatusBadge');
  if (!badge) return;
  badge.className = 'system-badge ' + (tone || 'neutral');
  badge.textContent = label;
}

function renderUpdatesRelease(v) {
  const releaseURL = typeof externalHttpURL === 'function' ? externalHttpURL(v.releaseURL) : '';
  const targetURL = releaseURL || RELEASES_PAGE_URL;
  const link = _('updatesLatestReleaseLink');
  if (link) {
    link.href = targetURL;
    link.textContent = t(releaseURL ? '打开最新发布页面' : '官方发布页面');
    link.onclick = function (event) { return openExternalLink(event, targetURL); };
  }
  const summary = _('updatesReleaseSummary');
  if (summary) {
    summary.textContent = '';
    const latest = String(v.latest || '').trim();
    const name = String(v.releaseName || '').trim();
    const published = v.publishedAt ? updateDateFormat(v.publishedAt) : '';
    if (!latest && !name && !published) {
      summary.textContent = t('尚未获取发布信息。');
    } else {
      const heading = document.createElement('div');
      heading.className = 'updates-release-title';
      heading.textContent = name || latest || t('最新稳定版');
      summary.appendChild(heading);
      const meta = document.createElement('div');
      meta.className = 'updates-release-meta';
      meta.textContent = [latest, published].filter(Boolean).join(' · ');
      summary.appendChild(meta);
      if (!v.releaseNotes) {
        const empty = document.createElement('div');
        empty.className = 'field-hint';
        empty.textContent = t('本次发布未提供说明。');
        summary.appendChild(empty);
      }
    }
  }
  const notesDetails = _('updatesReleaseNotesDetails');
  const notes = _('updatesReleaseNotes');
  if (notesDetails && notes) {
    if (v.releaseNotes) {
      notes.textContent = String(v.releaseNotes);
      notesDetails.hidden = false;
    } else {
      notes.textContent = '';
      notesDetails.hidden = true;
    }
  }
}

async function checkForUpdate(force, btn) {
  const result = _('updatesResult');
  const original = btn ? btn.innerHTML : '';
  if (btn) {
    btn.disabled = true;
    btn.setAttribute('aria-busy', 'true');
  }
  setUpdatesBadge(t('检查中...'), 'neutral');
  if (result) {
    result.textContent = t('检查中...');
    result.className = 'updates-result';
  }
  try {
    const d = await api('GET', '/version-check' + (force ? '?force=1' : ''));
    const v = d.data || {};
    const current = String(v.current || '—');
    if (_('updatesCurrentVersion')) _('updatesCurrentVersion').textContent = current;
    if (_('updatesLatestVersion')) _('updatesLatestVersion').textContent = v.latest || '—';
    if (_('updatesPublishedAt')) _('updatesPublishedAt').textContent = v.publishedAt ? updateDateFormat(v.publishedAt) : '—';
    if (_('updatesCheckedAt')) _('updatesCheckedAt').textContent = v.checkedAt ? updateDateFormat(Number(v.checkedAt)) : '—';
    let badgeLabel;
    let tone;
    let detail;
    if (v.error && !v.latest) {
      badgeLabel = t('检查失败');
      tone = 'negative';
      detail = t('检查失败') + ': ' + tx(v.error);
    } else if (v.updateAvailable) {
      badgeLabel = t('发现新版本 ') + v.latest;
      tone = 'warning';
      detail = t('发现新版本 ') + v.latest + '（' + t('当前 ') + current + '）';
    } else if (!/^v?\d/.test(v.current || '')) {
      badgeLabel = t('开发版本');
      tone = 'neutral';
      detail = t('开发版本') + (v.latest ? ' · ' + t('最新 ') + v.latest : '');
    } else {
      badgeLabel = t('已是最新版本');
      tone = 'positive';
      detail = t('已是最新版本') + ' · ' + current;
    }
    if (v.error && v.latest) detail += ' · ' + t('检查失败') + ': ' + tx(v.error);
    setUpdatesBadge(badgeLabel, tone);
    if (result) {
      result.textContent = detail;
      result.className = 'updates-result is-' + tone;
    }
    renderUpdatesRelease(v);
    _verCheckDone = true;
  } catch (e) {
    setUpdatesBadge(t('检查失败'), 'negative');
    if (result) {
      result.textContent = t('检查失败') + ': ' + (e && e.message ? e.message : String(e));
      result.className = 'updates-result is-negative';
    }
  } finally {
    if (btn) {
      btn.disabled = false;
      btn.removeAttribute('aria-busy');
    }
  }
}
