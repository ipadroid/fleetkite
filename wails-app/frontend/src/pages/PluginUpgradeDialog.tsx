import { useEffect, useId, useRef } from 'react';

interface UpgradeProject {
  id: number;
  name: string;
  version: string;
  digest: string;
}

export function PluginUpgradeDialog({ zh, name, version, digest, projects, approved, selected, busy, error, onSelect, onApprove, onApply, onClose }: {
  zh: boolean;
  name: string;
  version: string;
  digest: string;
  projects: UpgradeProject[];
  approved: boolean;
  selected: number[];
  busy: boolean;
  error: string;
  onSelect: (id: number, checked: boolean) => void;
  onApprove: () => void;
  onApply: () => void;
  onClose: () => void;
}) {
  const dialog = useRef<HTMLDialogElement>(null);
  const title = useId();
  useEffect(() => {
    if (!dialog.current?.open) dialog.current?.showModal();
  }, []);
  return <dialog ref={dialog} className="modal inventory-dialog plugin-approval-dialog" aria-labelledby={title}
    onClose={onClose} onCancel={event => { if (busy) event.preventDefault(); }}>
    <header className="modal-header"><h2 id={title}>{zh ? '升级项目' : 'Upgrade projects'}</h2></header>
    <div className="plugin-approval-body">
      <strong>{name} · {version}</strong>
      <code className="plugin-approval-digest">{digest}</code>
      <p>{zh ? '勾选要升级的项目。其他项目会继续使用各自锁定的版本。' : 'Select the projects to upgrade. Other projects keep their pinned versions.'}</p>
      <ul className="plugin-project-list">
        {projects.map(project => <li key={project.id}>
          <label className="plugin-upgrade-option">
            <input type="checkbox" checked={selected.includes(project.id)} disabled={busy}
              onChange={event => onSelect(project.id, event.target.checked)} />
            <span>{project.name}</span>
            <code>{project.version} · {project.digest.slice(0, 8)} → {version}</code>
          </label>
        </li>)}
      </ul>
      {!approved && <p>{zh
        ? '目标版本尚未授权：可以先将项目锁定到此版本，但授权前项目无法运行。'
        : 'The target version is not approved. You can pin projects to it now, but they cannot run until approval.'}</p>}
      <p>{zh ? '继续前会先读取每个所选项目的变更影响报告。'
        : 'A change impact report is read for every selected project before continuing.'}</p>
      {error && <p className="plugin-error" role="alert">{error}</p>}
    </div>
    <footer className="plugin-approval-footer">
      <button className="btn btn-secondary" disabled={busy} onClick={onClose}>{zh ? '关闭' : 'Close'}</button>
      {!approved && <button className="btn btn-secondary" disabled={busy} onClick={onApprove}>
        {zh ? '审查并授权新版' : 'Review and approve new version'}
      </button>}
      <button className="btn btn-primary" disabled={busy || selected.length === 0} onClick={onApply}>
        {approved
          ? zh ? `升级所选项目（${selected.length}）` : `Upgrade selected (${selected.length})`
          : zh ? `锁定所选项目（${selected.length}）` : `Pin selected (${selected.length})`}
      </button>
    </footer>
  </dialog>;
}
