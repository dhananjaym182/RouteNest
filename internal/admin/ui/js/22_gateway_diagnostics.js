// Server-backed gateway diagnostics for the Health page.
// Every status, severity, evidence value and limitation comes from
// GET /admin/api/diagnostics. This file only renders and filters the response.

let _gatewayDiagnosticsData = null;
let _gatewayDiagnosticsError = '';
let _gatewayDiagnosticsLoading = false;
let _gatewayDiagnosticsGeneration = 0;
let _gatewayDiagnosticsSeverity = '';
let _gatewayDiagnosticsMobileFilterApplied = false;
let _gatewayDiagnosticsStarted = false;

const _gatewayDiagnosticSeverities = ['critical', 'warning', 'unknown', 'information', 'healthy'];

const _gatewayDiagnosticSeverityLabels = {
  critical: '严重',
  warning: '警告',
  unknown: '未知',
  information: '信息',
  healthy: '健康'
};

const _gatewayDiagnosticComponentLabels = {
  gateway: '网关',
  client_auth: '客户端认证',
  providers: 'Provider',
  models: '模型',
  credentials: '凭据',
  routing: '路由',
  request_logs: '请求日志'
};

const _gatewayDiagnosticEvidenceLabels = {
  confirmed: '已确认',
  observed: '已观察到',
  stale: '证据陈旧',
  unknown: '未知'
};

const _gatewayDiagnosticLimitations = {
  read_only: '只读诊断，不修改任何状态',
  no_upstream_probe: '未探测上游，未发起推理请求',
  not_a_guarantee: '诊断不代表下一次请求一定会成功',
  conditions_may_change: '冷却、配额和上游状态可能随时变化',
  routing_model_not_selected: '未选择模型，未执行模型级路由检查',
  credentials_restricted: '凭据证据受权限限制',
  availability_evidence_missing: '没有活动观察记录，不能据此确认健康',
  request_log_evidence_empty: '没有请求日志样本',
  request_log_sample_bounded: '请求日志只分析了有界样本',
  routing_preview_unavailable: '模型级路由预览不可用',
  diagnostics_bounded: '诊断输出已按上限截断'
};

const _gatewayDiagnosticEvidenceKeyLabels = {
  backend: '状态后端',
  ready: '就绪',
  degraded: '降级',
  stale: '陈旧',
  enforcement: '执行策略',
  reason: '原因',
  configured: '已配置',
  enabled: '已启用',
  disabled: '已禁用',
  providerDisabled: 'Provider 已禁用',
  delisted: '已下架',
  inactive: '非活动',
  active: '可用',
  count: '数量',
  providers: 'Provider',
  models: '模型',
  earliest: '最早截止',
  statuses: '状态',
  sampleSize: '样本数',
  failures: '失败数',
  cancelled: '已取消',
  consecutiveFailures: '连续失败',
  latestAt: '最近请求时间',
  lastFailureAt: '最近失败时间',
  latestStatus: '最近状态码',
  latestOutcome: '最近结果',
  model: '模型',
  requested: '请求模型',
  clientModel: '客户端解析模型',
  mode: '路由模式',
  candidates: '候选数',
  excluded: '排除数',
  observations: '观察数',
  budgetBlocked: '预算阻止数',
  selectedProvider: '首个候选 Provider',
  selectedProviderName: 'Provider 名称',
  selectedModel: '候选模型',
  selectedAccess: '访问类别',
  dispatchMode: '分发模式',
  strategy: '策略',
  onlyFree: '仅免费',
  until: '截止',
  provider: 'Provider',
  omitted: '省略数量',
  reasons: '排除原因',
  successSamples: '成功样本',
  failureSamples: '失败样本',
  latencySamples: '延迟样本',
  rule: '判定规则',
  window: '统计窗口',
  minimumSamples: '最少样本',
  measurementWindow: '测量窗口',
  comparison: '比较规则',
  medianP95Ms: '中位 p95 (ms)',
  thresholdP95Ms: '阈值 p95 (ms)',
  comparableCount: '可比 Provider 数',
  verified: '已验证',
  declared: '已声明',
  manual: '手动设置',
  unknown: '未知',
  unverified: '未验证'
};

