// Read-only provider performance table for the Health page. Every value comes
// from /provider-state providerPerformance, a bounded projection of the
// process-local quality ring. No sample is treated as proof of health.

const _healthPerformanceLabels = {
  none: '无数据',
  limited: '样本有限',
  sufficient: '样本足够',
  observed: '近期有样本',
  stale: '证据陈旧',
  unknown: '无样本',
  cooldown: '冷却中',
  budget: '预算阻止',
  failures: '近期失败',
  restricted: '受限',
  disabled: '已停用'
};

function globalHealthPerformanceList(response) {
  const data = response && response.data;
  if (!data || !Object.prototype.hasOwnProperty.call(data, 'providerPerformance') || data.providerPerformance == null) return [];
  const list = data.providerPerformance;
  if (!Array.isArray(list)) throw new Error(t('健康快照格式无效'));
  const numbers = ['totalSamples', 'successSamples', 'failureSamples', 'latencySamples', 'successRate', 'avgLatencyMs', 'p50LatencyMs', 'p95LatencyMs', 'windowMs', 'activeCooldowns', 'budgetBlocks'];
  const valid = list.every(item => item && typeof item === 'object' && !Array.isArray(item) &&
    typeof item.providerId === 'string' && item.providerId.trim().length > 0 &&
    numbers.every(key => typeof item[key] === 'number' && Number.isFinite(item[key])) &&
    typeof item.latencyEvidence === 'string' && typeof item.budgetBlocked === 'boolean' &&
    (item.lastSampleAt == null || typeof item.lastSampleAt === 'string') &&
    (item.lastFailureAt == null || typeof item.lastFailureAt === 'string'));
  if (!valid) throw new Error(t('健康快照格式无效'));
  return list;
}

function globalHealthPerformanceMap(data) {
  const out = {};
  (data.providerPerformance || []).forEach(item => { if (item && item.providerId) out[String(item.providerId)] = item; });
  return out;
}

function globalHealthPerformanceObservationSet(data, providerID) {
  const now = Date.now();
  return globalHealthObservations(data).filter(observation => {
    if (String(observation.scope.providerId || '') !== String(providerID)) return false;
    if (observation.kind === 'recovered' || observation.kind === 'quota_reset') return false;
    const deadline = globalHealthDeadline(observation);
    return deadline && deadline.getTime() > now;
  });
}

function healthPerformanceStatus(instance, item, observations) {
  if (!instance.enabled) return { label: _healthPerformanceLabels.disabled, tone: 'neutral', categories: [] };
  const categories = [...new Set(observations.map(observation => t(_globalObservations[observation.kind] || observation.kind || '未知')))];
  if (item && item.budgetBlocked) return { label: _healthPerformanceLabels.budget, tone: 'warning', categories };
  if ((item && item.activeCooldowns > 0) || observations.some(observation => observation.kind === 'rate_limited')) {
    return { label: _healthPerformanceLabels.cooldown, tone: 'warning', categories };
  }
  if (observations.some(observation => observation.kind === 'auth_expired' || observation.kind === 'model_gone' || observation.kind === 'quota_exhausted')) {
    return { label: _healthPerformanceLabels.restricted, tone: 'negative', categories };
  }
  if (item && item.totalSamples > 0 && item.successRate < 0.5) return { label: _healthPerformanceLabels.failures, tone: 'warning', categories };
  if (item && item.totalSamples > 0) return { label: _healthPerformanceLabels.observed, tone: 'positive', categories };
  if (item && globalTime(item.lastSampleAt)) return { label: _healthPerformanceLabels.stale, tone: 'neutral', categories };
  return { label: _healthPerformanceLabels.unknown, tone: 'neutral', categories };
}

function healthPerformanceLatency(value, item) {
  if (!item || !item.latencySamples) return '<span class="health-muted">' + esc(t('无数据')) + '</span>';
  return esc(String(Math.round(value))) + ' ms';
}

function healthPerformanceRate(item) {
  if (!item || !item.totalSamples) return '<span class="health-muted">' + esc(t('无数据')) + '</span>';
  const rate = Math.round(item.successRate * 1000) / 10;
  return '<strong>' + esc(String(rate)) + '%</strong><span class="health-sub">' + esc(item.successSamples + ' / ' + item.totalSamples + ' · ' + item.failureSamples + ' ' + t('失败数')) + '</span>';
}

