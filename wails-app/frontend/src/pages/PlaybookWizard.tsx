import { useState, useEffect } from 'react';
import * as yaml from 'js-yaml';
import { useI18n } from '../i18n';
import { TaskDrawer } from '../components/Project/TaskDrawer';
import { taskObject } from '../components/Project/playbookParser';
import { TaskItem } from '../components/Project/pluginSchema';
import { api } from '../services/api';
import { useToast } from '../components/common/Toast';
import '../App.css';

// ============================================================
// Types
// ============================================================

interface Group {
    id: number;
    name: string;
    vars?: string;
}

interface Host {
    id: number;
    ip: string;
    port: number;
    user: string;
    password?: string;
    key_path?: string;
    vars?: string;
    groups?: number[];
}

interface Role {
    id: number;
    name: string;
    tasks_path: string;
    vars_path: string;
}

interface Play {
    id: number;
    name: string;
    hosts: string;
    roles: string[];
    tasks: TaskItem[];
}

interface WizardData {
    projectName: string;
    projectDesc: string;
    selectedGroupIds: number[];
    selectedRoleIds: number[];
    plays: Play[];
}

function generateYAML(data: WizardData): string {
    // Desktop inventory supplies host addresses at runtime.
    return yaml.dump({ ...(data.projectDesc.trim() ? { description: data.projectDesc.trim() } : {}), plays: data.plays.map(play => ({
        name: play.name,
        hosts: play.hosts,
        ...(play.roles.length ? { roles: play.roles } : {}),
        tasks: play.tasks.map(taskObject),
    })) }, { noRefs: true, lineWidth: -1 });
}

// ============================================================
// Step 1: Project Info
// ============================================================

function StepProjectInfo({ data, onChange }: { data: WizardData; onChange: (d: Partial<WizardData>) => void }) {
    return (
        <div>
            <div style={{ marginBottom: '32px' }}>
                <h2 style={{ fontSize: '20px', fontWeight: 700, color: '#0f172a', marginBottom: '8px' }}>
                    项目信息
                </h2>
                <p style={{ color: '#64748b', fontSize: '14px' }}>
                    为您的剧本项目命名并添加描述
                </p>
            </div>
            <div className="form-group">
                <label className="form-label" htmlFor="wizard-project-name">项目名称 *</label>
                <input
                    id="wizard-project-name"
                    type="text"
                    className="form-input"
                    value={data.projectName}
                    onChange={e => onChange({ projectName: e.target.value })}
                    placeholder="Web Server Deployment"
                />
            </div>
            <div className="form-group">
                <label className="form-label" htmlFor="wizard-project-description">项目描述</label>
                <textarea
                    id="wizard-project-description"
                    className="form-input"
                    value={data.projectDesc}
                    onChange={e => onChange({ projectDesc: e.target.value })}
                    placeholder="部署 Web 应用到生产服务器"
                    rows={3}
                />
            </div>
        </div>
    );
}

// ============================================================
// Step 2: Inventory Selection
// ============================================================