// The API returns stable English fallback text. Chinese mode uses the stable
// diagnostic code rather than matching server prose.
const _gatewayDiagnosticZh = {
  gateway_runtime_not_ready: { title: '路由状态未就绪', message: '服务器当前无法读取用于执行冷却、预算和回退的持久路由状态。路由可能故障时拒绝派发，或依赖不完整状态。', action: '检查运行状态后端及其存储，然后重试诊断。' },
  gateway_runtime_stale: { title: '路由状态证据已陈旧', message: '路由状态后端可读取，但最近一次成功读取已超过配置的新鲜度窗口。可用性和预算证据可能不代表当前情况。', action: '检查和刷新运行状态后端后再做路由调整。' },
  gateway_runtime_degraded: { title: '路由状态已降级', message: '运行状态后端报告持久性或执行能力降级。网关仍可路由，但近期状态可能不完整。', action: '检查运行状态后端及其存储。' },
  gateway_runtime_best_effort: { title: '路由执行采用尽力记账', message: '当前运行状态策略以尽力方式记录状态，无法保证跨重启或副本的持久执行。', action: '如需持久执行，请检查运行状态部署策略。' },
  gateway_runtime_ready: { title: '路由状态就绪', message: '持久路由状态可读取，当前执行策略运行正常。' },
  client_auth_storage_unavailable: { title: '客户端认证存储不可用', message: '保存客户端 API 密钥的账号池存储无法读取。推理端点会故障时拒绝请求，而不是悄悄接受匿名请求。', action: '恢复或修复账号池存储，然后重启 RouteNest。' },
  client_auth_open: { title: '客户端认证有意保持开放', message: '未配置客户端 API 密钥。推理端点当前接受不带客户端密钥的请求。这是既有兼容行为，不是存储故障。', action: '如非有意匿名访问，请创建客户端 API 密钥。' },
  client_auth_configured: { title: '客户端认证已配置', message: '至少配置了一个客户端 API 密钥。推理端点要求有效客户端密钥。' },
  providers_data_unavailable: { title: 'Provider 配置不可用', message: '无法读取 Provider 实例投影，因此无法评估 Provider 就绪状态和资格。', action: '检查服务器日志和 Provider 配置后重试。' },
  providers_none_configured: { title: '未配置任何 Provider', message: '不存在 Provider 实例，RouteNest 没有可路由的上游。', action: '连接 Provider，配置凭据并导入至少一个模型。' },
  providers_none_enabled: { title: '没有启用的 Provider', message: '存在 Provider 实例，但全部已禁用，因此无法选择推理路由。', action: '至少启用一个具有可用模型的 Provider。' },
  providers_ready: { title: 'Provider 已配置', message: '至少有一个 Provider 实例已启用。' },
  offerings_data_unavailable: { title: '模型授权不可用', message: '无法读取按 Provider 划分的模型授权投影，因此无法评估模型资格。', action: '检查服务器日志和模型存储后重试。' },
  offerings_none_configured: { title: '未配置模型授权', message: '不存在按 Provider 划分的模型授权，因此无法选择推理路由。', action: '为已启用的 Provider 导入或添加模型。' },
  offerings_none_active: { title: '没有可用模型授权', message: '存在模型授权，但全部已禁用、下架、非活动或属于已禁用的 Provider。', action: '启用 Provider 或模型，或恢复上游仍提供的授权。' },
  offerings_ready: { title: '模型授权可用', message: '至少有一个按 Provider 划分的模型授权当前可用于路由。' },
  offerings_restricted: { title: '部分模型授权受限', message: '部分授权因禁用、下架、非活动或所属 Provider 已禁用而无法路由。', action: '如果这些授权应可路由，请检查模型和 Provider 状态。' },
  credentials_restricted: { title: '凭据证据受限制', message: '当前管理员没有凭据管理权限，因此凭据状态被隐藏。Provider 和路由检查仍使用服务端凭据，不会暴露它们。', action: '如怀疑凭据问题，请让具有凭据权限的管理员检查。' },
  credentials_data_unavailable: { title: '凭据证据不可用', message: '无法读取脱敏凭据注册表，因此无法评估凭据缺失、过期或冷却。', action: '检查服务器日志和凭据存储后重试。' },
  credentials_none_configured: { title: '未配置凭据', message: '可见凭据注册表为空。需要凭据的 Provider 或路由将不可用；公共或无需认证的端点仍可能工作。', action: '为需要认证的 Provider 连接凭据。' },
  credentials_missing_secret: { title: '凭据材料缺失', message: '部分已配置凭据不再包含 Provider 所需的秘密材料，这些路由在修复或重新连接前无法认证。', action: '重新连接或替换受影响的凭据。' },
  credentials_expired: { title: '凭据已过期', message: '部分凭据已过期且无法自行刷新。仅绑定这些凭据的路由无法认证。', action: '重新认证受影响的凭据。' },
  credentials_inactive: { title: '凭据需要处理', message: '部分凭据已禁用或需要重新认证。', action: '检查并修复受影响的凭据。' },
  credentials_cooling: { title: '凭据正在冷却', message: '部分凭据在上游限流或配额响应后暂时冷却。', action: '等待冷却结束，或在 Provider 健康页检查受影响 Provider。' },
  credentials_healthy: { title: '凭据证据健康', message: '可见凭据注册表未报告缺失秘密、过期凭据或活动凭据冷却。' },
  routing_dispatch_shadow: { title: '分发模式仅影子运行', message: 'RouteNest 会生成统一计划用于比较，但实时请求仍使用旧选择路径。此处显示的候选可能不是下一个请求实际使用的 Provider。', action: '在真实流量上验证计划后再切换到执行模式。' },
  routing_dispatch_legacy: { title: '分发模式为旧版', message: '实时请求使用旧选择路径。统一计划结果解释配置，但不控制下一个请求。', action: '如统一计划应控制投递，请验证并切换到执行模式。' },
  routing_only_free_enabled: { title: '已启用仅免费路由', message: '访问类别未验证为免费的路线会被排除。', action: '如付费路线应可用，请检查模型访问类别或 Provider 的仅免费策略。' },
  routing_session_affinity_limited: { title: '会话粘性未应用于预览', message: '已配置会话粘性，但配置预览和诊断不会应用某个会话的粘性绑定。真实流量可能为已有会话选择不同 Provider。', action: '使用请求日志或真实流量确认会话粘性。' },
  routing_credential_cooldown: { title: '凭据冷却中', message: '一个或多个凭据在上游限流或可用性响应后暂时被排除。凭据身份不会包含在诊断中。', action: '等待冷却结束，或使用有权限的账号检查凭据状态。' },
  routing_model_cooldown: { title: '模型冷却中', message: '一个或多个按 Provider 划分的模型在上游限流或可用性响应后暂时被排除。', action: '等待冷却结束或检查模型的 Provider。' },
  routing_provider_cooldown: { title: 'Provider 冷却中', message: '一个或多个 Provider 在上游限流或可用性响应后暂时被排除。', action: '等待冷却结束、检查 Provider 健康，或选择其他 Provider。' },
  routing_upstream_quota_exhausted: { title: '记录到上游配额耗尽', message: '上游配额或额度证据当前正在抑制一条或多条路由。这不同于 RouteNest 配置的 token 预算。', action: '检查用量与配额，并等待报告的重置证据。' },
  routing_auth_expired: { title: '上游认证已过期', message: '一条或多条路由因上游报告认证过期而被抑制。', action: '重新认证受影响的凭据后重试。' },
  routing_model_gone: { title: '上游模型被报告不存在', message: '一条或多条按 Provider 划分的模型路由因上游报告模型不可用而被抑制。', action: '刷新 Provider 模型或移除受影响授权。' },
  routing_transient_failures: { title: '记录到瞬时上游故障', message: '一条或多条路由有近期瞬时故障证据。网关按正常路由策略重试。', action: '如故障持续，请检查请求日志。' },
  routing_budget_exhausted: { title: '配置的 Provider 预算已耗尽', message: '一个或多个 Provider/模型授权已达到配置的 RPM、每日请求或 token 预算，并在窗口重置前被排除。', action: '检查用量与配额，或等待受影响窗口重置。' },
  routing_availability_unavailable: { title: '可用性证据不可用', message: '无法读取权威可用性存储。RouteNest 无法确认当前是否有冷却或上游故障正在抑制路由。', action: '检查运行状态存储并重试诊断。' },
  routing_availability_evidence_missing: { title: '没有可用性证据记录', message: '没有活动的冷却或故障观察。缺少观察记录不能证明所有 Provider 健康。', action: '在将路由健康视为已验证之前，发送请求或测试 Provider 连接。' },
  routing_preview_state_unavailable: { title: '路由预览状态不可用', message: '无法构建权威路由快照，因此候选列表不可信。', action: '检查运行状态存储和 Provider 配置后重试。' },
  routing_preview_failed: { title: '无法完成路由预览', message: '服务器无法为所选模型构建权威路由计划。这不能证明模型健康或不健康。', action: '重试诊断或检查服务器日志。' },
  routing_model_invalid: { title: '所选模型引用无效', message: '所选模型引用无效。请输入逻辑模型 ID、别名或组合 ID。', action: '修正模型引用后重新运行诊断。' },
  routing_model_rejected: { title: '所选模型被拒绝', message: '所选模型在计划前被客户端模型安全规则拒绝。', action: '检查已配置的模型排除和别名。' },
  routing_model_disabled: { title: '所选模型已禁用', message: '所选模型已禁用，不能被路由选择。', action: '如需可路由，请在模型页启用该模型。' },
  routing_combo_disabled: { title: '所选组合已禁用', message: '所选模型组合已禁用，不能被路由选择。', action: '启用该组合或选择其他模型。' },
  routing_model_pin_invalid: { title: '所选模型固定无效', message: '所选模型引用包含当前配置无效的 Provider 固定。', action: '移除或修正模型引用中的 Provider 固定。' },
  routing_no_eligible_candidate: { title: '所选模型没有可用候选', message: '服务端权威计划在当前策略和状态下没有为该模型生成可路由候选。', action: '检查排除原因，然后查看 Provider、模型、凭据、冷却和预算。' },
  routing_candidate_available: { title: '存在可用路由候选', message: '服务端权威计划为所选模型找到至少一个可用候选。', action: '在实时路由预览中查看有序候选和排除原因。' },
  routing_route_pinned: { title: '所选路由固定到 Provider', message: '模型引用将路由限制到一个 Provider，因此其他 Provider 不能作为回退。', action: '如需自动回退，请移除 Provider 固定。' },
  routing_route_free_only_exclusion: { title: '仅免费策略排除路线', message: '一个或多个候选因访问类别未验证为免费而被拒绝。', action: '检查模型访问类别或 Provider 的仅免费策略。' },
  routing_route_cooldown: { title: '冷却排除路线', message: '一个或多个候选因 Provider、模型、凭据或出口端点冷却而被拒绝。', action: '等待冷却结束或检查 Provider 健康。' },
  routing_route_budget_exhausted: { title: '预算排除路线', message: '一个或多个候选因配置的 Provider 预算耗尽而被拒绝。', action: '检查用量与配额或等待预算窗口重置。' },
  routing_route_credential_unavailable: { title: '凭据排除路线', message: '一个或多个候选因没有可用凭据被拒绝。凭据身份不会包含。', action: '使用有权限的账号检查凭据状态和冷却。' },
  routing_route_model_gone: { title: '上游模型不存在排除路线', message: '一个或多个候选因上游模型被标记为不存在而被拒绝。', action: '刷新模型或移除受影响授权。' },
  routing_route_offering_unavailable: { title: '授权限制排除路线', message: '一个或多个候选因 Provider 或授权已禁用、下架、非活动或不可选择而被拒绝。', action: '如果这些候选应可路由，请检查 Provider 和模型状态。' },
  request_logs_unavailable: { title: '请求日志证据不可用', message: '无法读取内存请求日志快照，因此无法评估近期失败历史。', action: '检查服务器日志后重试。' },
  request_logs_empty: { title: '没有请求日志证据', message: '没有可用的已存储请求日志。这不能证明网关健康；路由失败可能尚未记录。', action: '在将网关视为已验证健康之前，发送请求或检查 Provider 连通性。' },
  request_logs_no_model_samples: { title: '所选模型没有请求日志样本', message: '存在已存储请求日志，但没有匹配所选模型或组合 ID 的记录。近期流量无法确认或否定此路线。', action: '选择有流量的模型，或查看全部请求日志。' },
  request_logs_recent_failure: { title: '最近一次请求失败', message: '最新样本请求未成功完成。记录的失败可能可重试，也可能需要配置更改。', action: '打开请求日志检查记录，不暴露提示、响应或原始凭据。' },
  request_logs_failure_history: { title: '较早的样本请求失败', message: '最新样本请求成功，但近期请求日志样本中仍有失败。', action: '如失败模式持续，请检查请求日志。' },
  request_logs_recent_success: { title: '最近样本请求成功', message: '近期请求日志样本中没有失败请求。这是已观察证据，不保证下一次请求成功。' },
  providers_reliability_failure_rate: { title: '近期 Provider 失败率偏高', message: '一个或多个 Provider 有至少三次近期结果且成功率低于一半。这是已观察的质量证据，不是路由排除。', action: '检查 Provider 健康页和请求日志，再核对冷却、配额和凭据。' },
  providers_reliability_samples_insufficient: { title: '可靠性样本不足', message: '部分启用的 Provider 少于三次近期结果。它们的健康状态未知，而不是已被证明健康。', action: '请求受影响模型或测试 Provider 后，再将可靠性视为已验证。' },
  providers_performance_stale: { title: 'Provider 性能证据已陈旧', message: '部分 Provider 在当前一小时内没有结果；最近一次观察已超出该窗口。', action: '在依赖这些时延或成功率观察之前，先发送请求。' },
  providers_latency_high: { title: '部分 Provider 延迟高于同类中位数', message: '某 Provider 的成功调用 p95 超过跨 Provider 中位 p95 的两倍。这仅是信息性观察；RouteNest 不使用统一延迟阈值，也不会因此排除路由。', action: '在改变路由之前，将近期时延与请求日志对照。' },
  offerings_capability_evidence_unverified: { title: '部分模型能力证据未验证', message: '部分可用模型的访问或能力元数据为已声明、手动设置或未知。只有已验证证据才应视为已证明；未知定价或额度不会按免费处理。', action: '在依赖免费额度或模态声明之前，检查模型页的能力证据。' },
  diagnostics_truncated: { title: '诊断输出已截断', message: '发现的诊断信号超过有界响应上限。其余信号已被省略以保持响应有界。', action: '缩小模型选择或先处理最高严重级别问题，然后重新运行诊断。' }
};

