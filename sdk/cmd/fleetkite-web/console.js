const node = id => document.getElementById(id);
const login = node('login');
const workspace = node('workspace');
const logout = node('logout');
const select = node('projects');
const notice = node('notice');
let token = '';
let session = 0;
let runsRequest = 0;
let runsPoll;
let detailId = 0;
let detailPoll;
let detailRequest = 0;
let detailData;
let detailView = 'hosts';
const detail = node('run-detail');
const detailContent = node('detail-content');
const expandedHosts = new Set();
const expandedTasks = new Set();
const taskPageSizes = new Map();

async function request(path, options = {}) {
  const response = await fetch(path, {
    ...options,
    headers: { Authorization: `Bearer ${token}`, ...options.headers },
    cache: 'no-store',
  });
  if (!response.ok) throw new Error((await response.text()).trim());
  return response;
}

async function showRuns() {
  const id = select.value;
  const current = session;
  const requestId = ++runsRequest;
  clearTimeout(runsPoll);
  if (!id) {
    node('runs').replaceChildren();
    return;
  }
  const runs = await (await request(`/api/projects/${id}/runs`)).json();
  if (current !== session || id !== select.value || requestId !== runsRequest) return;
  node('runs').replaceChildren();
  for (const run of runs) {
    const row = node('runs').insertRow();
    const mode = typeof run.check_mode !== 'boolean' ? '—' : run.check_mode ? 'Preview' : 'Execution';
    for (const value of [`#${run.id}`, run.status, mode, new Date(run.started_at).toLocaleString()]) {
      row.insertCell().textContent = value;
    }
    const report = row.insertCell();
    report.className = 'run-actions';
    const view = document.createElement('button');
    view.textContent = 'View details';
    view.addEventListener('click', () => openDetails(run.id));
    report.append(view);
    if (run.ended_at) {
      const button = document.createElement('button');
      button.textContent = 'Download execution record';
      button.addEventListener('click', () => runAction(button, async () => {
        const body = await (await request(`/api/runs/${run.id}/report`)).blob();
        if (current !== session) return;
        const link = document.createElement('a');
        link.href = URL.createObjectURL(body);
        link.download = `fleetkite-execution-${run.id}.html`;
        link.click();
        setTimeout(() => URL.revokeObjectURL(link.href), 1000);
      }));
      report.append(button);
    }
  }
  if (!runs.length) node('runs').insertRow().insertCell().textContent = 'No executions';
  if (runs.some(run => run.status === 'running')) {
    runsPoll = setTimeout(() => runAction(null, showRuns), 2000);
  }
}

async function runAction(button, action) {
  const current = session;
  if (button) button.disabled = true;
  try {
    await action();
  } catch (error) {
    if (current === session) notice.textContent = error.message;
  } finally {
    if (button) button.disabled = false;
  }
}

login.addEventListener('submit', event => {
  event.preventDefault();
  const current = ++session;
  token = node('token').value.trim();
  node('token').value = '';
  runAction(login.querySelector('button'), async () => {
    const info = await (await request('/api/projects')).json();
    if (current !== session) return;
    select.replaceChildren(...info.projects.map(project => new Option(project.name, project.id)));
    select.disabled = !info.projects.length;
    notice.textContent = `${info.user} · ${info.role}`;
    login.hidden = true;
    workspace.hidden = logout.hidden = false;
    node('execute').hidden = info.role !== 'operator' || !info.projects.length;
    await showRuns();
  });
});

logout.addEventListener('click', () => {
  session++;
  clearTimeout(runsPoll);
  closeDetails();
  token = '';
  logout.hidden = workspace.hidden = true;
  login.hidden = false;
  notice.textContent = '';
  node('runs').replaceChildren();
  select.replaceChildren();
  node('check').checked = true;
  updateRunLabel();
});

function updateRunLabel() {
  node('run-project').textContent = node('check').checked ? 'Start preview' : 'Run selected project';
}

node('check').addEventListener('change', updateRunLabel);
select.addEventListener('change', () => { closeDetails(); void runAction(null, showRuns); });
node('refresh').addEventListener('click', event => runAction(event.currentTarget, showRuns));
node('execute').addEventListener('submit', event => {
  event.preventDefault();
  const id = select.value;
  if (!id) return;
  const current = session;
  runAction(event.submitter, async () => {
    const checkMode = node('check').checked;
    const result = await (await request(`/api/projects/${id}/runs`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ check_mode: checkMode }),
    })).json();
    if (current !== session || id !== select.value) return;
    notice.textContent = `Started ${checkMode ? 'preview' : 'execution'} #${result.id}`;
    openDetails(result.id);
    await showRuns();
  });
});

function closeDetails() {
  clearTimeout(detailPoll);
  detailRequest++;
  detailId = 0;
  detailData = undefined;
  detail.hidden = true;
  detailContent.replaceChildren();
  expandedHosts.clear();
  expandedTasks.clear();
  taskPageSizes.clear();
}

function openDetails(id) {
  closeDetails();
  detailId = id;
  detailView = 'hosts';
  detail.hidden = false;
  node('run-detail-title').textContent = `Execution #${id}`;
  node('detail-status').textContent = 'Loading execution…';
  detail.scrollIntoView({block: 'nearest'});
  void refreshDetails();
}

