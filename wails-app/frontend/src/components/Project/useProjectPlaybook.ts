import { useEffect, useMemo, useRef, useState } from 'react';
import { useI18n } from '../../i18n';
import { api, type Project, type TargetPreview } from '../../services/api';
import type { ConfirmDialogProps } from '../common/ConfirmDialog';
import { useToast } from '../common/Toast';
import { blockSections, dumpPlaybookYaml, editablePlays, isMapping, parsePlaybookYaml, validateYaml, type ParsedPlaybook } from './playbookParser';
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

interface DraftUpdateOptions {
  checkInventorySource?: boolean;
  confirmMessage?: string;
  pins?: Record<string, string>;
}

function pinsUsedInPlaybook(raw: unknown, choices: Record<string, string>) {
  const pins: Record<string, string> = {};
  const visited = new WeakSet<object>();
  const nestedSections = [...blockSections, 'compensate'];
  function visitTasks(tasks: unknown) {
    if (!Array.isArray(tasks) || visited.has(tasks)) return;
    visited.add(tasks);
    for (const task of tasks) {
      if (!isMapping(task)) continue;
      if (typeof task.type === 'string' && Object.prototype.hasOwnProperty.call(choices, task.type)) {
        pins[task.type] = choices[task.type];
      }
      for (const section of nestedSections) visitTasks(task[section]);
    }
  }
  for (const play of editablePlays(raw)) {
    visitTasks(play.tasks);
    visitTasks(play.handlers);
  }
  return pins;
}

export function useProjectPlaybook({ project, previewDraft, requestConfirm, onSaved }: ProjectPlaybookOptions) {
  const { t } = useI18n();
  const { showToast } = useToast();
  const projectId = project?.id;
  const savedConfig = project?.config || '';
  const [draftState, setDraft] = useState<PlaybookDraft>();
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

  const draft = draftState?.projectId === projectId && draftState?.baseConfig === savedConfig ? draftState : undefined;
  const yamlDraft = draft?.content ?? savedConfig;
  const isYamlDirty = yamlDraft !== savedConfig || Object.keys(draft?.pins ?? {}).length > 0;
  const selectedPlayIndex = selection?.projectId === projectId ? selection?.index ?? 0 : 0;
  const playbookData = useMemo(() => parsePlaybookYaml(yamlDraft, selectedPlayIndex), [yamlDraft, selectedPlayIndex]);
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
    setDraft({ projectId, baseConfig: savedConfig, content, pins: { ...draft?.pins, ...pins } });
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
    busy.current = true;
    setIsSavingYaml(true);
    try {
      const updated = { ...project, config: yamlDraft };
      const pins = draft?.pins ? pinsUsedInPlaybook(playbookData.rawObject, draft.pins) : {};
      if (Object.keys(pins).length) await api.projects.updateWithPluginPins(project.id, updated, pins);
      else await api.projects.update(project.id, updated);
      onSaved(project.id, yamlDraft);
      setDraft(undefined);
      showToast(t('projects.playbookSaved'), 'success');
    } catch (error) {
      showToast(t('projects.playbookSaveFailed', { error: String(error) }), 'error');
    } finally {
      busy.current = false;
      setIsSavingYaml(false);
    }
  };

  const checkYamlDraft = () => showToast(t(yamlValidation.valid ? 'projects.yamlCheckPassed' : 'projects.yamlCheckFailed'),
    yamlValidation.valid ? 'success' : 'error');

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
    checkYamlDraft, formatYamlDraft, discardYamlDraft: () => setDraft(undefined), draftPins: draft?.pins,
    playbookData, playIndex, selectPlay, updatePlaybookDraft, previewResult, targetPreview, previewPlaybookData,
    refreshTargetPreview: () => setTargetPreviewRevision(previous => previous + 1),
  };
}