const _gatewayDiagnosticValueLabels = {
  true: '是',
  false: '否',
  ready: '就绪',
  degraded: '降级',
  stale: '陈旧',
  fail_closed: '故障时拒绝派发',
  fail_open: '故障时允许派发',
  best_effort: '尽力记账',
  durable: '持久执行',
  local_file: '本地文件',
  shared: '共享后端',
  memory: '进程内存',
  runtime_state: '运行状态后端',
  backend_unavailable: '状态后端不可用',
  backend_not_ready: '状态后端未就绪',
  multi_replica_unsupported: '不支持多副本部署',
  initializing: '初始化中',
  best_effort_accounting: '尽力记账',
  persistence_failed: '持久化失败',
  state_corrupt: '状态损坏',
  state_unreadable: '状态不可读',
  success: '成功',
  retryable: '可重试失败',
  non_retryable: '不可重试失败',
  cancelled: '已取消',
  fallback_chain: '全局回退链',
  single: '单一模型（固定）',
  combo: '组合模式'
};

function gatewayDiagnosticsVisible() {
  const panel = _('tab-health');
  return !!panel && panel.style.display !== 'none';
}

function gatewayDiagnosticsEnsure() {
  if (_gatewayDiagnosticsStarted) return Promise.resolve();
  _gatewayDiagnosticsStarted = true;
  // Suggestions only; the model field remains usable without a catalog read.
  if (typeof loadModels === 'function' && (!Array.isArray(_cachedModels) || !_cachedModels.length)) {
    loadModels().then(gatewayDiagnosticsPopulateModels).catch(() => {});
  }
  return loadGatewayDiagnostics(false);
}