async function refreshDetails() {
  const id = detailId;
  const revision = ++detailRequest;
  if (!id) return;
  try {
    const data = await (await request(`/api/runs/${id}`)).json();
    if (revision !== detailRequest) return;
    detailData = data;
    renderDetails();
    if (data.Report.status === 'running') detailPoll = setTimeout(refreshDetails, 3000);
  } catch {
    if (revision !== detailRequest) return;
    const retry = detailData?.Report.status === 'running';
    node('detail-status').textContent = retry ? 'Refresh failed. Retrying…' : 'Execution details could not be loaded. Close and reopen to retry.';
    if (retry) detailPoll = setTimeout(refreshDetails, 3000);
  }
}

function detailElement(tag, text, className) {
  const element = document.createElement(tag);
  if (text) element.textContent = text;
  if (className) element.className = className;
  return element;
}

function hostLabel(summary) {
  return summary.name ? `${summary.name} · ${summary.ip}` : summary.ip;
}

function taskDetail(task, view) {
  const item = detailElement('details', '', 'detail-task');
  const key = `${view}:${task.Anchor}`;
  const status = task.status || (task.type === 'task_start' ? 'running' : 'pending');
  item.open = expandedTasks.has(key);
  item.addEventListener('toggle', () => {
    if (!item.isConnected) return;
    if (item.open) expandedTasks.add(key);
    else expandedTasks.delete(key);
  });
  item.append(detailElement('summary', `[${status.toUpperCase()}] ${task.task} · ${task.Ended || task.Started || ''}`));
  if (task.play) item.append(detailElement('p', task.play));
  if (task.err) item.append(detailElement('pre', task.err, 'detail-error'));
  if (task.line) item.append(detailElement('pre', task.line));
  if (task.diff) item.append(detailElement('pre', task.diff));
  return item;
}

function renderDetails() {
  if (!detailData) return;
  const data = detailData;
  const previousLog = detailContent.querySelector('.detail-log');
  const atEnd = !previousLog || previousLog.scrollTop + previousLog.clientHeight >= previousLog.scrollHeight - 5;
  const logTop = previousLog?.scrollTop || 0;
  node('run-detail-title').textContent = `${data.Project} · #${data.ID}`;
  node('detail-status').textContent = [data.Report.status, data.Started, data.Duration,
    data.Partial ? 'Progress may still be incomplete' : '', data.Truncated ? 'Retained task data was truncated' : ''].filter(Boolean).join(' · ');
  for (const button of detail.querySelectorAll('[data-view]')) {
    button.setAttribute('aria-pressed', String(button.dataset.view === detailView));
  }
  detailContent.replaceChildren();
  if (detailView === 'log') {
    const log = detailElement('pre', data.Log || (data.LogUnavailable ? 'The saved log is unavailable.' : 'No saved log yet.'), 'detail-log');
    detailContent.append(log);
    log.scrollTop = atEnd ? log.scrollHeight : logTop;
  } else if (detailView === 'failures') {
    const failures = data.Failures || [];
    if (!failures.length) detailContent.append(detailElement('p', 'No saved failure events.'));
    if (failures.length && data.Report.status === 'success') {
      detailContent.append(detailElement('p', 'The execution succeeded. The playbook handled the failure events below.'));
    }
    for (const entry of failures) {
      const task = taskDetail(entry.Task, 'failures');
      task.firstElementChild.append(' · ' + entry.Host);
      detailContent.append(task);
    }
  } else {
    const hosts = data.Hosts || [];
    if (!hosts.length) detailContent.append(detailElement('p', 'Waiting for host progress.'));
    for (const host of hosts) {
      const summary = host.Summary;
      const key = String(summary.asset_id || [summary.ip, summary.port, summary.user]);
      const tasks = host.Tasks || [];
      const card = detailElement('details', '', 'detail-host');
      card.open = expandedHosts.has(key);
      card.append(detailElement('summary', `${hostLabel(summary)} · ${summary.status || 'pending'} · ${tasks.length} tasks`));
      const body = detailElement('div', '', 'detail-host-body');
      function showTasks() {
        body.replaceChildren();
        const limit = taskPageSizes.get(key) || 40;
        for (const error of summary.errors || []) body.append(detailElement('pre', error.error, 'detail-error'));
        if (!tasks.length) body.append(detailElement('p', 'No saved tasks yet.'));
        for (const task of tasks.slice(-limit)) body.append(taskDetail(task, 'hosts'));
        if (tasks.length > limit) {
          const more = detailElement('button', 'Show earlier tasks');
          more.addEventListener('click', () => { taskPageSizes.set(key, limit + 40); showTasks(); });
          body.append(more);
        }
      }
      card.append(body);
      if (card.open) showTasks();
      card.addEventListener('toggle', () => {
        if (!card.isConnected) return;
        if (card.open) { expandedHosts.add(key); if (!body.hasChildNodes()) showTasks(); }
        else { expandedHosts.delete(key); body.replaceChildren(); }
      });
      detailContent.append(card);
    }
  }
}

node('detail-close').addEventListener('click', closeDetails);
for (const button of detail.querySelectorAll('[data-view]')) {
  button.addEventListener('click', () => {
    detailView = button.dataset.view;
    renderDetails();
  });
}
