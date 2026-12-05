// ========== Quick Start：本机客户端自动设置（仅受信任桌面桥） ==========
let _autoClientSetupState = null;

function autoClientSetupState() {
  if (!_autoClientSetupState) {
    _autoClientSetupState = {
      generation: 0, loading: false, error: null, keysError: null,
      clients: [], keys: [], keyStoreAvailable: true, gatewayBase: '',
      formOpen: false, selection: null, plan: null, planError: null,
      applyError: null, confirmed: false, busy: false, result: null,
    };
  }
  return _autoClientSetupState;
}

function autoClientSetupNative() {
  return typeof nativeDesktopAvailable === 'function' && nativeDesktopAvailable() && typeof nativeDesktopCall === 'function';
}

function autoClientSetupAllowed() {
  return typeof adminHasPermission !== 'function' || adminHasPermission('credential.write');
}

function autoClientSetupBrowserNoticeHTML() {
  return '<div class="auto-client-note">' + esc(t('自动设置仅在 RouteNest Desktop 中可用；普通浏览器无法写入本机客户端配置。下方手动示例仍然可用。')) + '</div>';
}

function autoClientSetupPermissionHTML() {
  return '<div class="auto-client-note">' + esc(t('需要「凭据管理」权限才能自动配置客户端。')) + '</div>';
}

const AUTO_CLIENT_STATUS_LABELS = {
  installed: '已安装',
  connected: '已连接 RouteNest',
  other_provider: '已配置为其他服务商',
  invalid_configuration: '配置文件无效',
  unsupported: '不支持自动设置',
  not_installed: '未安装',
};

function autoClientSetupStatusLabel(status) {
  return t(AUTO_CLIENT_STATUS_LABELS[status] || '未知');
}

function autoClientSetupStatusTone(status) {
  if (status === 'connected') return 'ok';
  if (status === 'installed') return 'info';
  return 'warn';
}

function autoClientSetupDetailLabel(client) {
  const detail = client && client.detail;
  const labels = {
    connected: '已指向当前 RouteNest 网关和已配置密钥。',
    key_not_recognized: '端点已指向 RouteNest，但密钥不是当前客户端密钥。',
    missing_key: '端点已指向 RouteNest，但尚未设置客户端密钥。',
    endpoint_v1: 'Base URL 使用了 /v1；Claude Code 需要网关根地址。',
    other_provider: '现有配置指向其他服务商；应用后会替换相关设置。',
    not_configured: '已安装，但尚未连接 RouteNest。',
    invalid_json: '配置文件不是有效的 Claude Code JSON；RouteNest 不会覆盖它。',
    invalid_environment_block: '配置文件中的 env 不是对象；RouteNest 不会覆盖它。',
    invalid_configuration: '配置文件格式无效；RouteNest 不会覆盖它。',
    symlink_configuration: '配置文件是符号链接，RouteNest 不会替换它。',
    unreadable_configuration: '无法读取配置文件。',
    executable_not_found: '未找到 Claude Code 可执行文件。请先安装 Claude Code，或继续使用下方手动示例。',
    unsupported_config_location: '配置文件位置不受支持。',
    responses_subset_unverified: '自动设置不可用：RouteNest 的 Responses 兼容层未验证为 Codex 所需的完整协议。',
    no_programmatic_configuration: '自动设置不可用：VS Code 扩展没有受支持的编程配置接口；请使用下方手动示例。',
  };
  if (labels[detail]) return t(labels[detail]);
  if (client && client.status === 'not_installed') return t('未找到 Claude Code 可执行文件。请先安装 Claude Code，或继续使用下方手动示例。');
  if (client && client.status === 'connected') return t('已指向当前 RouteNest 网关和已配置密钥。');
  return '';
}

function autoClientSetupUnsupportedHTML(clients) {
  if (!clients || !clients.length) return '';
  const cards = clients.map(client => {
    const reason = autoClientSetupDetailLabel(client);
    return '<div class="auto-client-unsupported-row">' +
      '<div><div class="auto-client-name">' + esc(client.name || '') + '</div>' +
      '<div class="auto-client-detail">' + esc(reason) + '</div></div>' +
      '<span class="auto-client-badge warn">' + esc(t('不支持自动设置')) + '</span>' +
      '</div>';
  }).join('');
  return '<div class="auto-client-unsupported"><div class="auto-client-subtitle">' + esc(t('其他客户端')) + '</div>' + cards + '</div>';
}