function gatewayDiagnosticsModel() {
  const input = _('gatewayDiagnosticsModel');
  return input ? String(input.value || '').trim() : '';
}

function gatewayDiagnosticsPopulateModels() {
  const list = _('gatewayDiagnosticsModelList');
  if (!list || typeof _cachedModels === 'undefined' || !Array.isArray(_cachedModels)) return;
  const seen = {};
  list.innerHTML = '';
  _cachedModels.forEach(model => {
    const id = String((model && model.id) || '');
    if (!id || seen[id]) return;
    seen[id] = true;
    const option = document.createElement('option');
    option.value = id;
    list.appendChild(option);
  });
}

function gatewayDiagnosticsShowError(message) {
  const error = _('gatewayDiagnosticsError');
  if (!error) return;
  error.hidden = false;
  error.innerHTML = '<span>' + esc(t('诊断加载失败')) + ': ' + esc(message || t('未知')) + '</span>' +
    '<button type="button" class="btn btn-sm" onclick="loadGatewayDiagnostics(true)">' + esc(t('重试')) + '</button>';
}

function gatewayDiagnosticsValid(data) {
  if (!data || typeof data !== 'object' || Array.isArray(data)) return false;
  if (!Array.isArray(data.diagnostics) || !Array.isArray(data.limitations)) return false;
  if (typeof data.overallSeverity !== 'string' || typeof data.snapshotAt !== 'string') return false;
  if (!_gatewayDiagnosticSeverities.includes(data.overallSeverity)) return false;
  return data.diagnostics.every(item => {
    if (!item || typeof item !== 'object' || Array.isArray(item)) return false;
    if (typeof item.code !== 'string' || typeof item.severity !== 'string' || typeof item.component !== 'string') return false;
    if (!_gatewayDiagnosticSeverities.includes(item.severity)) return false;
    if (typeof item.title !== 'string' || typeof item.message !== 'string' || typeof item.evidenceState !== 'string') return false;
    if (item.evidence != null && (typeof item.evidence !== 'object' || Array.isArray(item.evidence))) return false;
    return true;
  });
}

