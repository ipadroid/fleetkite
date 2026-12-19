import { useEffect, useState } from 'react';
import { api } from '../../services/api';
import { PluginDefinition, ProjectPluginCatalogue, pluginFromManifest } from './pluginSchema';

export function useProjectPluginCatalogue(projectId: number | undefined, drawerOpen: boolean, savedConfig?: string) {
  const [revision, setRevision] = useState(0);
  const [current, setCurrent] = useState<{ id: number; data: ProjectPluginCatalogue }>();
  useEffect(() => {
    if (projectId === undefined) return;
    let active = true;
    api.projects.listProjectPlugins(projectId).then(data => {
      if (active) setCurrent({ id: projectId, data });
    }).catch(error => {
      if (active) setCurrent({ id: projectId, data: { plugins: [], missing: [String(error)] } });
    });
    return () => { active = false; };
  }, [projectId, drawerOpen, savedConfig, revision]);
  const catalogue = current?.id === projectId ? current?.data : undefined;
  const versions: Record<string, PluginDefinition[]> = {};
  for (const info of catalogue?.available ?? []) {
    const definition = pluginFromManifest(info);
    (versions[definition.type] ??= []).push(definition);
  }
  return { refresh: () => setRevision(n => n + 1), versions, plugins: (catalogue?.plugins ?? []).map(pluginFromManifest), missing: catalogue?.missing ?? [] };
}