function autoClientSetupClientHTML(client) {
  const status = client.status || 'installed';
  const label = autoClientSetupStatusLabel(status);
  const tone = autoClientSetupStatusTone(status);
  const canConfigure = client.automaticSetup && !['not_installed', 'invalid_configuration', 'unsupported'].includes(status);
  const state = autoClientSetupState();
  const path = client.configPath ? '<div class="auto-client-path"><span>' + esc(t('配置文件')) + ':</span> <code>' + esc(client.configPath) + '</code></div>' : '';
  const action = canConfigure
    ? '<button type="button" class="btn btn-sm" id="autoClientSetupConfigure">' + esc(t(state.formOpen ? '收起设置' : '配置 Claude Code')) + '</button>'
    : '';
  return '<div class="auto-client-card">' +
    '<div class="auto-client-head"><div><div class="auto-client-name">' + esc(client.name || 'Claude Code') + '</div>' + path + '</div>' +
    '<span class="auto-client-badge ' + tone + '">' + esc(label) + '</span></div>' +
    '<div class="auto-client-detail">' + esc(autoClientSetupDetailLabel(client)) + '</div>' +
    (action ? '<div class="auto-client-actions">' + action + '</div>' : '') +
    '</div>';
}

function autoClientSetupModelOptions(models, selected) {
  return models.map(model => {
    const label = model.name && model.name !== model.id ? model.name + ' · ' + model.id : model.id;
    return '<option value="' + escAttr(model.id) + '"' + (model.id === selected ? ' selected' : '') + '>' + esc(label) + '</option>';
  }).join('');
}

function autoClientSetupKeyOptions(keys, selected) {
  return keys.map(key => {
    const name = key.name || t('旧版密钥');
    return '<option value="' + escAttr(key.ref) + '"' + (key.ref === selected ? ' selected' : '') + '>' +
      esc(name + ' · ' + (key.masked || '')) + '</option>';
  }).join('');
}

function autoClientSetupFormHTML() {
  const state = autoClientSetupState();
  const models = typeof quickStartAvailableModels === 'function' ? quickStartAvailableModels() : [];
  const keys = Array.isArray(state.keys) ? state.keys : [];
  const selection = state.selection || {};
  const selectedModel = models.some(model => model.id === selection.model) ? selection.model : (models[0] && models[0].id) || '';
  const selectedKey = keys.some(key => key.ref === selection.keyRef) ? selection.keyRef : (keys[0] && keys[0].ref) || '';
  const modelDisabled = !models.length || state.busy ? ' disabled' : '';
  const keyDisabled = !keys.length || state.busy ? ' disabled' : '';
  const previewDisabled = !models.length || !keys.length || state.busy ? ' disabled' : '';
  const keyNotice = state.keysError
    ? '<div class="auto-client-note warn">' + esc(clientSetupErrorMessage(state.keysError)) + '</div>'
    : keys.length
      ? '<div class="auto-client-note">' + esc(t('新密钥只显示一次；这里只显示已保存密钥的名称与掩码。')) + '</div>'
      : '<div class="auto-client-note warn">' + esc(t('暂无客户端 API 密钥。请先在「账号与凭据 → 客户端 API 密钥」中创建，或继续使用下方手动示例。')) +
        ' <button type="button" class="btn btn-sm" id="autoClientSetupOpenKeys">' + esc(t('管理客户端 API 密钥')) + '</button></div>';

  return '<div class="auto-client-form" aria-labelledby="autoClientSetupFormTitle">' +
    '<div class="auto-client-subtitle" id="autoClientSetupFormTitle">' + esc(t('配置 Claude Code')) + '</div>' +
    '<div class="auto-client-fields">' +
    '<label class="auto-client-field"><span>' + esc(t('选择模型')) + '</span><select id="autoClientSetupModel" class="select" aria-label="' + escAttr(t('选择模型')) + '"' + modelDisabled + '>' +
    (models.length ? autoClientSetupModelOptions(models, selectedModel) : '<option value="">' + esc(t('暂无可用模型')) + '</option>') + '</select></label>' +
    '<label class="auto-client-field"><span>' + esc(t('选择客户端 API 密钥')) + '</span><select id="autoClientSetupKey" class="select" aria-label="' + escAttr(t('选择客户端 API 密钥')) + '"' + keyDisabled + '>' +
    (keys.length ? autoClientSetupKeyOptions(keys, selectedKey) : '<option value="">' + esc(t('暂无客户端 API 密钥')) + '</option>') + '</select></label>' +
    '</div>' + keyNotice +
    '<div class="auto-client-note">' + esc(t('Claude Code 会将令牌明文保存在 settings.json（权限 0600）。')) + '</div>' +
    (state.planError ? '<div class="auto-client-error" role="alert">' + esc(clientSetupErrorMessage(state.planError)) + '</div>' : '') +
    '<div class="auto-client-actions">' +
    '<button type="button" class="btn btn-sm" id="autoClientSetupPreview"' + previewDisabled + '>' + esc(t(state.busy ? '正在生成预览…' : '预览更改')) + '</button>' +
    '<button type="button" class="btn btn-sm" id="autoClientSetupCancel"' + (state.busy ? ' disabled' : '') + '>' + esc(t('取消')) + '</button>' +
    '</div>' +
    (state.plan ? autoClientSetupPlanHTML(state.plan) : '') +
    '</div>';
}