function StepInventory({
    data, onChange, groups, hosts, onRefresh
}: {
    data: WizardData;
    onChange: (d: Partial<WizardData>) => void;
    groups: Group[];
    hosts: Host[];
    onRefresh: () => void;
}) {
    const [showGroupForm, setShowGroupForm] = useState(false);
    const [newGroupName, setNewGroupName] = useState('');

    const handleToggleGroup = (groupId: number) => {
        const current = data.selectedGroupIds;
        const next = current.includes(groupId) ? current.filter(id => id !== groupId) : [...current, groupId];
        onChange({ selectedGroupIds: next });
    };

    const handleCreateGroup = () => {
        if (!newGroupName.trim()) return;
        const w = window as any;
        if (w.go) {
            w.go.main.App.CreateGroup({ id: 0, name: newGroupName, vars: '' }).then(() => {
                setShowGroupForm(false);
                setNewGroupName('');
                onRefresh();
            });
        }
    };

    const hostsInGroup = (groupId: number) => {
        return hosts.filter(h => {
            if (!h.vars) return false;
            try {
                const parsed = JSON.parse(h.vars);
                return parsed.groups && parsed.groups.includes(groupId);
            } catch { return false; }
        });
    };

    return (
        <div>
            <div style={{ marginBottom: '24px', display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <div>
                    <h2 style={{ fontSize: '20px', fontWeight: 700, color: '#0f172a', marginBottom: '8px' }}>
                        🖥️ 选择主机组
                    </h2>
                    <p style={{ color: '#64748b', fontSize: '14px' }}>
                        选择要纳入此剧本的主机组，Play 的目标主机将从这里选取
                    </p>
                </div>
                <button className="btn btn-secondary btn-sm" onClick={() => setShowGroupForm(true)}>
                    + 新建分组
                </button>
            </div>

            {groups.length === 0 ? (
                <div className="empty-state" style={{ padding: '40px' }}>
                    <div className="empty-icon">📁</div>
                    <div className="empty-title">暂无主机组</div>
                    <div className="empty-description">请先在主机清单页面创建分组和主机，或在此处新建</div>
                    <button className="btn btn-primary" onClick={() => setShowGroupForm(true)}>创建第一个分组</button>
                </div>
            ) : (
                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(280px, 1fr))', gap: '16px' }}>
                    {groups.map(group => {
                        const selected = data.selectedGroupIds.includes(group.id);
                        const groupHosts = hostsInGroup(group.id);
                        return (
                            <div key={group.id} onClick={() => handleToggleGroup(group.id)}
                                style={{
                                    padding: '20px', borderRadius: '12px',
                                    border: selected ? '2px solid #3b82f6' : '2px solid #e2e8f0',
                                    background: selected ? '#eff6ff' : 'white', cursor: 'pointer', transition: 'all 0.2s',
                                }}>
                                <div style={{ display: 'flex', alignItems: 'center', gap: '12px', marginBottom: '12px' }}>
                                    <div style={{
                                        width: '36px', height: '36px', borderRadius: '8px',
                                        background: selected ? '#dbeafe' : '#f1f5f9',
                                        display: 'flex', alignItems: 'center', justifyContent: 'center', fontSize: '16px',
                                    }}>📁</div>
                                    <div>
                                        <div style={{ fontWeight: 600, color: '#1e293b' }}>{group.name}</div>
                                        <div style={{ fontSize: '12px', color: '#94a3b8' }}>{groupHosts.length} 台主机</div>
                                    </div>
                                    <div style={{ marginLeft: 'auto' }}>
                                        {selected
                                            ? <span style={{ color: '#3b82f6', fontSize: '20px' }}>✓</span>
                                            : <span style={{ color: '#cbd5e1', fontSize: '20px' }}>○</span>}
                                    </div>
                                </div>
                                {groupHosts.length > 0 && (
                                    <div style={{ display: 'flex', flexWrap: 'wrap', gap: '4px' }}>
                                        {groupHosts.slice(0, 4).map(h => (
                                            <span key={h.id} style={{
                                                background: selected ? '#bfdbfe' : '#f1f5f9',
                                                padding: '2px 8px', borderRadius: '4px',
                                                fontSize: '12px', fontFamily: 'monospace', color: '#475569',
                                            }}>{h.ip}</span>
                                        ))}
                                        {groupHosts.length > 4 && (
                                            <span style={{ fontSize: '12px', color: '#94a3b8' }}>+{groupHosts.length - 4} more</span>
                                        )}
                                    </div>
                                )}
                            </div>
                        );
                    })}
                </div>
            )}

            {data.selectedGroupIds.length > 0 && (
                <div style={{ marginTop: '16px', padding: '12px 16px', background: '#f0fdf4', borderRadius: '8px', border: '1px solid #bbf7d0' }}>
                    <span style={{ fontSize: '14px', color: '#166534' }}>
                        已选择 {data.selectedGroupIds.length} 个分组，共 {data.selectedGroupIds.reduce((sum, gid) => sum + hostsInGroup(gid).length, 0)} 台主机
                    </span>
                </div>
            )}

            {showGroupForm && (
                <div className="modal-overlay" onClick={() => setShowGroupForm(false)}>
                    <div className="modal" onClick={e => e.stopPropagation()}>
                        <div className="modal-header">
                            <h2 className="modal-title">新建主机组</h2>
                            <button className="modal-close" onClick={() => setShowGroupForm(false)}>✕</button>
                        </div>
                        <div className="form-group">
                            <label className="form-label">组名 *</label>
                            <input type="text" className="form-input" value={newGroupName} onChange={e => setNewGroupName(e.target.value)} placeholder="webservers" />
                        </div>
                        <div className="form-actions">
                            <button className="btn btn-secondary" onClick={() => setShowGroupForm(false)}>取消</button>
                            <button className="btn btn-primary" onClick={handleCreateGroup}>创建</button>
                        </div>
                    </div>
                </div>
            )}
        </div>
    );
}

// ============================================================
// Step 3: Role Selection
// ============================================================

function StepRoles({
    data, onChange, roles, onRefresh
}: {
    data: WizardData;
    onChange: (d: Partial<WizardData>) => void;
    roles: Role[];
    onRefresh: () => void;
}) {
    const [showRoleForm, setShowRoleForm] = useState(false);
    const [newRoleName, setNewRoleName] = useState('');

    const handleToggleRole = (roleId: number) => {
        const current = data.selectedRoleIds;
        const next = current.includes(roleId) ? current.filter(id => id !== roleId) : [...current, roleId];
        onChange({ selectedRoleIds: next });
    };

    const handleCreateRole = () => {
        if (!newRoleName.trim()) return;
        const w = window as any;
        if (w.go) {
            w.go.main.App.CreateRole({
                id: 0, name: newRoleName,
                tasks_path: 'roles/' + newRoleName + '/tasks/main.yml',
                vars_path: 'roles/' + newRoleName + '/vars/main.yml',
            }).then(() => { setShowRoleForm(false); setNewRoleName(''); onRefresh(); });
        }
    };

    return (
        <div>
            <div style={{ marginBottom: '24px', display: 'flex', justifyContent: 'space-between', alignItems: 'center' }}>
                <div>
                    <h2 style={{ fontSize: '20px', fontWeight: 700, color: '#0f172a', marginBottom: '8px' }}>
                        🎭 选择角色 (可选)
                    </h2>
                    <p style={{ color: '#64748b', fontSize: '14px' }}>
                        角色是可复用的任务集合，可在后续步骤中分配给 Play，也可跳过
                    </p>
                </div>
                <button className="btn btn-secondary btn-sm" onClick={() => setShowRoleForm(true)}>+ 新建角色</button>
            </div>

            {roles.length === 0 ? (
                <div className="empty-state" style={{ padding: '40px' }}>
                    <div className="empty-icon">🎭</div>
                    <div className="empty-title">暂无角色</div>
                    <div className="empty-description">角色是可选的，您可以跳过此步直接创建任务</div>
                    <button className="btn btn-secondary" onClick={() => setShowRoleForm(true)}>创建一个角色</button>
                </div>
            ) : (
                <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(280px, 1fr))', gap: '16px' }}>
                    {roles.map(role => {
                        const selected = data.selectedRoleIds.includes(role.id);
                        return (
                            <div key={role.id} onClick={() => handleToggleRole(role.id)}
                                style={{
                                    padding: '20px', borderRadius: '12px',
                                    border: selected ? '2px solid #8b5cf6' : '2px solid #e2e8f0',
                                    background: selected ? '#f5f3ff' : 'white', cursor: 'pointer', transition: 'all 0.2s',
                                }}>
                                <div style={{ display: 'flex', alignItems: 'center', gap: '12px' }}>
                                    <div style={{
                                        width: '36px', height: '36px', borderRadius: '8px',
                                        background: selected ? '#ede9fe' : '#f1f5f9',
                                        display: 'flex', alignItems: 'center', justifyContent: 'center', fontSize: '16px',
                                    }}>🎭</div>
                                    <div style={{ flex: 1 }}>
                                        <div style={{ fontWeight: 600, color: '#1e293b' }}>{role.name}</div>
                                        <div style={{ fontSize: '12px', color: '#94a3b8', fontFamily: 'monospace' }}>{role.tasks_path || '-'}</div>
                                    </div>
                                    {selected && <span style={{ color: '#8b5cf6', fontSize: '20px' }}>✓</span>}
                                </div>
                            </div>
                        );
                    })}
                </div>
            )}

            {showRoleForm && (
                <div className="modal-overlay" onClick={() => setShowRoleForm(false)}>
                    <div className="modal" onClick={e => e.stopPropagation()}>
                        <div className="modal-header">
                            <h2 className="modal-title">新建角色</h2>
                            <button className="modal-close" onClick={() => setShowRoleForm(false)}>✕</button>
                        </div>
                        <div className="form-group">
                            <label className="form-label">角色名称 *</label>
                            <input type="text" className="form-input" value={newRoleName} onChange={e => setNewRoleName(e.target.value)} placeholder="webserver" />
                            <p className="form-hint">将自动创建 roles/{newRoleName || '{name}'}/tasks/main.yml</p>
                        </div>
                        <div className="form-actions">
                            <button className="btn btn-secondary" onClick={() => setShowRoleForm(false)}>取消</button>
                            <button className="btn btn-primary" onClick={handleCreateRole}>创建</button>
                        </div>
                    </div>
                </div>
            )}
        </div>
    );
}

