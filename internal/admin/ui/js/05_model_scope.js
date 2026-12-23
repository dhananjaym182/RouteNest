// ========== 模型范围（全局免费/付费开关） ==========
function applyModelScopeUI(scope) {
  const value = (scope === 'free' || scope === 'paid') ? scope : 'all';
  ['settingModelScope', 'modelScopeSwitch', 'settingsModelScope'].forEach(id => {
    const el = _(id);
    if (el && el.value !== value) el.value = value;
  });
  const canWrite = typeof adminHasPermission !== 'function' || adminHasPermission('provider.write');
  const box = document.querySelector('.model-scope-switch');
  if (box && typeof adminHasPermission === 'function') box.classList.toggle('is-readonly', !canWrite);
  const settingsScope = _('settingsModelScope');
  if (settingsScope) settingsScope.disabled = !canWrite;
  const settingsNote = _('settingsModelScopeReadOnly');
  if (settingsNote) settingsNote.hidden = canWrite;
}

// 顶栏「模型范围」：全局免费/付费开关，保存后刷新模型与组合列表。
async function setModelScope(scope) {
  try {
    await api('POST', '/config/update', { modelScope: scope });
    applyModelScopeUI(scope);
    toast(t('模型范围已更新'), 'success');
    await loadConfig({ preserveEdits: true });
    if (typeof loadModels === 'function') await loadModels();
    if (typeof loadCombos === 'function') loadCombos();
  } catch (e) {
    const current = _lastAdminConfig ? (_lastAdminConfig.modelScope || (_lastAdminConfig.onlyFree ? 'free' : 'all')) : 'all';
    applyModelScopeUI(current);
    toast(t('更新失败: ') + e.message, 'error');
  }
}