function autoClientSetupChangeName(change) {
  const names = {
    'env.ANTHROPIC_BASE_URL': 'ANTHROPIC_BASE_URL',
    'env.ANTHROPIC_AUTH_TOKEN': 'ANTHROPIC_AUTH_TOKEN',
    'env.ANTHROPIC_API_KEY': 'ANTHROPIC_API_KEY',
    'env.ANTHROPIC_MODEL': 'ANTHROPIC_MODEL',
    model: '默认模型',
    'file.permissions': '文件权限',
  };
  return names[change.key] || change.key;
}

function autoClientSetupChangeValue(change, before) {
  if (before) {
    if (!change.beforePresent) return t('未设置');
    if (change.sensitive) return t('已设置');
    return change.before || t('已设置');
  }
  if (change.action === 'remove') return t('移除');
  if (!change.afterPresent) return t('未设置');
  if (change.sensitive) return change.beforePresent ? t('将替换') : t('将设置');
  return change.after || t('将设置');
}

function autoClientSetupWarningText(code) {
  const labels = {
    plaintext_credential: 'Claude Code 会在本地配置中以明文保存此令牌；文件权限将限制为 0600。',
    managed_settings_may_override: '组织托管设置（MDM 或服务端）可能覆盖此配置，RouteNest 不会修改它们。',
    shell_environment_may_override: '如果你在 shell 中导出了 ANTHROPIC_BASE_URL 或 ANTHROPIC_AUTH_TOKEN，它们可能覆盖此文件；请先取消导出。',
    project_settings_may_override: '项目内的 .claude/settings.json 或 settings.local.json 可能覆盖默认模型。',
    existing_file_backed_up: '修改前会在同一目录创建原文件备份。',
    api_key_helper_conflict: '已设置 apiKeyHelper，它可能覆盖此令牌。',
    bedrock_or_vertex_environment: '检测到 Bedrock 或 Vertex 环境变量，可能绕过此网关。',
    existing_api_key_removed: '已存在的 ANTHROPIC_API_KEY 将被移除，以避免与 RouteNest 密钥冲突。',
    endpoint_was_other_provider: '现有 Base URL 指向其他服务商，将被替换为 RouteNest 网关。',
    model_environment_updated: '现有 ANTHROPIC_MODEL 将被更新为所选模型。',
    file_permissions_tightened: '配置文件权限将收紧为 0600。',
  };
  return labels[code] ? t(labels[code]) : code;
}

function autoClientSetupPrerequisiteText(code) {
  const labels = {
    restart_client: '应用后请重新启动 Claude Code，或用新会话验证连接。',
    review_managed_settings: '请确认组织托管设置不会覆盖此配置。',
    review_api_key_helper: '请确认 apiKeyHelper 不会覆盖此令牌。',
  };
  return labels[code] ? t(labels[code]) : code;
}