// ============================================================
// Step 4: Plays & Tasks
// ============================================================

function StepPlays({ data, onChange, groups, roles }: {
    data: WizardData;
    onChange: (data: Partial<WizardData>) => void;
    groups: Group[];
    roles: Role[];
}) {
    const [selection, setSelection] = useState<number | null>(null);
    const [drawer, setDrawer] = useState<{ playId: number; task: TaskItem | null } | null>(null);
    const selectedGroups = groups.filter(group => data.selectedGroupIds.includes(group.id));
    const selectedRoles = roles.filter(role => data.selectedRoleIds.includes(role.id));
    const play = data.plays.find(item => item.id === selection) || data.plays[0];
    const update = (id: number, change: Partial<Play>) =>
        onChange({ plays: data.plays.map(item => item.id === id ? { ...item, ...change } : item) });

    function moveTask(index: number, offset: number) {
        const tasks = [...play.tasks];
        const next = index + offset;
        if (next < 0 || next >= tasks.length) return;
        [tasks[next], tasks[index]] = [tasks[index], tasks[next]];
        update(play.id, { tasks });
    }

    return <section className="card" style={{ padding: 20 }}>
        <div style={{ display: 'flex', flexWrap: 'wrap', gap: 8, marginBottom: 16 }}>
            {data.plays.map((item, index) => <button type="button" className={item.id === play?.id ? 'btn btn-primary' : 'btn btn-secondary'}
                key={item.id} onClick={() => setSelection(item.id)}>{index + 1}. {item.name || 'Play'}</button>)}
            <button type="button" className="btn btn-secondary" onClick={() => {
                const id = Date.now();
                onChange({ plays: [...data.plays, { id, name: 'Play ' + (data.plays.length + 1),
                    hosts: selectedGroups[0]?.name || 'all', roles: [], tasks: [] }] });
                setSelection(id);
            }}>添加 Play</button>
        </div>
        {play && <>
            <div className="form-group">
                <label htmlFor="wizard-play-name">Play 名称</label>
                <input id="wizard-play-name" className="form-input" value={play.name} onChange={event => update(play.id, { name: event.target.value })} />
            </div>
            <div className="form-group">
                <label htmlFor="wizard-play-hosts">目标主机或分组</label>
                <input id="wizard-play-hosts" className="form-input" list="wizard-host-groups" value={play.hosts}
                    onChange={event => update(play.id, { hosts: event.target.value })} />
                <datalist id="wizard-host-groups"><option value="all" />{selectedGroups.map(group => <option key={group.id} value={group.name} />)}</datalist>
            </div>
            {selectedRoles.length > 0 && <fieldset><legend>角色</legend>
                {selectedRoles.map(role => <label key={role.id} style={{ marginRight: 16 }}>
                    <input type="checkbox" checked={play.roles.includes(role.name)} onChange={event =>
                        update(play.id, { roles: event.target.checked ? [...play.roles, role.name] : play.roles.filter(name => name !== role.name) })} /> {role.name}
                </label>)}
            </fieldset>}
            <ul style={{ paddingLeft: 20 }}>
                {play.tasks.map((task, index) => <li key={task.id} style={{ margin: '8px 0' }}>
                    <button type="button" className="btn btn-secondary btn-sm" onClick={() => setDrawer({ playId: play.id, task })}>{task.name || task.type}</button>{' '}
                    <button type="button" className="btn btn-secondary btn-sm" aria-label="上移任务" disabled={!index} onClick={() => moveTask(index, -1)}>↑</button>{' '}
                    <button type="button" className="btn btn-secondary btn-sm" aria-label="下移任务" disabled={index === play.tasks.length - 1} onClick={() => moveTask(index, 1)}>↓</button>{' '}
                    <button type="button" className="btn btn-danger btn-sm" onClick={() => update(play.id, { tasks: play.tasks.filter(item => item.id !== task.id) })}>删除</button>
                </li>)}
            </ul>
            <div style={{ display: 'flex', gap: 8 }}>
                <button type="button" className="btn btn-primary" onClick={() => setDrawer({ playId: play.id, task: null })}>添加任务</button>
                <button type="button" className="btn btn-danger" onClick={() => onChange({ plays: data.plays.filter(item => item.id !== play.id) })}>删除 Play</button>
            </div>
        </>}
        <TaskDrawer isOpen={drawer !== null} task={drawer?.task || null} onClose={() => setDrawer(null)} onSave={task => {
            const target = data.plays.find(item => item.id === drawer?.playId);
            if (!target) throw new Error('Play 已不存在');
            update(target.id, { tasks: drawer?.task ? target.tasks.map(item => item.id === task.id ? task : item) : [...target.tasks, task] });
            setDrawer(null);
        }} />
    </section>;
}

