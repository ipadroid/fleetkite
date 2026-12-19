import assert from 'node:assert/strict';
import { parseGroupVariables, parseVariableValue, formatVariableValue } from './src/components/common/variableValues.ts';
import * as yaml from 'js-yaml';
import { readFileSync, readdirSync } from 'node:fs';
import { spawnSync } from 'node:child_process';
import { selectedVersion, taskControlLabels, PLUGIN_DEFINITIONS, getPluginByType, previewTaskArguments, pluginFromManifest } from './src/components/Project/pluginSchema.ts';
import { pinsUsedInPlaybook, visualYamlError, loadEditableYaml, parsePlaybookYaml, dumpPlaybookYaml, parseTasksYaml, dumpTasksYaml, validatePlaybookYaml, parseTaskArguments, normalizeTask, taskObject, readBlockTasks, writeBlockTask } from './src/components/Project/playbookParser.ts';

const choices = { 'qa/tool': 'old', 'qa/other': 'new' };
const draftDoc = parsePlaybookYaml(`
plays:
  - hosts: all
    tasks:
      - block: [{type: debug}]
        compensate: [{type: qa/tool}]
  - hosts: all
    handlers: [{type: qa/other}]
`).rawObject;
assert.deepEqual(pinsUsedInPlaybook(draftDoc, choices), choices);
draftDoc.plays[0].tasks = [];
assert.deepEqual(pinsUsedInPlaybook(draftDoc, choices), { 'qa/other': 'new' });
draftDoc.plays[1].handlers = [];
assert.deepEqual(pinsUsedInPlaybook(draftDoc, choices), {});
assert.deepEqual(pinsUsedInPlaybook({ tasks: [{ type: 'qa/tool' }] }, choices), { 'qa/tool': 'old' });
assert.deepEqual(pinsUsedInPlaybook(undefined, choices), {});

const groupVariables = { port: 8080, enabled: false, label: 'true', id: '0102', multiline: 'one\ntwo', tags: ['web'], options: { retries: 2 }, empty: null };
const groupJSON = JSON.stringify(groupVariables);
assert.deepEqual(parseGroupVariables(groupJSON), groupVariables);
assert.deepEqual(parseGroupVariables(JSON.stringify(groupJSON)), groupVariables);
assert.throws(() => parseGroupVariables('[1, 2]'));
assert.throws(() => parseGroupVariables('port: 8080'));
for (const value of Object.values(groupVariables)) {
  assert.deepEqual(parseVariableValue(formatVariableValue(value)), value);
}

const source = {
  global: { become: true, default_user: 'admin' },
  concurrency: 9,
  servers: [{ ip: '127.0.0.1' }],
  inventory: { web: { hosts: { '127.0.0.1': { port: 2222, custom: 'retained' } }, vars: { env: 'prod' }, extension: true } },
  plays: [
    { name: 'first', hosts: 'web', serial: [1, '50%'], handlers: [{ name: 'restart', type: 'service', args: { name: 'app' } }], extension: { untouched: true }, tasks: [
      { name: 'poll', type: 'shell', args: { command: 'status' }, until: 'result.rc == 0', retries: 4, when: ['a == true', 'b == true'], loop: '{{items}}', no_log: true, diff: false, become_password: 'private', async: 10, poll: 1 },
      { name: 'block', block: [{ name: 'nested', type: 'debug', args: { msg: 'retained' } }], rescue: [{ type: 'debug' }] }
    ] },
    { name: 'second', hosts: 'all', tasks: [{ type: 'debug', args: { msg: 'second' } }] }
  ],
};
const parsed = parsePlaybookYaml(yaml.dump(source));
parsed.tasks[0].name = 'edited';
const result = yaml.load(dumpPlaybookYaml(parsed));
assert.deepEqual(result.global, source.global);
assert.deepEqual(result.servers, source.servers);
assert.deepEqual(result.inventory, source.inventory);
assert.deepEqual(result.plays[1], source.plays[1]);
assert.deepEqual(result.plays[0].serial, source.plays[0].serial);
assert.deepEqual(result.plays[0].handlers, source.plays[0].handlers);
assert.deepEqual(result.plays[0].extension, source.plays[0].extension);
for (const key of ['until','when','loop','no_log','diff','become_password','async','poll']) assert.deepEqual(result.plays[0].tasks[0][key], source.plays[0].tasks[0][key], key);
assert.equal(result.plays[0].tasks[0].name, 'edited');
assert.equal(result.plays[0].tasks[0].args.until, undefined);
assert.deepEqual(result.plays[0].tasks[1].block, source.plays[0].tasks[1].block);
const again = yaml.load(dumpPlaybookYaml(parsePlaybookYaml(yaml.dump(result))));
assert.deepEqual(again, result, 'repeated save must be stable');
const arrayResult = yaml.load(dumpPlaybookYaml(parsePlaybookYaml(yaml.dump(source.plays))));
assert.equal(arrayResult.plays.length, 2);
const role = yaml.load(dumpTasksYaml(parseTasksYaml(yaml.dump(source.plays[0].tasks))));
assert.equal(role[0].until, 'result.rc == 0');
assert.deepEqual(role[1].block, source.plays[0].tasks[1].block);