function autoClientSetupPlanHTML(plan) {
  const state = autoClientSetupState();
  const changes = Array.isArray(plan.changes) ? plan.changes : [];
  const warnings = Array.isArray(plan.warnings) ? plan.warnings : [];
  const prerequisites = Array.isArray(plan.prerequisites) ? plan.prerequisites : [];
  const rows = changes.map(change =>
    '<tr><td><code>' + esc(autoClientSetupChangeName(change)) + '</code></td>' +
    '<td>' + esc(autoClientSetupChangeValue(change, true)) + '</td>' +
    '<td>' + esc(autoClientSetupChangeValue(change, false)) + '</td></tr>'
  ).join('');
  const fileState = plan.alreadyConfigured ? '已是最新' : plan.willCreate ? '将创建配置文件' : '将修改配置文件';
  const warningList = !plan.alreadyConfigured && warnings.length
    ? '<div class="auto-client-plan-section"><div class="auto-client-plan-label">' + esc(t('注意事项')) + '</div><ul>' +
      warnings.map(code => '<li>' + esc(autoClientSetupWarningText(code)) + '</li>').join('') + '</ul></div>'
    : '';
  const prerequisiteList = !plan.alreadyConfigured && prerequisites.length
    ? '<div class="auto-client-plan-section"><div class="auto-client-plan-label">' + esc(t('需要手动完成')) + '</div><ul>' +
      prerequisites.map(code => '<li>' + esc(autoClientSetupPrerequisiteText(code)) + '</li>').join('') + '</ul></div>'
    : '';
  const apply = plan.alreadyConfigured ? '' :
    '<label class="auto-client-confirm"><input type="checkbox" id="autoClientSetupConfirm"' + (state.confirmed ? ' checked' : '') + '> ' +
    '<span>' + esc(t('我已查看更改，并确认写入本地配置。')) + '</span></label>' +
    '<div class="auto-client-actions"><button type="button" class="btn btn-sm btn-primary" id="autoClientSetupApply"' + (!state.confirmed || state.busy ? ' disabled' : '') + '>' +
    esc(t(state.busy ? '正在写入…' : '应用配置')) + '</button></div>';
  return '<div class="auto-client-plan">' +
    '<div class="auto-client-plan-head">' + esc(t('配置预览')) + '</div>' +
    '<div class="auto-client-plan-meta"><span>' + esc(t('配置文件')) + ':</span> <code>' + esc(plan.configPath || '') + '</code></div>' +
    '<div class="auto-client-plan-meta">' + esc(t(fileState)) + '</div>' +
    (rows ? '<div class="auto-client-table-wrap"><table class="auto-client-table"><thead><tr><th>' + esc(t('设置')) + '</th><th>' + esc(t('当前')) + '</th><th>' + esc(t('应用后')) + '</th></tr></thead><tbody>' + rows + '</tbody></table></div>' : '') +
    (plan.alreadyConfigured ? '<div class="auto-client-note ok">' + esc(t('配置未更改：已指向这个 RouteNest 网关和密钥。')) + '</div>' : '') +
    warningList + prerequisiteList +
    (state.applyError ? '<div class="auto-client-error" role="alert">' + esc(clientSetupErrorMessage(state.applyError)) + '</div>' : '') +
    apply + '</div>';
}

function autoClientSetupResultHTML(result) {
  const title = result.alreadyConfigured ? t('配置未更改：已指向这个 RouteNest 网关和密钥。') : t('配置已应用并通过验证。');
  const backup = result.backupPath
    ? '<div class="auto-client-plan-meta"><span>' + esc(t('已创建备份')) + ':</span> <code>' + esc(result.backupPath) + '</code></div>'
    : '';
  return '<div class="auto-client-result" role="status">' +
    '<div class="auto-client-result-title">' + esc(title) + '</div>' +
    '<div class="auto-client-plan-meta"><span>' + esc(t('配置文件')) + ':</span> <code>' + esc(result.configPath || '') + '</code></div>' +
    backup +
    '<div class="auto-client-actions"><button type="button" class="btn btn-sm" id="autoClientSetupRefresh">' + esc(t('重新检测')) + '</button></div>' +
    '</div>';
}

function autoClientSetupErrorCode(reason) {
  if (typeof desktopSecurityErrorParts === 'function') return desktopSecurityErrorParts(reason).code;
  if (typeof reason === 'string') return reason;
  if (reason && typeof reason.code === 'string') return reason.code;
  return '';
}

