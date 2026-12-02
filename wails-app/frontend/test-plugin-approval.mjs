import assert from 'node:assert/strict';
import { newAssetScopes, pluginTextRoots, selectedPluginAssets } from './src/pages/pluginApprovalScopes.ts';

const target = (address, user = 'deploy', port = 22) => ({ address, user, port });
const hosts = [
  { id: 1, groups: [10, 20], target: target('web') },
  { id: 2, groups: [10], target: target('db') },
  { id: 3, groups: [], target: target('cache', 'operator', 2200) },
  { id: 4, groups: [20], target: target('missing-user', ''), issue: 'unresolved_ssh' },
  { id: 5, groups: [20], target: target('web') },
];
const selected = selectedPluginAssets(hosts, [1, 3], [10, 20]);
assert.deepEqual(selected.map(host => host.id), [1, 2, 3, 4, 5]);
const existing = { ...target('web'), port: '22', alias: 'test', path: '/tmp/existing' };
const scopes = newAssetScopes(selected, [existing], ' test ', ' /tmp/new ');
assert.deepEqual(scopes.map(scope => scope.address), ['db', 'cache']);
assert.equal(newAssetScopes(selected, [], 'test', '/tmp/new').length, 3);
const approved = pluginTextRoots([existing, ...scopes, { ...existing, alias: 'other', path: '/tmp/other' }]);
assert.deepEqual(approved[0].target, target('web'));
assert.equal(approved[0].roots.test, '/tmp/existing');
assert.equal(approved[0].roots.other, '/tmp/other');
assert.deepEqual(approved[2].target, target('cache', 'operator', 2200));
assert.throws(() => pluginTextRoots([existing, { ...existing, port: '022' }]), /duplicate-alias/);
assert.throws(() => pluginTextRoots([{ ...existing, port: '0' }]), /invalid-scope/);
assert.throws(() => pluginTextRoots([{ ...existing, path: 'relative' }]), /invalid-scope/);
const become = { method: 'sudo', user: 'app' };
const elevated = newAssetScopes(hosts.slice(0, 1), [existing], 'test', '/var/lib/app/fleetkite', become);
assert.equal(elevated.length, 1);
const mixed = pluginTextRoots([existing, ...elevated]);
assert.equal(mixed.length, 2);
assert.deepEqual(mixed[1].become, become);
assert.equal(mixed[1].roots.test, '/var/lib/app/fleetkite');
assert.throws(() => pluginTextRoots([{ ...existing, become: { ...become, user: 'deploy' } }]), /invalid-become/);
console.log('Asset expansion, scope deduplication, and final approval payload tests passed.');
