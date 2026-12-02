const labels = {
  zh: {
    title: '核心对象与关系', inventory: '主机清单 Inventory', playbook: '剧本 Playbook', play: '执行阶段 Play',
    roles: '角色 Roles（可选）', tasks: '任务 Tasks', handlers: '事件处理器 Handlers', compensation: '补偿栈 Compensate',
    notify: 'changed + notify', rollback: '成功 + compensate',
    description: '主机清单进入剧本，剧本包含执行阶段；执行阶段包含角色与任务，角色包含任务。任务可以通知事件处理器或登记补偿动作。',
  },
  en: {
    title: 'Core objects and relationships', inventory: 'Inventory', playbook: 'Playbook', play: 'Play',
    roles: 'Roles (optional)', tasks: 'Tasks', handlers: 'Handlers', compensation: 'Compensation stack',
    notify: 'changed + notify', rollback: 'success + compensate',
    description: 'Inventory feeds a playbook, which contains plays. Plays contain roles and tasks; roles contain tasks. Tasks can notify handlers or register compensation.',
  },
};

export function ConceptsDiagram({ lang }: { lang: 'zh' | 'en' }) {
  const t = labels[lang];
  const boxes = [
    [280, 12, t.inventory], [280, 92, t.playbook], [280, 172, t.play],
    [40, 272, t.roles], [280, 372, t.tasks], [40, 492, t.handlers], [520, 492, t.compensation],
  ] as const;
  return (
    <figure className="my-6 overflow-x-auto rounded-xl border bg-fd-card p-4">
      <svg viewBox="0 0 800 560" className="mx-auto w-full min-w-[540px] max-w-[800px]" role="img" aria-labelledby={`concepts-title-${lang} concepts-desc-${lang}`}>
        <title id={`concepts-title-${lang}`}>{t.title}</title><desc id={`concepts-desc-${lang}`}>{t.description}</desc>
        <defs><marker id={`arrow-${lang}`} markerWidth="8" markerHeight="8" refX="7" refY="4" orient="auto"><path d="M0 0 L8 4 L0 8 Z" fill="currentColor" /></marker></defs>
        <g fill="none" stroke="currentColor" strokeWidth="2" markerEnd={`url(#arrow-${lang})`}>
          <path d="M400 62 V92 M400 142 V172 M350 222 L200 272 M400 222 V372 M160 322 V397 H280 M340 422 L160 492 M460 422 L640 492" />
        </g>
        {boxes.map(([x,y,text]) => <g key={text}><rect x={x} y={y} width="240" height="50" rx="10" fill="var(--color-fd-background)" stroke="currentColor" strokeWidth="2" /><text x={x+120} y={y+31} textAnchor="middle" fill="currentColor" fontSize="17" fontWeight="600">{text}</text></g>)}
        <text x="108" y="457" fill="currentColor" fontSize="14">{t.notify}</text><text x="535" y="457" fill="currentColor" fontSize="14">{t.rollback}</text>
      </svg>
    </figure>
  );
}