// ============================================================
// Step 5: Review & Export
// ============================================================

function StepReview({ data, groups, roles }: { data: WizardData; groups: Group[]; roles: Role[] }) {
    const [yamlPreview, setYamlPreview] = useState('');
    const [copied, setCopied] = useState(false);

    useEffect(() => {
        setYamlPreview(generateYAML(data));
    }, [data, groups, roles]);

    const handleCopy = () => {
        navigator.clipboard.writeText(yamlPreview).then(() => {
            setCopied(true);
            setTimeout(() => setCopied(false), 2000);
        });
    };

    const totalTasks = data.plays.reduce((sum, p) => sum + p.tasks.length, 0);
    const selectedGroups = groups.filter(g => data.selectedGroupIds.includes(g.id));
    const selectedRoles = roles.filter(r => data.selectedRoleIds.includes(r.id));

    return (
        <div>
            <div style={{ marginBottom: '24px' }}>
                <h2 style={{ fontSize: '20px', fontWeight: 700, color: '#0f172a', marginBottom: '8px' }}>✅ 确认与导出</h2>
                <p style={{ color: '#64748b', fontSize: '14px' }}>桌面运行时从资产管理读取主机。复制 YAML 到 CLI 使用时，请另行提供主机清单。</p>
            </div>

            <div style={{ display: 'grid', gridTemplateColumns: 'repeat(auto-fill, minmax(180px, 1fr))', gap: '16px', marginBottom: '24px' }}>
                {[
                    { icon: '📋', value: data.projectName || '-', label: '项目名称' },
                    { icon: '📁', value: selectedGroups.length, label: '主机组' },
                    { icon: '🎭', value: selectedRoles.length, label: '角色' },
                    { icon: '📜', value: data.plays.length, label: 'Plays' },
                    { icon: '⚡', value: totalTasks, label: '任务' },
                ].map((item, i) => (
                    <div key={i} className="card" style={{ padding: '16px', textAlign: 'center' }}>
                        <div style={{ fontSize: '24px', marginBottom: '8px' }}>{item.icon}</div>
                        <div style={{ fontSize: '20px', fontWeight: 700, color: '#0f172a' }}>{item.value}</div>
                        <div style={{ fontSize: '12px', color: '#94a3b8' }}>{item.label}</div>
                    </div>
                ))}
            </div>

            {data.plays.length > 0 && (
                <div className="card" style={{ marginBottom: '20px' }}>
                    <h3 style={{ fontSize: '15px', fontWeight: 600, marginBottom: '16px' }}>Play 执行顺序</h3>
                    {data.plays.map((play, idx) => (
                        <div key={play.id} style={{
                            display: 'flex', alignItems: 'center', gap: '12px',
                            padding: '12px 16px', background: '#f8fafc', borderRadius: '8px', marginBottom: '8px',
                        }}>
                            <span style={{
                                width: '28px', height: '28px', borderRadius: '50%',
                                background: '#3b82f6', color: 'white', display: 'flex',
                                alignItems: 'center', justifyContent: 'center', fontSize: '13px', fontWeight: 700,
                            }}>{idx + 1}</span>
                            <div style={{ flex: 1 }}>
                                <div style={{ fontWeight: 600, fontSize: '14px' }}>{play.name}</div>
                                <div style={{ fontSize: '12px', color: '#94a3b8' }}>
                                    hosts: {play.hosts} | {play.roles.length > 0 ? 'roles: ' + play.roles.join(', ') : 'no roles'} | {play.tasks.length} tasks
                                </div>
                            </div>
                        </div>
                    ))}
                </div>
            )}

            <div className="card">
                <div style={{ display: 'flex', justifyContent: 'space-between', alignItems: 'center', marginBottom: '16px' }}>
                    <h3 style={{ fontSize: '15px', fontWeight: 600, margin: 0 }}>YAML 预览</h3>
                    <button className="btn btn-secondary btn-sm" onClick={handleCopy}>
                        {copied ? '✓ 已复制' : '📋 复制'}
                    </button>
                </div>
                <pre style={{
                    background: '#0f172a', color: '#e2e8f0', padding: '20px',
                    borderRadius: '10px', fontSize: '13px', lineHeight: 1.6,
                    overflow: 'auto', maxHeight: '400px', fontFamily: 'monospace',
                }}>
                    {yamlPreview || '# 暂无配置内容'}
                </pre>
            </div>
        </div>
    );
}

