import { useEffect, useMemo, useRef, useState } from 'react';
import { useI18n } from '../../i18n';
import { api, type Project, type TargetPreview } from '../../services/api';
import type { ConfirmDialogProps } from '../common/ConfirmDialog';
import { useToast } from '../common/Toast';
import { pinsUsedInPlaybook, dumpPlaybookYaml, parsePlaybookYaml, validateYaml, type ParsedPlaybook } from './playbookParser';
import { isProjectEditConflict } from './projectEditConflict';
import { targetSourceLabels } from './ProjectTargetPicker';

interface ProjectPlaybookOptions {
  project: Project | null;
  previewDraft: boolean;
  requestConfirm: (options: Pick<ConfirmDialogProps, 'title' | 'message' | 'confirmLabel' | 'danger'>) => Promise<boolean>;
  onSaved: (projectId: number, config: string) => void;
}

interface PlaybookDraft {
  projectId: number;
  baseConfig: string;
  content: string;
  pins: Record<string, string>;
}

interface PlaybookConflictState {
  projectId: number;
  currentProject: Project;
  currentConfig: string;
}

export interface PlaybookEditConflict {
  projectId: number;
  currentConfig: string;
}

interface DraftUpdateOptions {
  checkInventorySource?: boolean;
  confirmMessage?: string;
  pins?: Record<string, string>;
}

