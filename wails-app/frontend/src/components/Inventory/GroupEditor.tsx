import { useEffect, useRef, useState, type FormEvent } from 'react';
import { useI18n } from '../../i18n';
import { api, type Group } from '../../services/api';
import { KeyValueEditor } from '../common/KeyValueEditor';
import { parseGroupVariables, parseVariableValue, type VariableDraft } from '../common/variableValues';
import { useToast } from '../common/Toast';

interface GroupFormState {
  name: string;
  vars: Record<string, unknown>;
  invalidVars: string | null;
  varsChanged: boolean;
}

function initialGroupForm(group?: Group | null): GroupFormState {
  if (!group) return { name: '', vars: {}, invalidVars: null, varsChanged: false };
  try {
    return { name: group.name, vars: parseGroupVariables(group.vars || ''), invalidVars: null, varsChanged: false };
  } catch {
    return { name: group.name, vars: {}, invalidVars: group.vars ?? '', varsChanged: false };
  }
}

export function GroupEditor({
  group,
  onClose,
  onSaved,
}: {
  group?: Group | null;
  onClose: () => void;
  onSaved: (createdOrUpdatedId?: number) => void;
}) {
  const { t } = useI18n();
  const { showToast } = useToast();
  const dialog = useRef<HTMLDialogElement>(null);
  const [groupForm, setGroupForm] = useState<GroupFormState>(() => initialGroupForm(group));
  const [pendingGroupVar, setPendingGroupVar] = useState<VariableDraft | null>(null);
  const [saving, setSaving] = useState(false);

  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);

  const restoreGroupVariableTable = () => {
    try {
      const vars = parseGroupVariables(groupForm.invalidVars ?? '');
      setGroupForm({ ...groupForm, vars, invalidVars: null, varsChanged: true });
    } catch {
      showToast(t('inventory.varsInvalid'), 'error');
    }
  };

  const handleSaveGroup = async (e: FormEvent) => {
    e.preventDefault();
    if (saving) return;
    if (!groupForm.name.trim()) {
      showToast('请输入分组名称', 'warning');
      return;
    }

    let vars = groupForm.vars;
    if (groupForm.invalidVars !== null) {
      try {
        vars = parseGroupVariables(groupForm.invalidVars);
      } catch {
        showToast(t('inventory.varsInvalid'), 'error');
        return;
      }
    }
    const pendingKey = pendingGroupVar?.key.trim();
    if (pendingGroupVar?.value && !pendingKey) {
      showToast(t('inventory.varsKeyRequired'), 'warning');
      return;
    }
    if (pendingGroupVar && pendingKey) {
      vars = { ...vars, [pendingKey]: parseVariableValue(pendingGroupVar.value) };
    }
    const payload = {
      name: groupForm.name.trim(),
      vars: !group || groupForm.varsChanged || groupForm.invalidVars !== null || pendingKey
        ? JSON.stringify(vars)
        : group.vars?.trim() ? group.vars : '',
    };

    setSaving(true);
    try {
      let id = group?.id;
      if (group) {
        await api.inventory.updateGroup(group.id, { ...payload, id: group.id });
        showToast('分组更新成功', 'success');
      } else {
        id = await api.inventory.createGroup(payload);
        showToast('分组创建成功', 'success');
      }
      onSaved(id);
      onClose();
    } catch (err: any) {
      showToast('保存分组失败: ' + (err?.message || err), 'error');
    } finally {
      setSaving(false);
    }
  };

  return (
    <dialog
      ref={dialog}
      className="modal inventory-dialog inventory-group-dialog"
      aria-labelledby="inventory-group-title"
      onClose={onClose}
      onCancel={event => { if (saving) event.preventDefault(); }}
    >
      <div className="modal-header">
        <h2 className="modal-title" id="inventory-group-title">
          {group ? t('inventory.editGroup') : t('inventory.addNewGroup')}
        </h2>
        <button type="button" className="modal-close" aria-label={t('projects.close')} disabled={saving} onClick={onClose}>
          ×
        </button>
      </div>
      <form onSubmit={handleSaveGroup}>
        <div className="form-group">
          <label className="form-label" htmlFor="inventory-group-name">{t('inventory.groupName')} *</label>
          <input
            id="inventory-group-name"
            type="text"
            autoFocus
            className="form-input"
            placeholder={t('inventory.groupNamePlaceholder')}
            value={groupForm.name}
            disabled={saving}
            onChange={(e) => setGroupForm({ ...groupForm, name: e.target.value })}
            required
          />
        </div>
        <fieldset className="form-group" style={{ border: 0, padding: 0, minWidth: 0 }} disabled={saving}>
          <legend className="form-label">{t('inventory.vars')}</legend>
          {groupForm.invalidVars === null ? <>
            <KeyValueEditor
              vars={groupForm.vars}
              jsonValues
              onPendingChange={setPendingGroupVar}
              onChange={(vars) => setGroupForm(previous => ({ ...previous, vars, varsChanged: true }))}
            />
            <p className="form-hint">{t('inventory.varsValueHint')}</p>
          </> : <>
            <p role="alert">{t('inventory.varsInvalid')}</p>
            <textarea
              className="form-input"
              rows={4}
              aria-label={t('inventory.vars')}
              value={groupForm.invalidVars}
              onChange={(e) => setGroupForm({ ...groupForm, invalidVars: e.target.value })}
            />
            <button type="button" className="btn btn-secondary btn-sm" onClick={restoreGroupVariableTable}>
              {t('inventory.varsRestoreTable')}
            </button>
          </>}
        </fieldset>
        <div className="form-actions">
          <button type="button" className="btn btn-secondary" disabled={saving} onClick={onClose}>
            {t('common.cancel')}
          </button>
          <button type="submit" className="btn btn-primary" disabled={saving}>
            {t('common.save')}
          </button>
        </div>
      </form>
    </dialog>
  );
}