// ============================================================
// Main Wizard Component
// ============================================================

const STEPS = [
    { id: 'info', label: '基本信息', icon: '📋' },
    { id: 'inventory', label: '主机组', icon: '🖥️' },
    { id: 'roles', label: '角色', icon: '🎭' },
    { id: 'plays', label: 'Plays & Tasks', icon: '📜' },
    { id: 'review', label: '确认导出', icon: '✅' },
];

export function PlaybookWizard({ onDone, onCancel, onDraftChange }: {
    onDone?: () => void;
    onCancel?: () => void;
    onDraftChange?: (dirty: boolean) => void;
}) {
    const { t } = useI18n();
    const [step, setStep] = useState(0);
    const [saving, setSaving] = useState(false);
    const [groups, setGroups] = useState<Group[]>([]);
    const [hosts, setHosts] = useState<Host[]>([]);
    const [roles, setRoles] = useState<Role[]>([]);
    const [data, setData] = useState<WizardData>({
        projectName: '', projectDesc: '', selectedGroupIds: [], selectedRoleIds: [], plays: [],
    });

    const { showToast } = useToast();
    const loadData = async () => {
        try {
            const [availableGroups, availableHosts, availableRoles] = await Promise.all([
                api.inventory.listGroups(), api.inventory.listHosts(), api.roles.list(),
            ]);
            setGroups(availableGroups || []);
            setHosts(availableHosts || []);
            setRoles(availableRoles || []);
        } catch (error) {
            showToast('加载资产清单与角色失败 · ' + String(error), 'error');
        }
    };

    useEffect(() => { loadData(); }, []);

    const isDirty = !!(data.projectName || data.projectDesc || data.selectedGroupIds.length || data.selectedRoleIds.length || data.plays.length);
    useEffect(() => {
        onDraftChange?.(isDirty);
        return () => onDraftChange?.(false);
    }, [isDirty, onDraftChange]);

    const updateData = (partial: Partial<WizardData>) => {
        setData(prev => ({ ...prev, ...partial }));
    };

    const canNext = () => {
        if (step === 0) return data.projectName.trim().length > 0;
        return true;
    };

    const handleSave = async () => {
        if (!data.plays.length || data.plays.some(play => !play.name.trim() || !play.hosts.trim() ||
            (!play.tasks.length && !play.roles.length))) {
            showToast('请为每个 Play 填写名称、目标及至少一项任务或角色', 'error');
            return;
        }
        setSaving(true);
        try {
            await api.projects.create({ name: data.projectName.trim(), config: generateYAML(data), inventory_id: 0 });
            onDone?.();
        } catch (err) {
            showToast('创建剧本失败 · ' + String(err), 'error');
        } finally {
            setSaving(false);
        }
    };

    const handleCancel = () => {
        if (saving) return;
        onDraftChange?.(false);
        if (onCancel) {
            onCancel();
        } else {
            onDone?.();
        }
    };

    return (
        <div className="main-content">
            <div className="page-container">
                <div className="page-header">
                    <div>
                        <h1 className="page-title">创建剧本向导</h1>
                        <p className="page-subtitle">按步骤配置 FleetKite 剧本</p>
                    </div>
                </div>

                {/* Step indicator */}
                <div style={{
                    display: 'flex', alignItems: 'center', marginBottom: '32px', padding: '20px 24px',
                    background: 'white', borderRadius: '16px', border: '1px solid #e2e8f0',
                    boxShadow: '0 1px 3px rgba(0,0,0,0.05)',
                }}>
                    {STEPS.map((s, i) => (
                        <div key={s.id} style={{ display: 'flex', alignItems: 'center', flex: 1 }}>
                            <div onClick={() => { if (i <= step) setStep(i); }}
                                style={{
                                    display: 'flex', alignItems: 'center', gap: '10px',
                                    cursor: i <= step ? 'pointer' : 'default', opacity: i <= step ? 1 : 0.4,
                                }}>
                                <div style={{
                                    width: '36px', height: '36px', borderRadius: '50%',
                                    background: i < step ? '#10b981' : i === step ? '#3b82f6' : '#e2e8f0',
                                    color: i <= step ? 'white' : '#94a3b8',
                                    display: 'flex', alignItems: 'center', justifyContent: 'center',
                                    fontSize: '14px', fontWeight: 700, transition: 'all 0.2s',
                                }}>
                                    {i < step ? '✓' : i + 1}
                                </div>
                                <div style={{
                                    fontSize: '13px', fontWeight: 600,
                                    color: i === step ? '#0f172a' : i < step ? '#059669' : '#94a3b8',
                                }}>
                                    {s.icon} {s.label}
                                </div>
                            </div>
                            {i < STEPS.length - 1 && (
                                <div style={{ flex: 1, height: '2px', margin: '0 12px', background: i < step ? '#10b981' : '#e2e8f0' }} />
                            )}
                        </div>
                    ))}
                </div>

                {/* Step content */}
                <div style={{ marginBottom: '32px' }}>
                    {step === 0 && <StepProjectInfo data={data} onChange={updateData} />}
                    {step === 1 && <StepInventory data={data} onChange={updateData} groups={groups} hosts={hosts} onRefresh={loadData} />}
                    {step === 2 && <StepRoles data={data} onChange={updateData} roles={roles} onRefresh={loadData} />}
                    {step === 3 && <StepPlays data={data} onChange={updateData} groups={groups} roles={roles} />}
                    {step === 4 && <StepReview data={data} groups={groups} roles={roles} />}
                </div>

                {/* Navigation */}
                <div style={{
                    display: 'flex', justifyContent: 'space-between', alignItems: 'center',
                    padding: '20px 24px', background: 'white', borderRadius: '16px', border: '1px solid #e2e8f0',
                }}>
                    <button type="button" className="btn btn-secondary" onClick={() => setStep(Math.max(0, step - 1))}
                        disabled={step === 0 || saving} style={{ visibility: step === 0 ? 'hidden' : 'visible' }}>
                        ← 上一步
                    </button>
                    <div style={{ fontSize: '13px', color: '#94a3b8' }}>步骤 {step + 1} / {STEPS.length}</div>
                    <div style={{ display: 'flex', alignItems: 'center', gap: '8px' }}>
                        <button type="button" className="btn btn-secondary" onClick={handleCancel} disabled={saving}>
                            {t('common.cancel')}
                        </button>
                        {step < STEPS.length - 1 ? (
                            <button type="button" className="btn btn-primary" onClick={() => setStep(step + 1)} disabled={!canNext() || saving}>下一步 →</button>
                        ) : (
                            <button type="button" className="btn btn-primary" onClick={handleSave} disabled={saving || !data.projectName.trim()}>
                                {saving ? '保存中...' : '💾 保存项目'}
                            </button>
                        )}
                    </div>
                </div>
            </div>
        </div>
    );
}
