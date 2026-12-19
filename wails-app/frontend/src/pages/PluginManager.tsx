import { useConfirmation } from '../components/common/useConfirmation';
import { useEffect, useState } from 'react';
import { useI18n } from '../i18n';
import { api } from '../services/api';
import type { ManagedPlugin, PluginApprovalScopes } from '../services/api';
import { PluginApprovalDialog } from './PluginApprovalDialog';
import { PluginUpgradeDialog } from './PluginUpgradeDialog';
import './PluginManager.css';

export function PluginManager() {
  const { language, t } = useI18n();
  const label = (zh: string, en: string) => language === 'zh' ? zh : en;
  const { requestConfirm, confirmation } = useConfirmation();
  const [catalogue, setCatalogue] = useState<Awaited<ReturnType<typeof api.plugins.list>>>();
  const [digest, setDigest] = useState('');
  const [targetID, setTargetID] = useState('');
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState('');
  const [status, setStatus] = useState('');
  const [approval, setApproval] = useState<{ plugin: ManagedPlugin; scopes: PluginApprovalScopes }>();

  const [upgrade, setUpgrade] = useState(false);
  const [upgradeSelected, setUpgradeSelected] = useState<number[]>([]);
  const [upgradeError, setUpgradeError] = useState('');

  async function refresh(preferred?: string) {
    const data = await api.plugins.list();
    setCatalogue(data);
    setDigest(current => data.plugins.find(entry => entry.info.sha256 === (preferred ?? current))?.info.sha256
      ?? data.plugins[0]?.info.sha256 ?? '');
    return data;
  }
  async function operate(work: () => Promise<unknown>) {
    setBusy(true);
    setError('');
    setStatus('');
    try {
      await work();
    } catch (err) {
      setError(String(err));
    } finally {
      setBusy(false);
    }
  }
  useEffect(() => { void operate(refresh); }, []);

  const active = catalogue?.plugins.find(entry => entry.info.sha256 === digest);
  const id = active?.info.name ?? '';
  const packageLabel = `${id}@${active?.info.version} (${digest.slice(0, 12)})`;
  const associated = catalogue?.projects.filter(project => project.pins?.[id]?.sha256 === digest) ?? [];
  const target = catalogue?.projects.find(project => String(project.id) === targetID);

  const upgradeProjects = (catalogue?.projects ?? []).flatMap(project => {
    const pin = project.pins?.[id];
    return pin && active?.upgradeProjects?.includes(project.id)
      ? [{ id: project.id, name: project.name, version: pin.version, digest: pin.sha256 }] : [];
  });

  async function openApproval() {
    if (!active) return;
    const scopes = await api.plugins.suggestedScopes(id, digest);
    setApproval({ plugin: active, scopes });
  }

  function openUpgrade() {
    setUpgradeSelected([]);
    setUpgradeError('');
    setUpgrade(true);
  }

  async function applyUpgrade() {
    if (!active?.approval) return;
    setBusy(true);
    setUpgradeError('');
    let upgraded = 0;
    const failed: string[] = [];
    const retry: number[] = [];
    try {
      for (const project of upgradeProjects.filter(project => upgradeSelected.includes(project.id))) {
        try {
          await api.plugins.changeProject(project.id, id, project.digest, digest);
          upgraded++;
        } catch (err) {
          failed.push(project.name + ' · ' + String(err));
          retry.push(project.id);
        }
      }
      await refresh(digest);
      setUpgradeSelected(retry);
      if (failed.length === 0) setUpgrade(false);
      else setUpgradeError(failed.join('\n'));
      setStatus(label(`已升级 ${upgraded} 个项目。`, `Upgraded ${upgraded} projects.`));
    } catch (err) {
      setUpgradeError(String(err));
    } finally {
      setBusy(false);
    }
  }

  async function install(directory: boolean) {
    const entry = await api.plugins.install(directory);
    if (!entry) return;
    const data = await refresh(entry.info.sha256);
    setTargetID('');
    const previous = data.plugins.filter(item => item.info.name === entry.info.name && item.info.sha256 !== entry.info.sha256);
    const installed = data.plugins.find(item => item.info.sha256 === entry.info.sha256);
    const count = installed?.upgradeProjects?.length ?? 0;
    if (previous.length) {
      const versions = [...new Set(previous.map(item => item.info.version))].join(', ');
      setStatus(label(
        `已安装 ${entry.info.version}。同名已安装版本：${versions}。${count ? `有 ${count} 个项目可以升级。` : ''}`,
        `Installed ${entry.info.version}. Other installed versions: ${versions}.${count ? ` ${count} projects can upgrade.` : ''}`,
      ));
    } else setStatus(label('插件已安装。', 'Plugin installed.'));
  }

  async function pin() {
    if (!target || !active) return;
    const previous = target.pins?.[id];
    if (previous && !await requestConfirm({
      title: label('切换版本', 'Switch version'),
      message: label(
        `将「${target.name}」中的 ${id} 从 ${previous.version}（${previous.sha256.slice(0, 12)}）切换到 ${active.info.version}（${digest.slice(0, 12)}）？`,
        `Switch ${id} in “${target.name}” from ${previous.version} (${previous.sha256.slice(0, 12)}) to ${active.info.version} (${digest.slice(0, 12)})?`,
      ),
      confirmLabel: label('切换版本', 'Switch version'),
    })) return;
    await operate(async () => {
      await api.plugins.changeProject(target.id, id, previous?.sha256 ?? '', digest);
      await refresh();
      setTargetID('');
      setStatus(label('项目依赖已更新。', 'Project dependency updated.'));
    });
  }

  return <main className="main-content plugin-manager">
    {confirmation}
    <header className="page-header plugin-manager-header">
      <div><h1 className="page-title">{t('nav.plugins')}</h1>
        <p className="page-subtitle">{label('管理本地插件包、执行权限和剧本项目依赖。', 'Manage local plugin packages, permissions, and playbook project dependencies.')}</p></div>
      <div className="plugin-actions">
        <button className="btn btn-secondary" disabled={busy} onClick={() => void operate(() => install(true))}>
          {label('从目录安装', 'Install from folder')}
        </button>
        <button className="btn btn-primary" disabled={busy} onClick={() => void operate(() => install(false))}>
          {label('安装 ZIP', 'Install ZIP')}
        </button>
      </div>
    </header>
    {error && <p className="plugin-error" role="alert">{error}</p>}
    {status && <p className="plugin-feedback" role="status">{status}</p>}
    {!catalogue && busy && <p role="status">{label('正在读取插件…', 'Loading plugins…')}</p>}
    {!catalogue && !busy && <button className="btn btn-secondary" onClick={() => void operate(refresh)}>{label('重新加载', 'Reload')}</button>}
    {catalogue && !catalogue.plugins.length && <section className="plugin-empty">
      <h2>{label('尚未安装插件包', 'No plugin packages installed')}</h2>
      <p>{label('选择包含 manifest.yaml 的目录，或选择离线 ZIP 包。', 'Select a folder containing manifest.yaml or an offline ZIP package.')}</p>
    </section>}
    {active && <div className="plugin-manager-grid">
      <section className="plugin-panel plugin-list" aria-label={label('已安装版本', 'Installed versions')}>
        <h2>{label('已安装版本', 'Installed versions')}</h2>
        {catalogue?.plugins.map(entry => <button type="button" key={entry.info.sha256} className="plugin-list-item"
          aria-pressed={entry.info.sha256 === digest} disabled={busy}
          onClick={() => { setDigest(entry.info.sha256); setTargetID(''); setError(''); setStatus(''); }}>
          <strong>{entry.info.manifest.title}</strong>
          <span>{entry.info.name}</span>
          <small>{entry.info.version} · {entry.info.sha256.slice(0, 12)}</small>
        </button>)}
      </section>
      <section className="plugin-panel plugin-detail" aria-label={label('插件详情', 'Plugin details')}>
        <div className="plugin-detail-heading">
          <div><h2>{active.info.manifest.title}</h2><span>{id} · {active.info.version}</span></div>
          <span className={'plugin-state' + (active.approval ? ' plugin-state-approved' : '')}>
            {active.approval ? label('已授权', 'Approved') : label('待授权', 'Approval needed')}</span>
        </div>
        <p>{active.info.description}</p>
        <div className="plugin-digest"><span>SHA-256</span><code>{digest}</code></div>
        <div className="plugin-digest">
          <span>{label('发布者指纹', 'Publisher')}</span>
          {active.info.publisher
            ? <code>{active.info.publisher}</code>
            : <span className="plugin-digest-note">{label('未签名（仍需本机审查并授权）', 'Unsigned (local approval still required)')}</span>}
        </div>
        <section className="plugin-detail-section">
          <h3>{label('执行权限', 'Runtime permissions')}</h3>
          {active.info.manifest.permissions.length ? <ul className="plugin-permissions">
            {active.info.manifest.permissions.map(permission => <li key={permission}><code>{permission}</code></li>)}
          </ul> : <p>{label('未声明主机权限。', 'No host permissions declared.')}</p>}
          {!!active.approval?.textRoots?.length && <ul className="plugin-root-list">
            {active.approval.textRoots.flatMap(({target, roots, become}) => Object.entries(roots).map(([name, path]) =>
              <li key={JSON.stringify([target, name, become])}><code>{name}</code> · {target.user}@{target.address}:{target.port}
                {become && <small>{become.method} → {become.user}</small>}
                <code>{path}</code></li>))}
          </ul>}
          {active.approval && <ul className="plugin-permissions">
            {Object.entries(active.approval.httpEndpoints ?? {}).map(([alias, endpoint]) => <li key={alias}><code>{endpoint.method} · {alias}</code></li>)}
            {active.approval.commandProfiles?.map(profile => <li key={profile}><code>{profile}</code></li>)}
          </ul>}
          <div className="plugin-actions">
            <button className="btn btn-secondary" disabled={busy} onClick={() => void operate(openApproval)}>{active.approval ? label('编辑授权', 'Edit approval') : label('审查并授权', 'Review and approve')}</button>
            {active.approval && <button className="btn btn-secondary" disabled={busy} onClick={async () => {
              if (!await requestConfirm({
                title: label('撤销授权', 'Revoke approval'),
                message: label(`撤销 ${packageLabel} 的本机执行授权？`, `Revoke local execution approval for ${packageLabel}?`),
                confirmLabel: label('撤销授权', 'Revoke approval'),
                danger: true,
              })) return;
              void operate(async () => { await api.plugins.revoke(id, digest); await refresh(); setStatus(label('已撤销授权。', 'Approval revoked.')); });
            }}>{label('撤销授权', 'Revoke approval')}</button>}
          </div>
        </section>
        <section className="plugin-detail-section">
          <h3>{label('关联的剧本项目', 'Playbook projects')}</h3>
          {upgradeProjects.length > 0 && <div className="plugin-actions plugin-upgrade-actions">
            <button className="btn btn-primary" disabled={busy} onClick={openUpgrade}>
              {label(`升级项目（${upgradeProjects.length}）`, `Upgrade projects (${upgradeProjects.length})`)}
            </button>
          </div>}
          {associated.length ? <ul className="plugin-project-list">{associated.map(project => <li key={project.id}>
            <span>{project.name}</span>
            <button className="btn btn-secondary btn-sm" disabled={busy} onClick={async () => {
              if (!await requestConfirm({
                title: label('解除关联', 'Unlink'),
                message: label(`解除「${project.name}」与 ${packageLabel} 的关联？剧本中使用此插件的任务需要调整。`,
                  `Unlink ${packageLabel} from “${project.name}”? Tasks using this plugin will need to be updated.`),
                confirmLabel: label('解除关联', 'Unlink'),
                danger: true,
              })) return;
              void operate(async () => {
                await api.plugins.changeProject(project.id, id, digest, '');
                await refresh();
                setStatus(label('已解除项目关联。', 'Project dependency removed.'));
              });
            }}>{label('解除关联', 'Unlink')}</button>
          </li>)}</ul> : <p>{label('此版本尚未关联项目。', 'This version is not linked to a project.')}</p>}
          <div className="plugin-project-picker">
            <select className="form-input" disabled={busy} aria-label={label('选择剧本项目', 'Choose playbook project')}
              value={targetID} onChange={event => setTargetID(event.target.value)}>
              <option value="">{label('选择剧本项目', 'Choose playbook project')}</option>
              {catalogue?.projects.filter(project => project.pins?.[id]?.sha256 !== digest).map(project =>
                <option key={project.id} value={project.id} disabled={!!project.lockError}>{project.name}
                  {project.lockError ? label('（锁文件不可用）', ' (lock unavailable)') :
                    project.pins?.[id] ? ' · ' + project.pins[id].version : ''}</option>)}
            </select>
            <button className="btn btn-secondary" disabled={busy || !target} onClick={() => void pin()}>
              {target?.pins?.[id] ? label('切换版本', 'Switch version') : label('关联项目', 'Link to project')}
            </button>
          </div>
        </section>
        <footer className="plugin-detail-section plugin-actions">
          <button className="btn btn-danger" disabled={busy || associated.length > 0} onClick={async () => {
            if (!await requestConfirm({
              title: label('卸载此版本', 'Uninstall version'),
              message: label(`卸载 ${packageLabel}？此版本的本机授权也将移除。`,
                `Uninstall ${packageLabel}? Its local approval will also be removed.`),
              confirmLabel: label('卸载', 'Uninstall'),
              danger: true,
            })) return;
            void operate(async () => {
              await api.plugins.uninstall(id, digest);
              await refresh();
              setTargetID('');
              setStatus(label('插件已卸载。', 'Plugin uninstalled.'));
            });
          }}>{label('卸载此版本', 'Uninstall version')}</button>
          {!!associated.length && <small>{label('请先解除项目关联或切换项目版本。', 'Unlink projects or switch their versions first.')}</small>}
        </footer>
      </section>
    </div>}
    {upgrade && active && !approval && <PluginUpgradeDialog zh={language === 'zh'} name={id}
      version={active.info.version} digest={digest} projects={upgradeProjects} approved={!!active.approval}
      selected={upgradeSelected} busy={busy} error={upgradeError}
      onSelect={(project, checked) => setUpgradeSelected(current => checked ? [...current, project] : current.filter(id => id !== project))}
      onApprove={() => {
        setUpgradeError('');
        setBusy(true);
        openApproval().catch(err => setUpgradeError(String(err))).finally(() => setBusy(false));
      }}
      onApply={() => void applyUpgrade()} onClose={() => setUpgrade(false)} />}
    {approval && <PluginApprovalDialog plugin={approval.plugin} scopes={approval.scopes} onClose={() => setApproval(undefined)}
      onSaved={async () => {
        setApproval(undefined);
        await operate(async () => { await refresh(); setStatus(label('插件授权已保存。', 'Plugin approval saved.')); });
      }} />}
  </main>;
}