function clientSetupErrorMessage(reason) {
  const code = autoClientSetupErrorCode(reason);
  const labels = {
    client_unsupported: '不支持此客户端的自动设置。',
    client_not_installed: '未检测到客户端可执行文件。',
    client_config_invalid: '配置文件不是有效的 JSON，RouteNest 不会覆盖它。',
    client_config_read_only: '配置文件为只读，无法写入。',
    client_config_symlink: '配置文件是符号链接，RouteNest 不会替换它。',
    client_config_location_unsupported: '配置文件位置不受支持。',
    client_config_changed: '配置文件在预览后发生了变化，请重新预览。',
    client_config_write_failed: '配置写入失败，原文件未被替换。',
    client_config_verification_failed: '配置验证失败，已尝试恢复原文件。',
    client_key_unavailable: '所选 API 密钥已不存在，请刷新后重试。',
    key_store_unavailable: '客户端 API 密钥存储不可用。',
    model_unavailable: '所选模型不可用。',
    confirmation_required: '请先确认要写入的配置更改。',
    bridge_unavailable: '此操作只能在受信任的 RouteNest 桌面应用中完成。',
    permission_denied: '需要客户端凭据管理权限。',
    authentication_failed: '登录已失效，请重新登录。',
    security_unavailable: '安全服务不可用，请重试。',
    invalid_request: '请求无效，请重新选择客户端、模型和密钥。',
  };
  if (labels[code]) return t(labels[code]);
  if (typeof desktopSecurityErrorText === 'function') return desktopSecurityErrorText(reason, '配置失败');
  return t('配置失败');
}

function renderAutoClientSetup() {
  const body = _('autoClientSetupBody');
  if (!body) return;
  const state = autoClientSetupState();
  if (!autoClientSetupNative()) {
    body.innerHTML = autoClientSetupBrowserNoticeHTML();
    return;
  }
  if (!autoClientSetupAllowed()) {
    body.innerHTML = autoClientSetupPermissionHTML();
    return;
  }
  if (state.loading) {
    body.innerHTML = '<div class="field-help"><span class="loading"></span> ' + esc(t('正在检测已安装的客户端…')) + '</div>';
    return;
  }
  if (state.error) {
    const result = state.result ? autoClientSetupResultHTML(state.result) : '';
    body.innerHTML = result + '<div class="auto-client-error" role="alert">' + esc(clientSetupErrorMessage(state.error)) +
      ' <button type="button" class="btn btn-sm" id="autoClientSetupRetry">' + esc(t('重试')) + '</button></div>';
    bindAutoClientSetup();
    return;
  }
  const claude = state.clients.find(client => client && client.id === 'claude-code');
  const unsupported = state.clients.filter(client => client && client.id !== 'claude-code');
  const parts = [];
  if (state.result) parts.push(autoClientSetupResultHTML(state.result));
  if (claude) parts.push(autoClientSetupClientHTML(claude));
  if (unsupported.length) parts.push(autoClientSetupUnsupportedHTML(unsupported));
  if (state.formOpen && claude && claude.automaticSetup) parts.push(autoClientSetupFormHTML());
  body.innerHTML = parts.join('');
  bindAutoClientSetup();
}

function bindAutoClientSetup() {
  const bind = (id, event, handler) => {
    const element = _(id);
    if (element) element.addEventListener(event, handler);
  };
  const state = autoClientSetupState();
  bind('autoClientSetupRefresh', 'click', () => loadAutoClientSetup());
  bind('autoClientSetupRetry', 'click', () => loadAutoClientSetup());
  bind('autoClientSetupConfigure', 'click', () => {
    state.formOpen = !state.formOpen;
    state.plan = null;
    state.planError = null;
    state.applyError = null;
    state.confirmed = false;
    renderAutoClientSetup();
  });
  bind('autoClientSetupCancel', 'click', () => {
    state.formOpen = false;
    state.plan = null;
    state.planError = null;
    state.applyError = null;
    state.confirmed = false;
    renderAutoClientSetup();
  });
  bind('autoClientSetupOpenKeys', 'click', () => showPageSubTab('credentials', 'client-keys'));
  bind('autoClientSetupPreview', 'click', previewAutoClientSetup);
  bind('autoClientSetupApply', 'click', applyAutoClientSetup);
  ['autoClientSetupModel', 'autoClientSetupKey'].forEach(id => {
    const element = _(id);
    if (element) element.addEventListener('change', () => {
      state.selection = {
        model: (_('autoClientSetupModel') || {}).value || '',
        keyRef: (_('autoClientSetupKey') || {}).value || '',
      };
      state.plan = null;
      state.planError = null;
      state.applyError = null;
      state.confirmed = false;
      renderAutoClientSetup();
    });
  });
  const confirm = _('autoClientSetupConfirm');
  if (confirm) confirm.addEventListener('change', () => {
    state.confirmed = confirm.checked;
    const apply = _('autoClientSetupApply');
    if (apply) apply.disabled = !state.confirmed || state.busy;
  });
}