const inner = normalizeTask({ name: 'inner', block: [{type: 'debug', args: {msg: 'one'}}], when: ['x', 'y'] });
const timed = normalizeTask({ type: 'shell', args: { command: 'true' }, timeout: 5, run_once: true });
assert.equal(taskObject(timed).timeout, 5);
assert.equal(taskObject({ ...timed, timeout: '500ms' }).timeout, '500ms');
assert.equal(taskObject(timed).run_once, true);
const outer = normalizeTask({ name: 'outer', block: [taskObject(inner)], always: [], no_log: true, extension: {meta: 2} });
const children = readBlockTasks(outer);
children.rescue = [normalizeTask({ type: 'fail', args: {msg: 'recovery failed'} })];
const innerChildren = readBlockTasks(children.block[0]);
innerChildren.block.push(normalizeTask({ type: 'debug', args: {msg: 'two'} }));
innerChildren.block.reverse();
children.block[0] = writeBlockTask(children.block[0], 'inner edited', innerChildren);
const editedBlock = taskObject(writeBlockTask(outer, 'outer edited', children));
assert.equal(editedBlock.type, undefined);
assert.equal(editedBlock.no_log, true);
assert.deepEqual(editedBlock.extension, {meta: 2});
assert.deepEqual(editedBlock.always, []);
assert.deepEqual(editedBlock.block[0].when, ['x', 'y']);
assert.deepEqual(editedBlock.block[0].block.map(task => task.args.msg), ['two', 'one']);
assert.equal(editedBlock.rescue[0].type, 'fail');
console.log('Playbook and role round-trip regression tests passed');

assert.throws(() => dumpPlaybookYaml(parsePlaybookYaml('plays: [')), 'invalid YAML must not be overwritten');
assert.throws(() => dumpPlaybookYaml(parsePlaybookYaml('plain scalar')), 'scalar must not be overwritten');