async function loadGatewayDiagnostics(force) {
  const section = _('gatewayDiagnosticsSection');
  if (!section) return;
  if (_gatewayDiagnosticsLoading) return;
  if (!force && _gatewayDiagnosticsData) return;
  const generation = ++_gatewayDiagnosticsGeneration;
  _gatewayDiagnosticsLoading = true;
  _gatewayDiagnosticsError = '';
  gatewayDiagnosticsPopulateModels();
  gatewayDiagnosticsStatus();
  const error = _('gatewayDiagnosticsError');
  if (error) { error.hidden = true; error.innerHTML = ''; }
  const list = _('gatewayDiagnosticsList');
  if (list && !_gatewayDiagnosticsData) {
    list.innerHTML = '<div class="diagnostics-skeleton"><span class="skeleton"></span><span class="skeleton w70"></span><span class="skeleton w45"></span></div>';
  }
  const model = gatewayDiagnosticsModel();
  const query = model ? '?model=' + encodeURIComponent(model) : '';
  try {
    const response = await api('GET', '/diagnostics' + query);
    if (generation !== _gatewayDiagnosticsGeneration) return;
    const data = response && response.data ? response.data.diagnostics : null;
    if (!gatewayDiagnosticsValid(data)) throw new Error(t('诊断响应格式无效'));
    _gatewayDiagnosticsData = data;
    renderGatewayDiagnostics();
  } catch (failure) {
    if (generation !== _gatewayDiagnosticsGeneration) return;
    _gatewayDiagnosticsError = failure && failure.message ? failure.message : t('未知');
    gatewayDiagnosticsShowError(_gatewayDiagnosticsError);
    if (!_gatewayDiagnosticsData && list) list.innerHTML = '';
  } finally {
    if (generation === _gatewayDiagnosticsGeneration) {
      _gatewayDiagnosticsLoading = false;
      gatewayDiagnosticsStatus();
    }
  }
}

