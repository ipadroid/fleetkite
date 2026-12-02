import assert from 'assert';
import { readFileSync } from 'node:fs';
import { executionApi } from './src/services/api.ts';
import { createInitialExecutionState, reduceProgressBatch, reduceProgressEvent, replayExecutionDetails, resolveTaskCounts, subscribeExecutionProgress } from './src/services/events.ts';

console.log('Testing reduceProgressEvent...');

let state = createInitialExecutionState();
assert.strictEqual(state.status, 'idle');
assert.strictEqual(state.tasks.length, 0);
assert.strictEqual(state.diffs.length, 0);

// 1. play_start
state = reduceProgressEvent(state, {
  type: 'play_start',
  play: 'Web Setup',
});
assert.strictEqual(state.status, 'running');
assert.strictEqual(state.currentPlay, 'Web Setup');
assert.strictEqual(state.logs.length, 1);

// 2. task_start
state = reduceProgressEvent(state, {
  type: 'task_start',
  play: 'Web Setup',
  task: 'Update Nginx Conf',
  host: '192.168.1.100',
});
assert.strictEqual(state.currentTask, 'Update Nginx Conf');
assert.strictEqual(state.tasks.length, 1);
assert.strictEqual(state.tasks[0].status, 'running');
assert.strictEqual(state.hosts['192.168.1.100'].status, 'running');

// 3. task_end with changed & diff
const sampleDiff = '--- nginx.conf\n+++ nginx.conf\n@@ -1 +1 @@\n-port 80;\n+port 8080;\n';
state = reduceProgressEvent(state, {
  type: 'task_end',
  play: 'Web Setup',
  task: 'Update Nginx Conf',
  host: '192.168.1.100',
  status: 'changed',
  line: 'Nginx config reloaded',
  diff: sampleDiff,
});

assert.strictEqual(state.tasks[0].status, 'changed');
assert.strictEqual(state.stats.changed, 1);
assert.strictEqual(state.hosts['192.168.1.100'].changedCount, 1);
assert.strictEqual(state.diffs.length, 1);
assert.strictEqual(state.diffs[0].diff, sampleDiff);
assert.strictEqual(state.diffs[0].task, 'Update Nginx Conf');

// 4. host_end
state = reduceProgressEvent(state, {
  type: 'host_end',
  play: 'Web Setup',
  host: '192.168.1.100',
  status: 'ok',
});
assert.strictEqual(state.hosts['192.168.1.100'].status, 'changed');

const rolloutEvents = [
  { type: 'host_start', host: 'leader' },
  { type: 'task_start', host: 'leader', task: 'publish', task_id: 'play/0/tasks/0' },
  { type: 'task_end', host: 'leader', task: 'publish', task_id: 'play/0/tasks/0', status: 'changed' },
  { type: 'task_end', host: 'follower', task: 'publish', task_id: 'play/0/tasks/0', status: 'skipped', line: 'run_once result shared from leader' },
  { type: 'host_end', host: 'pending', status: 'stopped', line: 'Not run after an earlier batch failed' },
];
for (const result of [reduceProgressBatch(createInitialExecutionState(), rolloutEvents), replayExecutionDetails(rolloutEvents)]) {
  assert.strictEqual(result.stats.changed, 1);
  assert.strictEqual(result.tasks.find(task => task.host === 'follower').status, 'skipped');
  assert.strictEqual(result.hosts.pending.status, 'stopped');
  assert.strictEqual(result.hosts.pending.note, rolloutEvents.at(-1).line);
  assert.strictEqual(result.hosts.pending.failedCount, 0);
}