const document = {
  roles: ['global-role'],
  vars: { shared: 'only-global' },
  plays: [
    { name: 'first', hosts: 'web', vars: { marker: 'first' }, tasks: [{ type: 'service', args: { name: 'nginx', enabled: false } }] },
    { name: 'second', hosts: 'db', vars: { marker: 'second' }, tasks: [
      { type: 'stat', args: { path: '/tmp/probe', follow: false }, extension: { value: true } },
      { name: 'cleanup', block: [{ type: 'debug', args: { msg: 'a' } }], always: [{ type: 'debug', args: { msg: 'b' } }] },
    ] },
  ],
  inventory: { db: { hosts: { '192.0.2.3': { port: 2222 } } } },
};
const second = parsePlaybookYaml(yaml.dump(document), 1);
assert.deepEqual(second.globalVars, { shared: 'only-global' });
assert.deepEqual(second.vars, { marker: 'second' });
assert.deepEqual(second.roles, []);
assert.deepEqual(second.inventory.db.hosts, ['192.0.2.3']);
second.tasks[0].name = 'Check the file';
const updated = yaml.load(dumpPlaybookYaml(second));
assert.deepEqual(updated.plays[0], document.plays[0], 'editing a different play must preserve service and fields');
assert.deepEqual(updated.plays[1].tasks[1], document.plays[1].tasks[1], 'block must not acquire a synthetic shell/type');
assert.deepEqual(updated.plays[1].tasks[0].args, document.plays[1].tasks[0].args);
assert.deepEqual(updated.plays[1].tasks[0].extension, document.plays[1].tasks[0].extension);
assert.deepEqual(updated.vars, document.vars);
assert.deepEqual(updated.roles, document.roles);
assert.equal(updated.plays[1].vars.shared, undefined);
const scoped = parsePlaybookYaml(yaml.dump({
  ...document,
  inventory: { all: { vars: { marker: 'inventory' } }, ...document.inventory },
}), 1);
scoped.globalVars = { marker: 'global', enabled: false, nested: { count: 2 } };
scoped.vars = { marker: 'local' };
const scopedYaml = dumpPlaybookYaml(scoped);
const scopedDocument = yaml.load(scopedYaml);
assert.deepEqual(scopedDocument.vars, scoped.globalVars);
assert.deepEqual(scopedDocument.plays[1].vars, scoped.vars);
assert.deepEqual(scopedDocument.plays[0], document.plays[0]);
assert.deepEqual(scopedDocument.inventory.all.vars, { marker: 'inventory' });
assert.deepEqual(parsePlaybookYaml(scopedYaml).globalVars, scoped.globalVars);
assert.deepEqual(parsePlaybookYaml(scopedYaml).vars, document.plays[0].vars);
const clearedScopes = yaml.load(dumpPlaybookYaml({ ...scoped, globalVars: {}, vars: {} }));
assert.deepEqual(clearedScopes.vars, {});
assert.deepEqual(clearedScopes.plays[1].vars, {});
const flatVars = parsePlaybookYaml('hosts: all\nvars: {enabled: true}\ntasks: []\n');
assert.deepEqual(flatVars.globalVars, { enabled: true });
assert.deepEqual(flatVars.vars, {});
const editedFlatVars = yaml.load(dumpPlaybookYaml({ ...flatVars, vars: { enabled: false } }));
assert.deepEqual(editedFlatVars.vars, { enabled: true });
assert.deepEqual(editedFlatVars.plays[0].vars, { enabled: false });
assert.deepEqual(parsePlaybookYaml('- hosts: all\n  vars: {enabled: true}\n').globalVars, {});
assert.deepEqual(parsePlaybookYaml('- hosts: all\n  vars: {enabled: true}\n').vars, { enabled: true });
assert.deepEqual(parseTasksYaml('# Draft role tasks\n'), []);
assert.throws(() => parseTasksYaml('arbitrary: mapping'));
assert.throws(() => parseTasksYaml('[]\n---\n[]'));
assert.throws(() => parseTasksYaml('- scalar'));
assert.equal(validatePlaybookYaml('plays: false').valid, false);
assert.equal(validatePlaybookYaml('plays: [null]').valid, false);

// gather_facts 双向解析与干净序列化回归测试
const defaultFactsDoc = { plays: [{ name: 'clean', hosts: 'all', tasks: [{ type: 'debug', args: { msg: 'ok' } }] }] };
const parsedDefaultFacts = parsePlaybookYaml(yaml.dump(defaultFactsDoc));
assert.equal(parsedDefaultFacts.gatherFacts, true);
const dumpedDefaultFacts = yaml.load(dumpPlaybookYaml(parsedDefaultFacts));
assert.equal('gather_facts' in dumpedDefaultFacts.plays[0], false, 'unmodified default gather_facts must not pollute YAML');

parsedDefaultFacts.gatherFacts = false;
const dumpedDisabledFacts = yaml.load(dumpPlaybookYaml(parsedDefaultFacts));
assert.equal(dumpedDisabledFacts.plays[0].gather_facts, false);

const explicitFactsDoc = { plays: [{ name: 'explicit', hosts: 'all', gather_facts: false, tasks: [] }] };
const parsedExplicitFacts = parsePlaybookYaml(yaml.dump(explicitFactsDoc));
assert.equal(parsedExplicitFacts.gatherFacts, false);
parsedExplicitFacts.gatherFacts = true;
const dumpedReenabledFacts = yaml.load(dumpPlaybookYaml(parsedExplicitFacts));
assert.equal(dumpedReenabledFacts.plays[0].gather_facts, true);