function healthPerformanceEvidence(item) {
  if (!item || item.latencyEvidence === 'none' || !item.latencySamples) return globalBadge(_healthPerformanceLabels.none, 'unknown');
  if (item.latencyEvidence === 'limited') return globalBadge(_healthPerformanceLabels.limited, 'warning') + '<span class="health-sub">' + esc(item.latencySamples + ' ' + t('样本数')) + '</span>';
  return globalBadge(_healthPerformanceLabels.sufficient, 'positive') + '<span class="health-sub">' + esc(item.latencySamples + ' ' + t('样本数')) + '</span>';
}

function healthPerformanceActivity(item) {
  const at = item && globalTime(item.lastSampleAt);
  if (!at) return '<span class="health-muted">' + esc(t('无数据')) + '</span>';
  const failure = item.lastFailureAt ? globalTime(item.lastFailureAt) : null;
  return '<time datetime="' + escAttr(at.toISOString()) + '" title="' + escAttr(at.toLocaleString(LC())) + '">' + esc(globalDate(item.lastSampleAt)) + '</time>' +
    (failure ? '<span class="health-sub">' + esc(t('最近失败') + ' ' + globalDate(item.lastFailureAt)) + '</span>' : '');
}

function renderGlobalHealthPerformance(data) {
  const el = _('globalHealthPerformance');
  if (!el) return;
  const instances = (data.instances || []).filter(instance => instance && globalMatches(instance.id))
    .sort((left, right) => String(left.name || left.id).localeCompare(String(right.name || right.id), LC()));
  const performance = globalHealthPerformanceMap(data);
  const count = _('globalHealthPerformanceCount');
  if (count) count.textContent = instances.length + ' ' + t('个 Provider');
  if (!instances.length) {
    el.innerHTML = globalEmpty('暂无 Provider');
    return;
  }
  const headers = ['Provider', '成功率', '平均延迟', 'p50 延迟', 'p95 延迟', '延迟证据', '最近活动', '状态'];
  const rows = instances.map(instance => {
    const item = performance[String(instance.id)] || null;
    const observations = globalHealthPerformanceObservationSet(data, instance.id);
    const status = healthPerformanceStatus(instance, item, observations);
    const cell = (className, header, content) => '<td class="' + className + '" data-label="' + escAttr(t(header)) + '">' + content + '</td>';
    return '<tr data-performance-provider="' + escAttr(instance.id) + '">' +
      cell('health-performance-provider', 'Provider', '<strong>' + esc(instance.name || instance.id) + '</strong><code class="health-sub">' + esc(instance.id) + '</code>') +
      cell('health-performance-rate', '成功率', healthPerformanceRate(item)) +
      cell('health-performance-latency', '平均延迟', healthPerformanceLatency(item && item.avgLatencyMs, item)) +
      cell('health-performance-latency', 'p50 延迟', healthPerformanceLatency(item && item.p50LatencyMs, item)) +
      cell('health-performance-latency', 'p95 延迟', healthPerformanceLatency(item && item.p95LatencyMs, item)) +
      cell('health-performance-evidence', '延迟证据', healthPerformanceEvidence(item)) +
      cell('health-performance-activity', '最近活动', healthPerformanceActivity(item)) +
      cell('health-performance-status', '状态', globalBadge(status.label, status.tone) +
        (status.categories.length ? '<span class="health-sub">' + status.categories.map(esc).join(' · ') + '</span>' : '')) +
      '</tr>';
  }).join('');
  el.innerHTML = '<div class="health-performance-wrap" role="region" tabindex="0" aria-label="' + escAttr(t('Provider 响应与可靠性')) + '">' +
    '<table class="health-performance-table"><caption class="sr-only">' + esc(t('Provider 响应与可靠性')) + '</caption><thead><tr>' +
    headers.map(header => '<th scope="col">' + esc(t(header)) + '</th>').join('') +
    '</tr></thead><tbody>' + rows + '</tbody></table></div>';
}