function gatewayDiagnosticsStatus() {
  const run = _('gatewayDiagnosticsRun');
  if (run) {
    run.disabled = _gatewayDiagnosticsLoading;
    run.textContent = t(_gatewayDiagnosticsLoading ? '运行中…' : '运行诊断');
  }
  const section = _('gatewayDiagnosticsSection');
  if (section) section.setAttribute('aria-busy', _gatewayDiagnosticsLoading ? 'true' : 'false');
  const updated = _('gatewayDiagnosticsUpdated');
  if (!updated) return;
  if (_gatewayDiagnosticsLoading) {
    updated.innerHTML = esc(t('加载中…'));
    return;
  }
  const at = _gatewayDiagnosticsData ? globalTime(_gatewayDiagnosticsData.snapshotAt) : null;
  updated.innerHTML = esc(t('诊断快照')) +
    (at ? ' <time datetime="' + escAttr(at.toISOString()) + '" title="' + escAttr(at.toLocaleString(LC())) + '">' + esc(at.toLocaleTimeString(LC())) + '</time>' : '');
}

function setGatewayDiagnosticsSeverity(value) {
  _gatewayDiagnosticsSeverity = String(value || '');
  renderGatewayDiagnostics();
}

function gatewayDiagnosticsSeverityLabel(value) {
  return t(_gatewayDiagnosticSeverityLabels[value] || value || '未知');
}

function gatewayDiagnosticsComponentLabel(value) {
  return t(_gatewayDiagnosticComponentLabels[value] || value || '未知');
}

function gatewayDiagnosticsEvidenceStateLabel(value) {
  return t(_gatewayDiagnosticEvidenceLabels[value] || value || '未知');
}