const flatFactsDoc = { name: 'flat', hosts: 'all', gather_facts: false, tasks: [] };
const parsedFlatFacts = parsePlaybookYaml(yaml.dump(flatFactsDoc));
assert.equal(parsedFlatFacts.gatherFacts, false);
const dumpedFlatFacts = yaml.load(dumpPlaybookYaml(parsedFlatFacts));
assert.deepEqual(dumpedFlatFacts, flatFactsDoc);
for (const tasks of [undefined, [{ name: 'one', type: 'debug' }]]) {
  const flat = { roles: ['common'], handlers: [{ type: 'debug' }], ...(tasks ? { tasks } : {}) };
  const edit = parsePlaybookYaml(yaml.dump(flat));
  assert.deepEqual(edit.roles, ['common']);
  if (tasks) edit.tasks[0].name = 'edited';
  const saved = yaml.load(dumpPlaybookYaml(edit));
  assert.deepEqual(saved.roles, flat.roles);
  assert.equal(saved.plays, undefined);
  assert.deepEqual(saved.handlers, flat.handlers);
  const migrated = yaml.load(dumpPlaybookYaml({ ...edit, vars: { port: 22 } }));
  assert.equal(migrated.roles, undefined);
  assert.deepEqual(migrated.plays[0].roles, flat.roles);
  assert.deepEqual(migrated.handlers, flat.handlers);
  if (tasks) assert.equal(migrated.plays[0].tasks[0].name, 'edited');
}
for (const token of ['0123', '9007199254740993', '22.0', '.inf', '.nan', '2026-12-20', '!!str 22']) {
  const text = 'servers: [{ip: 192.0.2.1, port: ' + token + '}]';
  assert.equal(validatePlaybookYaml(text).valid, true);
  assert.throws(() => dumpPlaybookYaml(parsePlaybookYaml(text)), /YAML/);
  assert.throws(() => loadEditableYaml('- type: set_fact\n  args: {val: ' + token + '}'), /YAML/);
}
assert.equal(visualYamlError('mode: "0644"\nmsg: |\n  22.0\n# 0123'), undefined);
assert.equal(validatePlaybookYaml('gather_facts: "false"').valid, false);
const controlled = normalizeTask({type:'debug', become:false, ignore_errors:false, run_once:false,
  when: [['a','b'], 'c'], until:false, retries:3, poll:0});
assert.equal(controlled.when, '((a) && (b)) && (c)');
assert.deepEqual(taskControlLabels(controlled), ['become=false', 'run_once=false','ignore_errors=false','poll=0','retries=3','until=false']);
assert.deepEqual(taskObject(controlled).when, [['a','b'], 'c']);