export function useProjectPlaybook({ project, previewDraft, requestConfirm, onSaved }: ProjectPlaybookOptions) {
  const { t } = useI18n();
  const { showToast } = useToast();
  const projectId = project?.id;
  const savedConfig = project?.config || '';
  const [draftState, setDraft] = useState<PlaybookDraft>();
  const [conflictState, setConflictState] = useState<PlaybookConflictState>();
  const [selection, setSelection] = useState<{ projectId: number | undefined; index: number }>();
  const [isSavingYaml, setIsSavingYaml] = useState(false);
  const [targetPreviewRevision, setTargetPreviewRevision] = useState(0);
  const busy = useRef(false);
  const [targetPreviewState, setTargetPreviewState] = useState<{
    projectId: number;
    config: string;
    playIndex: number;
    revision: number;
    preview?: TargetPreview;
    error?: string;
  }>();

  // Keep the draft and its first-edit baseline across project refreshes; only
  // discard them when the user discards or switches projects.
  const draft = draftState?.projectId === projectId ? draftState : undefined;
  const editConflict: PlaybookEditConflict | undefined = conflictState && conflictState.projectId === projectId
    ? { projectId: conflictState.projectId, currentConfig: conflictState.currentConfig }
    : undefined;
  const yamlDraft = draft?.content ?? savedConfig;
  useEffect(() => {
    setDraft(previous => previous?.projectId === projectId ? previous : undefined);
    setConflictState(previous => previous?.projectId === projectId ? previous : undefined);
  }, [projectId]);
  const selectedPlayIndex = selection?.projectId === projectId ? selection?.index ?? 0 : 0;
  const playbookData = useMemo(() => parsePlaybookYaml(yamlDraft, selectedPlayIndex), [yamlDraft, selectedPlayIndex]);
  // Keep candidate pins through incomplete YAML edits, but only offer versions still in use.
  const draftPins = useMemo(() => pinsUsedInPlaybook(playbookData.rawObject, draft?.pins),
    [playbookData.rawObject, draft?.pins]);
  const isYamlDirty = yamlDraft !== savedConfig || Object.keys(draftPins).length > 0;
  const yamlValidation = useMemo(() => {
    if (!playbookData.parseError) return { valid: true };
    const syntax = validateYaml(yamlDraft);
    return syntax.valid ? { valid: false, message: playbookData.parseError } : syntax;
  }, [yamlDraft, playbookData.parseError]);
  const playIndex = playbookData.playIndex ?? 0;
  const selectPlay = (index: number) => setSelection({ projectId, index });

  const previewConfig = previewDraft ? yamlDraft : savedConfig;
  const previewPlaybookData = useMemo(() => previewConfig === yamlDraft ? playbookData
    : parsePlaybookYaml(previewConfig, selectedPlayIndex), [previewConfig, yamlDraft, playbookData, selectedPlayIndex]);
  const previewPlayIndex = previewPlaybookData.playIndex ?? 0;
  const previewResult = targetPreviewState?.projectId === projectId &&
    targetPreviewState?.config === previewConfig && targetPreviewState?.playIndex === previewPlayIndex &&
    targetPreviewState?.revision === targetPreviewRevision
    ? targetPreviewState : undefined;
  const targetPreview = previewResult?.preview;

  useEffect(() => {
    if (projectId === undefined || !previewConfig || previewPlaybookData.parseError) return;
    let active = true;
    const context = { projectId, config: previewConfig, playIndex: previewPlayIndex, revision: targetPreviewRevision };
    api.projects.previewTargets(projectId, previewPlayIndex, previewConfig !== savedConfig ? previewConfig : undefined)
      .then(preview => {
        if (active) setTargetPreviewState({ ...context, preview });
      }).catch(error => {
        if (active) setTargetPreviewState({ ...context, error: String(error) });
      });
    return () => { active = false; };
  }, [projectId, previewPlayIndex, targetPreviewRevision, previewConfig, savedConfig, previewPlaybookData.parseError]);

  const writeDraft = (content: string, pins?: Record<string, string>) => {
    if (projectId === undefined) return;
    setDraft(previous => {
      const existing = previous?.projectId === projectId ? previous : undefined;
      return {
        projectId,
        // Capture the baseline on the first edit and keep it through later edits or refreshes.
        baseConfig: existing?.baseConfig ?? savedConfig,
        content,
        pins: { ...existing?.pins, ...pins },
      };
    });
  };

  const handleYamlChange = (content: string) => {
    if (!busy.current) writeDraft(content);
  };

  const updatePlaybookDraft = async (updated: ParsedPlaybook, options: DraftUpdateOptions = {}) => {
    if (projectId === undefined || busy.current) return false;
    const { checkInventorySource, confirmMessage, pins } = options;
    try {
      const config = dumpPlaybookYaml(updated);
      if (checkInventorySource) {
        busy.current = true;
        setIsSavingYaml(true);
        try {
          const before = targetPreview ?? await api.projects.previewTargets(projectId, playIndex, yamlDraft).catch(() => undefined);
          const after = await api.projects.previewTargets(projectId, playIndex, config);
          const sourceMessage = before && before.source !== after.source ? t('projects.targetSourceChange', {
            before: t(targetSourceLabels[before.source]),
            after: t(targetSourceLabels[after.source]),
          }) : '';
          const confirmation = [confirmMessage, sourceMessage].filter(Boolean).join('\n\n');
          if (confirmation && !await requestConfirm({
            title: t('projects.confirmTargetChangeTitle'),
            message: confirmation,
            danger: Boolean(confirmMessage),
          })) return false;
        } finally {
          busy.current = false;
          setIsSavingYaml(false);
        }
      }
      writeDraft(config, pins);
      return true;
    } catch (error) {
      showToast(t('projects.playbookDraftFailed', { error: String(error) }), 'error');
      return false;
    }
  };

  const handleSaveYamlInline = async () => {
    if (!project || busy.current || !isYamlDirty || !yamlValidation.valid) return;
    const currentDraft = draftState?.projectId === project.id ? draftState : undefined;
    const baseConfig = currentDraft?.baseConfig ?? savedConfig;
    const pinsToSave = draftPins;
    busy.current = true;
    setIsSavingYaml(true);
    try {
      const updated = { ...project, config: yamlDraft };
      await api.projects.updateIfCurrent(project.id, updated, pinsToSave, baseConfig);
      onSaved(project.id, yamlDraft);
      setDraft(undefined);
      setConflictState(undefined);
      showToast(t('projects.playbookSaved'), 'success');
    } catch (error) {
      if (isProjectEditConflict(error)) {
        try {
          const latest = await api.projects.get(project.id);
          if (!latest) {
            showToast(t('editConflict.readFailed', { error: t('editConflict.unavailable') }), 'error');
            return;
          }
          setConflictState({ projectId: project.id, currentProject: latest, currentConfig: latest.config || '' });
          showToast(t('editConflict.detected'), 'warning');
        } catch (readError) {
          showToast(t('editConflict.readFailed', { error: String(readError) }), 'error');
        }
        return;
      }
      showToast(t('projects.playbookSaveFailed', { error: String(error) }), 'error');
    } finally {
      busy.current = false;
      setIsSavingYaml(false);
    }
  };

  const reloadEditConflict = async () => {
    if (!project || busy.current) return;
    busy.current = true;
    setIsSavingYaml(true);
    try {
      const latest = await api.projects.get(project.id);
      if (!latest) {
        showToast(t('editConflict.readFailed', { error: t('editConflict.unavailable') }), 'error');
        return;
      }
      const latestConfig = latest.config || '';
      onSaved(latest.id, latestConfig);
      setDraft(undefined);
      setConflictState(undefined);
      showToast(t('editConflict.reloaded'), 'success');
    } catch (error) {
      showToast(t('editConflict.readFailed', { error: String(error) }), 'error');
    } finally {
      busy.current = false;
      setIsSavingYaml(false);
    }
  };

  const overwriteEditConflict = async () => {
    if (!project || busy.current) return;
    const conflict = conflictState?.projectId === project.id ? conflictState : undefined;
    const currentDraft = draftState?.projectId === project.id ? draftState : undefined;
    if (!conflict || !currentDraft) return;
    busy.current = true;
    setIsSavingYaml(true);
    try {
      // Re-read and compare before overwriting so a second external change cannot be blindly replaced.
      const latest = await api.projects.get(project.id);
      if (!latest) {
        showToast(t('editConflict.readFailed', { error: t('editConflict.unavailable') }), 'error');
        return;
      }
      const latestConfig = latest.config || '';
      if (latestConfig !== conflict.currentConfig) {
        setConflictState({ projectId: project.id, currentProject: latest, currentConfig: latestConfig });
        showToast(t('editConflict.changedAgain'), 'warning');
        return;
      }
      const contents = parsePlaybookYaml(currentDraft.content);
      const pinsToSave = pinsUsedInPlaybook(contents.rawObject, currentDraft.pins);
      const updated = { ...latest, config: currentDraft.content };
      await api.projects.updateIfCurrent(latest.id, updated, pinsToSave, latestConfig);
      onSaved(latest.id, currentDraft.content);
      setDraft(undefined);
      setConflictState(undefined);
      showToast(t('projects.playbookSaved'), 'success');
    } catch (error) {
      if (isProjectEditConflict(error)) {
        try {
          const latest = await api.projects.get(project.id);
          if (!latest) throw new Error(t('editConflict.unavailable'));
          setConflictState({ projectId: project.id, currentProject: latest, currentConfig: latest.config || '' });
          showToast(t('editConflict.changedAgain'), 'warning');
        } catch (readError) {
          showToast(t('editConflict.readFailed', { error: String(readError) }), 'error');
        }
        return;
      }
      showToast(t('projects.playbookSaveFailed', { error: String(error) }), 'error');
    } finally {
      busy.current = false;
      setIsSavingYaml(false);
    }
  };

  const dismissEditConflict = () => {
    if (!busy.current) setConflictState(undefined);
  };

  const discardYamlDraft = () => {
    setDraft(undefined);
    setConflictState(undefined);
  };

  const checkYamlDraft = async () => {
    if (!yamlValidation.valid) return showToast(t('projects.yamlCheckFailed'), 'error');
    try {
      await api.projects.validateDraft('playbook', yamlDraft);
      showToast(t('projects.yamlCheckPassed'), 'success');
    } catch (error) {
      showToast(String(error), 'error');
    }
  };

  const formatYamlDraft = async () => {
    if (busy.current || !yamlValidation.valid) return;
    busy.current = true;
    setIsSavingYaml(true);
    try {
      const formatted = await api.projects.formatYaml(yamlDraft);
      if (formatted !== yamlDraft) writeDraft(formatted);
      showToast(t(formatted === yamlDraft ? 'projects.yamlAlreadyFormatted' : 'projects.yamlFormatted'), 'success');
    } catch (error) {
      showToast(t('projects.yamlFormatFailed', { error: String(error) }), 'error');
    } finally {
      busy.current = false;
      setIsSavingYaml(false);
    }
  };

  return {
    yamlDraft, yamlValidation, isYamlDirty, isSavingYaml, handleYamlChange, handleSaveYamlInline,
    checkYamlDraft, formatYamlDraft, discardYamlDraft, draftPins,
    playbookData, playIndex, selectPlay, updatePlaybookDraft, previewResult, targetPreview, previewPlaybookData,
    refreshTargetPreview: () => setTargetPreviewRevision(previous => previous + 1),
    editConflict, reloadEditConflict, overwriteEditConflict, dismissEditConflict,
  };
}