function gatewayDiagnosticsValue(value) {
  const text = String(value == null ? '' : value);
  return _gatewayDiagnosticValueLabels[text] ? t(_gatewayDiagnosticValueLabels[text]) : text;
}

function gatewayDiagnosticsEvidenceLabel(key) {
  return t(_gatewayDiagnosticEvidenceKeyLabels[key] || key);
}

function gatewayDiagnosticsServerText(diagnostic, field) {
  if (LANG === 'zh') {
    const zh = _gatewayDiagnosticZh[diagnostic.code];
    if (zh && zh[field]) return zh[field];
  }
  return diagnostic[field] || '';
}

function gatewayDiagnosticsSummary(data) {
  const summary = _('gatewayDiagnosticsSummary');
  if (!summary) return;
  const counts = data.counts || {};
  const overall = data.overallSeverity || 'unknown';
  const model = data.model ? data.model : t('整个网关');
  const stat = (value, label, severity) => '<div class="diagnostics-stat is-' + escAttr(severity || 'neutral') + '"><span>' + esc(t(label)) + '</span><strong data-numeric>' + esc(String(value)) + '</strong></div>';
  summary.innerHTML = '<div class="diagnostics-overall is-' + escAttr(overall) + '">' +
      '<span>' + esc(t('总体状态')) + '</span><strong>' + esc(gatewayDiagnosticsSeverityLabel(overall)) + '</strong>' +
      '<small>' + esc(model) + '</small></div>' +
    '<div class="diagnostics-stats">' +
      stat(counts.critical || 0, '严重', 'critical') +
      stat(counts.warning || 0, '警告', 'warning') +
      stat(counts.unknown || 0, '未知', 'unknown') +
      stat(counts.information || 0, '信息', 'information') +
      stat(counts.healthy || 0, '健康', 'healthy') +
    '</div>';
}

function gatewayDiagnosticsFilters(data) {
  const filters = _('gatewayDiagnosticsFilters');
  if (!filters) return;
  const counts = data.counts || {};
  const total = (data.diagnostics || []).length;
  const attention = (counts.critical || 0) + (counts.warning || 0) + (counts.unknown || 0);
  const entries = [
    { value: '', label: '全部', count: total },
    { value: '__attention', label: '需要关注', count: attention },
  ].concat(
    _gatewayDiagnosticSeverities.map(severity => ({ value: severity, label: _gatewayDiagnosticSeverityLabels[severity], count: counts[severity] || 0 }))
  );
  filters.innerHTML = entries.map(entry => {
    const pressed = _gatewayDiagnosticsSeverity === entry.value;
    return '<button type="button" class="diagnostics-filter is-' + escAttr(entry.value || 'all') + '" data-severity="' + escAttr(entry.value) + '" ' +
      'aria-pressed="' + (pressed ? 'true' : 'false') + '" onclick="setGatewayDiagnosticsSeverity(' + globalJS(entry.value) + ')">' +
      esc(t(entry.label)) + ' <span data-numeric>' + esc(String(entry.count)) + '</span></button>';
  }).join('');
}

function gatewayDiagnosticsEvidence(evidence) {
  if (!evidence || !Object.keys(evidence).length) return '';
  const rows = Object.keys(evidence).sort().map(key =>
    '<div><dt>' + esc(gatewayDiagnosticsEvidenceLabel(key)) + '</dt><dd><code>' + esc(gatewayDiagnosticsValue(evidence[key])) + '</code></dd></div>'
  ).join('');
  const open = window.matchMedia && window.matchMedia('(max-width:760px)').matches ? '' : ' open';
  return '<details class="diagnostics-evidence-details"' + open + '><summary>' + esc(t('证据')) + '</summary>' +
    '<dl class="diagnostics-evidence">' + rows + '</dl></details>';
}

function gatewayDiagnosticsDestinationLabel(destination) {
  const labels = {
    health: '打开健康页',
    providers: '打开 Provider',
    models: '打开模型与授权',
    routing: '打开路由检查',
    quota: '打开用量与配额',
    logs: '打开请求日志',
    credentials: '打开账号与凭据'
  };
  return t(labels[destination] || '打开相关页面');
}

function gatewayDiagnosticsAttentionCount(counts) {
  return (counts.critical || 0) + (counts.warning || 0) + (counts.unknown || 0);
}