const pluginDir = new URL('../../plugins/', import.meta.url);
const registered = readdirSync(pluginDir).filter(name => name.endsWith('.go') && !name.endsWith('_test.go')).flatMap(name =>
  [...readFileSync(new URL(name, pluginDir), 'utf8').matchAll(/func \([^)]*\) Name\(\) string\s*\{\s*return "([^"]+)"/g)].map(match => match[1]));
assert.equal(registered.length, 27);
assert.deepEqual(PLUGIN_DEFINITIONS.filter(plugin => !plugin.special).map(plugin => plugin.type).sort(), registered.sort());

const inputs = {
  shell: { command: 'printf ok', expect_pairs: '[{prompt: "Continue?", answer: "yes"}]' },
  async_status: { jid: 'fleetkite_async_1700000000000000000' },
  expect: { command: 'dialog', responses: '{"Continue?": "yes"}', timeout: '3' },
  assert: { that: '["probe.rc == 0", "true"]', quiet: 'false' },
  debug: { msg: 'hello' },
  fail: { msg: 'fixture' },
  set_fact: { args: 'replicas: 2\nenabled: false\nnote: "02"' },
  setup: {},
  service: { name: 'nginx', enabled: 'false' },
  systemd: { name: 'nginx', daemon_reload: 'true' },
  user: { name: 'deploy', uid: '1000', groups: '["wheel"]', remove: 'false' },
  cron: { name: 'backup', state: 'absent' },
  wait_for: { port: '22', timeout: '5' },
  apt: { name: 'bash', state: 'present' },
  yum: { name: 'bash', update_cache: 'no' },
  dnf: { name: 'bash', update_cache: 'yes' },
  http: { url: 'http://127.0.0.1:8000/healthz', location: 'target', status_code: '200', body_format: 'json' },
  file: { path: '/tmp/fixture', state: 'touch', mode: '0640' },
  stat: { path: '/tmp/fixture', get_checksum: 'true' },
  lineinfile: { path: '/tmp/fixture', regexp: '^limit=', state: 'absent' },
  transfer_file: { local_path: 'local', remote_path: '/tmp/fixture' },
  template: { src: 'fixture.tpl', dest: '/tmp/fixture' },
  unarchive: { src: 'artifact.tgz', dest: '/tmp/fixture', remote_src: 'false' },
  get_url: { url: 'https://example.test/file', dest: '/tmp/fixture', headers: '{Authorization: synthetic-value}' },
  git: { repo: 'https://example.test/git', dest: '/tmp/repo' },
  docker: { name: 'fixture', image: 'redis', ports: '["6380:6379"]', env: '{APP_ENV: prod}' },
  podman: { name: 'fixture', state: 'absent' },
  include_tasks: { file: 'tasks.yml' },
  include_vars: { file: 'vars.yml' },
  include_role: { name: 'common', tasks_from: 'install.yml', vars_from: 'prod.yml' },
};
const externalPlugin = pluginFromManifest({
  name: 'demo/sample', description: 'Fixture',
  manifest: { title: 'Sample', argsSchema: {
    required: ['count', 'text'],
    properties: {
      count: { type: 'integer' },
      text: { type: 'string', 'x-ui': { widget: 'textarea' } },
      secretText: { type: 'string', 'x-sensitive': true },
    },
  } },
});
const external = parseTaskArguments(externalPlugin, {}, { count: '{{ count }}', text: '', secretText: 'fixture-secret' }, true);
assert.deepEqual(external, { count: '{{ count }}', text: '', secretText: 'fixture-secret' });
assert.equal(externalPlugin.args.find(arg => arg.key === 'secretText').type, 'password');
assert(!previewTaskArguments({ action_args: external }, externalPlugin).includes('fixture-secret'));
assert.equal(pluginFromManifest({
  name: 'demo/compound', description: 'Fixture',
  manifest: { title: 'Compound', argsSchema: { properties: { unrestricted: true } } },
}).yamlOnly, true);

const tasks = PLUGIN_DEFINITIONS.map(plugin => taskObject({
  id: plugin.type, name: plugin.type, type: plugin.type,
  action_args: parseTaskArguments(plugin, {}, inputs[plugin.type], true),
}));
const fixtures = Object.fromEntries(tasks.map(task => [task.type, task.args]));
assert.equal(fixtures.wait_for.port, 22);
assert.equal(fixtures.http.status_code, 200);
assert.equal(fixtures.service.enabled, false);
assert.equal(fixtures.file.mode, '0640');
assert.deepEqual(fixtures.set_fact, { replicas: 2, enabled: false, note: '02' });
assert.deepEqual(fixtures.docker.ports, ['6380:6379']);
assert.deepEqual(fixtures.expect.responses, { 'Continue?': 'yes' });
assert.deepEqual(fixtures.assert.that, ['probe.rc == 0', 'true']);
assert.deepEqual(fixtures.include_role, { name: 'common', tasks_from: 'install.yml', vars_from: 'prod.yml' });
assert.equal(getPluginByType('include_role')?.special, true);
assert.doesNotMatch(previewTaskArguments(normalizeTask(tasks.find(task => task.type === 'get_url'))), /synthetic-value/);
assert.throws(() => parseTaskArguments(getPluginByType('expect'), {}, { ...inputs.expect, responses: 'bad' }, true));
assert.throws(() => parseTaskArguments(getPluginByType('wait_for'), {}, { port: '22.5' }, true));
assert.throws(() => parseTaskArguments(getPluginByType('docker'), {}, { name: 'test' }, true));
const editedArgs = (type, draft) => parseTaskArguments(getPluginByType(type), {}, draft, true);
for (const type of ['docker','podman']) {
  assert.equal(editedArgs(type, {name:'app', state:'stopped'}).image, undefined);
  assert.equal(editedArgs(type, {name:'app',state:'{{ state }}',ports:'{{ ports }}'}).ports, '{{ ports }}');
}
assert.deepEqual(editedArgs('systemd',{daemon_reload:'true'}), {daemon_reload:true});
assert.throws(() => editedArgs('systemd',{daemon_reload:'true', enabled:'false'}));
assert.equal(editedArgs('cron',{name:'test',state:'{{ state }}'}).job, undefined);
for (const enabled of ['yes', 'NO', '{{ flag }}']) {
  assert.equal(editedArgs('service',{name:'demo', enabled}).enabled, enabled);
}
assert.throws(() => editedArgs('service',{name:'demo', enabled:'invalid'}));
assert.equal(editedArgs('debug',{msg:'   '}).msg, '   ');
assert.equal(editedArgs('wait_for',{port:'{{ port }}'}).port, '{{ port }}');
assert.equal(editedArgs('assert',{that:'[1, 2].size() == 2'}).that, '[1, 2].size() == 2');
assert.deepEqual(editedArgs('http',{url:'https://example.invalid',method:'POST',status_code:'[200,204]',json_body:'[1, 2]',timeout:'{{ secs }}'}),
  {url:'https://example.invalid',method:'POST',status_code:[200,204],json_body:[1,2],timeout:'{{ secs }}'});
assert.equal(editedArgs('get_url',{...inputs.get_url,headers:'X-Foo: 123'}).headers,'X-Foo: 123');
assert.equal(editedArgs('fail',{when:'false'}).when, 'false');
assert.equal(editedArgs('template',{...inputs.template,owner:'abc',group:'staff'}).group, 'staff');
const secret = 'REDACTION_SENTINEL';
const manifest = properties => pluginFromManifest({name:'acme/test',manifest:{title:'Test',argsSchema:{properties}}});
const nested = manifest({entries:{type:'array', items:{type:'object',properties:{
  opaque:{type:'string','x-sensitive':true},value:{type:'string'}}}}});
const sample = normalizeTask({type:'acme/test',args:{entries:[{opaque:secret,value:'public'}]}});
assert.doesNotMatch(previewTaskArguments(sample, nested), /REDACTION_SENTINEL/);
assert.match(previewTaskArguments(sample, nested), /public/);
assert.doesNotMatch(previewTaskArguments(sample), /REDACTION_SENTINEL/);
assert.doesNotMatch(previewTaskArguments(normalizeTask({type:'set_fact',args:{cfg:{password:secret}}})), /REDACTION_SENTINEL/);
const complex = manifest({items:{type:'array',items:{type:'object',oneOf:[{}],properties:{a:{type:'number'}}}}});
assert.equal(complex.args[0].itemFields, undefined);
const hidden = manifest({cfg:{type:'object','x-sensitive':true}});
assert.equal(hidden.yamlOnly,true);
assert.equal(hidden.args[0].type,'mapping');
const versions = [{...nested,sha256:'a'},{...hidden,sha256:'b'}];
assert.equal(selectedVersion(versions,'b').yamlOnly,true);
assert.equal(selectedVersion(versions,'a').yamlOnly,false);
assert.equal(selectedVersion(versions,'missing'),undefined);
if (process.env.FLEETKITE_TEST_CLI) {
  const input = yaml.dump({ servers: [{ ip: '192.0.2.10' }], plays: [{ hosts: 'all', tasks }] });
  const result = spawnSync(process.env.FLEETKITE_TEST_CLI, ['validate', '--inline', '--config', '-'], { input, encoding: 'utf8' });
  assert.equal(result.status, 0, result.stderr || String(result.error));
  function validate(type, draft, controls, expected) {
    const task = {type, args: editedArgs(type, draft), ...controls};
    const check = spawnSync(process.env.FLEETKITE_TEST_CLI, ['validate','--inline','--strict','--config','-'],
      {input:yaml.dump({tasks:[task]}),encoding:'utf8'});
    assert.equal(check.status, expected, type + ' ' + check.stdout + check.stderr);
  }
  for (const task of tasks.filter(item => !item.type.startsWith('include_'))) validate(task.type, inputs[task.type], {}, 0);
  for (const [type, draft, controls = {}] of [
    ['http',{...inputs.http,timeout:'601'}],
    ['wait_for',{port:'65536'}],
    ['shell',{command:'echo ok',expect_pairs:'[{prompt: "[", answer: ok}]'}],
    ['shell',{command:'echo ok',end_prompt:'done'},{async:10,poll:0}],
    ['set_fact',{args:'cacheable: true'}],
    ['template',{...inputs.template,engine:'gotmpl',delimiters:'[1, 2]'}],
    ['transfer_file',{...inputs.transfer_file,direction:'download',recursive:'true'}],
  ]) validate(type,draft,controls,2);
  for (const type of ['docker','podman']) validate(type,{name:'app',state:'stopped'}, {},0);
  validate('systemd',{daemon_reload:'true'}, {},0);
  validate('http',{url:'https://example.invalid',method:'POST',status_code:'[200,204]',json_body:'[1,2]'}, {},0);
}
console.log(`Desktop catalogue matches all ${registered.length} registered CLI plugins, plus both include tasks.`);