async function previewAutoClientSetup() {
  const state = autoClientSetupState();
  const model = (_('autoClientSetupModel') || {}).value || '';
  const keyRef = (_('autoClientSetupKey') || {}).value || '';
  state.selection = { model, keyRef };
  if (!model || !keyRef) {
    state.planError = { code: 'invalid_request' };
    renderAutoClientSetup();
    return;
  }
  state.busy = true;
  state.planError = null;
  state.applyError = null;
  state.confirmed = false;
  renderAutoClientSetup();
  try {
    const response = await nativeDesktopCall('PreviewClientSetup', { client: 'claude-code', model, keyRef });
    if (!response || !response.plan) throw { code: 'invalid_response' };
    state.plan = response.plan;
  } catch (error) {
    state.plan = null;
    state.planError = error;
  } finally {
    state.busy = false;
    renderAutoClientSetup();
  }
}

async function applyAutoClientSetup() {
  const state = autoClientSetupState();
  if (!state.plan || !state.selection || !state.confirmed || state.busy) return;
  state.busy = true;
  state.applyError = null;
  renderAutoClientSetup();
  try {
    const response = await nativeDesktopCall('ApplyClientSetup', {
      client: 'claude-code',
      model: state.selection.model,
      keyRef: state.selection.keyRef,
      planHash: state.plan.planHash,
      confirm: true,
    });
    if (!response || !response.result || response.result.verified !== true) throw { code: 'invalid_response' };
    state.result = response.result;
    state.plan = null;
    state.formOpen = false;
    state.confirmed = false;
    state.selection = null;
    toast(t('配置已应用并通过验证。'), 'success');
    await loadAutoClientSetup({ keepResult: true });
  } catch (error) {
    state.applyError = error;
    state.confirmed = false;
    if (autoClientSetupErrorCode(error) === 'client_config_changed') state.plan = null;
    state.busy = false;
    renderAutoClientSetup();
  }
}

async function loadAutoClientSetup(options) {
  const body = _('autoClientSetupBody');
  if (!body) return;
  const state = autoClientSetupState();
  const keepResult = !!(options && options.keepResult);
  if (!keepResult) state.result = null;
  state.applyError = null;
  if (!autoClientSetupNative() || !autoClientSetupAllowed()) {
    state.generation++;
    state.loading = false;
    state.error = null;
    renderAutoClientSetup();
    return;
  }
  const generation = ++state.generation;
  state.loading = true;
  state.error = null;
  state.keysError = null;
  renderAutoClientSetup();
  try {
    const status = await nativeDesktopCall('ClientSetupStatus');
    if (generation !== state.generation) return;
    state.clients = Array.isArray(status.clients) ? status.clients : [];
    state.keyStoreAvailable = status.keyStoreAvailable !== false;
    state.gatewayBase = typeof status.gatewayBase === 'string' ? status.gatewayBase : '';
    try {
      const keys = await nativeDesktopCall('ClientSetupKeys');
      if (generation !== state.generation) return;
      state.keys = Array.isArray(keys.keys) ? keys.keys : [];
    } catch (error) {
      if (generation !== state.generation) return;
      state.keys = [];
      state.keysError = error;
    }
  } catch (error) {
    if (generation !== state.generation) return;
    state.clients = [];
    state.keys = [];
    state.error = error;
  } finally {
    if (generation === state.generation) {
      state.loading = false;
      renderAutoClientSetup();
    }
  }
}