const baseline = JSON.parse(readFileSync(new URL('../../testdata/execution-outcomes.json', import.meta.url), 'utf8'));
const liveBaseline = reduceProgressBatch(createInitialExecutionState(), baseline.events);
const replayBaseline = replayExecutionDetails(baseline.events);
for (const result of [liveBaseline, replayBaseline]) {
  assert.deepEqual(result.stats, baseline.tasks);
  assert.equal(result.hosts.leader.failedCount, 1, 'rollback failures belong to their own totals');
  assert.equal(result.hosts.pending.status, 'stopped');
  assert.equal(result.hosts.pending.note, baseline.events.at(-1).line);
}
const canceled = replayExecutionDetails([
  { type: 'task_end', host: 'stopped', status: 'stopped' },
  { type: 'task_end', host: 'rollback', phase: 'compensation', status: 'stopped' },
]);
assert.equal(canceled.stats.stopped, 1);
assert.equal(canceled.stats.compensation_stopped, 1);
assert.equal(canceled.stats.failed, 0);
const incomplete = replayExecutionDetails(baseline.events.slice(0, 2));
assert.deepEqual(resolveTaskCounts(incomplete.stats, baseline.tasks), baseline.tasks);
assert.deepEqual(resolveTaskCounts(canceled.stats, undefined, { ok: 8, changed: 3, failed: 1 }),
  { ...canceled.stats, ok: 8, changed: 3, failed: 1 });
assert.equal(resolveTaskCounts({ ...canceled.stats, ok: 8 }, { ok: 0 }, { ok: 6 }).ok, 0);

const time = '2026-11-18T12:00:00Z';
const task = {host:'node1', play:'main', task:'Same name', timestamp:time};
const replay = replayExecutionDetails([
  {type:'host_start', host:'node1'}, {type:'host_start', host:'node2'},
  {...task, type:'task_start', task_id:'parent'},
  {...task, type:'task_start', task_id:'parent/block/0'},
  {...task, type:'task_end', task_id:'parent/block/0', status:'changed', diff:sampleDiff},
  {...task, type:'task_end', task_id:'parent', status:'skipped'},
  {type:'host_end', host:'node1', status:'ok'}, {type:'host_end', host:'node2', status:'failed', err:'SSH unavailable'},
]);
assert.equal(replay.tasks.length, 2);
assert.deepEqual(replay.tasks.map(item => item.status), ['skipped','changed']);
assert.equal(replay.hosts.node1.status, 'changed');
assert.equal(replay.hosts.node2.error, 'SSH unavailable');
assert.equal(replay.diffs[0].diff, sampleDiff);
assert.equal(replay.logs.length, 0);

const manyEvents = Array.from({ length: 200 }, (_, host) => Array.from({ length: 10 }, (_, task) => {
  const identity = { host: `host-${host}`, task_id: `task-${task}`, task: `Task ${task}` };
  return [{ ...identity, type: 'task_start' }, { ...identity, type: 'task_end', status: 'ok' }];
}).flat()).flat();
const initial = createInitialExecutionState();
const batch = reduceProgressBatch(initial, manyEvents);
const largeReplay = replayExecutionDetails(manyEvents);
assert.equal(initial.tasks.length, 0, 'a live batch must leave the previous state untouched');
assert.equal(batch.tasks.length, 2000);
assert.deepEqual(batch.stats, largeReplay.stats);
assert.equal(Object.keys(largeReplay.hosts).length, 200);
assert.equal(largeReplay.tasks.filter(task => task.status !== 'ok').length, 0);

console.log('✓ All reduceProgressEvent tests passed successfully!');

let listener;
let unsubscribed = false;
globalThis.window = { runtime: { EventsOnMultiple: (name, callback) => {
  assert.equal(name, 'execution:progress');
  listener = callback;
  return () => { unsubscribed = true; };
} } };
const received = [];
const stop = subscribeExecutionProgress(7, event => received.push(event));
listener({ execution_id: 1, type: 'task_end' });
listener({ execution_id: 7, type: 'task_end' });
listener({ type: 'execution_success' });
assert.deepEqual(received, [{ execution_id: 7, type: 'task_end' }]);
stop();
assert.equal(unsubscribed, true);

let launched = false;
window.go = { main: { App: { ExecuteProject: async () => { launched = true; } } } };
await assert.rejects(executionApi.executeProject(1, { check_mode: true }));
assert.equal(launched, false, 'check mode must never silently run a real execution');
delete globalThis.window;