function openDiagnosticsDestination(destination, subpage) {
  const page = String(destination || '');
  if (page === 'credentials') {
    switchTab('credentials');
    if (subpage) switchPageSubTab('credentials', subpage);
    return;
  }
  if (page === 'routing') {
    switchTab('routing');
    switchPageSubTab('routing', subpage || 'inspect');
    return;
  }
  if (['providers', 'models', 'quota', 'logs', 'health'].includes(page)) {
    switchTab(page);
  }
}

function gatewayDiagnosticsCard(diagnostic) {
  const evidenceState = diagnostic.evidenceState || 'unknown';
  const destination = diagnostic.destination || '';
  const actionText = gatewayDiagnosticsServerText(diagnostic, 'action');
  const action = actionText
    ? '<p class="diagnostics-action">' + esc(actionText) + '</p>'
    : '';
  const button = destination
    ? '<button type="button" class="btn btn-sm" onclick="openDiagnosticsDestination(' + globalJS(destination) + ',' + globalJS(diagnostic.subpage || '') + ')">' +
      esc(gatewayDiagnosticsDestinationLabel(destination)) + '</button>'
    : '';
  return '<article class="diagnostics-card is-' + escAttr(diagnostic.severity) + '" data-diagnostic-code="' + escAttr(diagnostic.code) + '">' +
    '<div class="diagnostics-card-head"><div class="diagnostics-card-title"><span class="diagnostics-dot" aria-hidden="true"></span>' +
      '<h3>' + esc(gatewayDiagnosticsServerText(diagnostic, 'title')) + '</h3></div>' +
      '<div class="diagnostics-badges"><span class="diagnostics-badge is-' + escAttr(diagnostic.severity) + '">' + esc(gatewayDiagnosticsSeverityLabel(diagnostic.severity)) + '</span>' +
      '<span class="diagnostics-badge is-component">' + esc(gatewayDiagnosticsComponentLabel(diagnostic.component)) + '</span>' +
      '<span class="diagnostics-badge is-evidence">' + esc(gatewayDiagnosticsEvidenceStateLabel(evidenceState)) + '</span></div></div>' +
    '<p class="diagnostics-message">' + esc(gatewayDiagnosticsServerText(diagnostic, 'message')) + '</p>' +
    gatewayDiagnosticsEvidence(diagnostic.evidence) + action +
    '<div class="diagnostics-card-foot"><code>' + esc(diagnostic.code) + '</code>' + button + '</div>' +
    '</article>';
}

function gatewayDiagnosticsLimitations(data) {
  const el = _('gatewayDiagnosticsLimitations');
  if (!el) return;
  const limitations = (data.limitations || []).map(item => '<span>' + esc(t(_gatewayDiagnosticLimitations[item] || item)) + '</span>');
  el.innerHTML = limitations.length ? '<strong>' + esc(t('诊断限制')) + '</strong>' + limitations.join('') : '';
}

function renderGatewayDiagnostics() {
  const data = _gatewayDiagnosticsData;
  if (!data) return;
  if (!_gatewayDiagnosticsMobileFilterApplied) {
    _gatewayDiagnosticsMobileFilterApplied = true;
    if (!_gatewayDiagnosticsSeverity && gatewayDiagnosticsAttentionCount(data.counts || {}) > 0) {
      _gatewayDiagnosticsSeverity = '__attention';
    }
  }
  gatewayDiagnosticsStatus();
  gatewayDiagnosticsSummary(data);
  gatewayDiagnosticsFilters(data);
  const list = _('gatewayDiagnosticsList');
  if (list) {
    const diagnostics = (data.diagnostics || []).filter(item => {
      if (!_gatewayDiagnosticsSeverity) return true;
      if (_gatewayDiagnosticsSeverity === '__attention') return ['critical', 'warning', 'unknown'].includes(item.severity);
      return item.severity === _gatewayDiagnosticsSeverity;
    });
    if (!diagnostics.length) {
      list.innerHTML = '<div class="health-empty"><strong>' + esc(t(_gatewayDiagnosticsSeverity ? '没有匹配此严重级别的诊断' : '没有诊断结果')) + '</strong><span>' + esc(t('调整严重级别筛选或重新运行诊断。')) + '</span></div>';
    } else {
      list.innerHTML = diagnostics.map(gatewayDiagnosticsCard).join('');
    }
  }
  gatewayDiagnosticsLimitations(data);
}

document.addEventListener('keydown', event => {
  const input = _('gatewayDiagnosticsModel');
  if (!input || document.activeElement !== input) return;
  if (event.key !== 'Enter') return;
  event.preventDefault();
  loadGatewayDiagnostics(true);
});
