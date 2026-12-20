import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { readFileSync } from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import * as yaml from 'js-yaml';
import React from 'react';
import { renderToStaticMarkup } from 'react-dom/server';
import {
  dumpTaskYaml,
  normalizeTask,
  parseTasksYaml,
  readBlockTasks,
  taskObject,
  writeBlockTask,
} from './src/components/Project/playbookParser.ts';

const require = createRequire(import.meta.url);
const esbuild = require('esbuild');
const frontendDir = path.dirname(fileURLToPath(import.meta.url));
const editWhen = (draft, text) => ({ ...draft, text });
const loadedYaml = (task) => yaml.load(dumpTaskYaml(task));

const {
  TASK_WHEN_EXAMPLE,
  applyTaskWhen,
  createTaskWhenDraft,
  readTaskWhen,
  resolveTaskWhenDraft,
  taskWhenKindLabel,
  taskWhenToText,
} = await loadBundle(`export * from './src/components/Project/taskCondition.ts';`);

// 1. No default when on new or unrelated tasks.
const emptyDraft = createTaskWhenDraft(undefined);
assert.equal(emptyDraft.text, '');
assert.equal(resolveTaskWhenDraft(emptyDraft), undefined);
const freshTask = applyTaskWhen(
  { id: 'fresh', name: 'Fresh', type: 'debug', action_args: { msg: 'hi' } },
  resolveTaskWhenDraft(emptyDraft),
);
assert.equal(Object.prototype.hasOwnProperty.call(freshTask, 'when'), false);
assert.equal(Object.prototype.hasOwnProperty.call(taskObject(freshTask), 'when'), false);
assert.equal(Object.prototype.hasOwnProperty.call(loadedYaml(freshTask), 'when'), false);

// 2. String expressions round-trip, including multiline strings edited in the field.
const expression = TASK_WHEN_EXAMPLE;
const expressionTask = normalizeTask({ name: 'Check OS', type: 'shell', args: { command: 'true' }, when: expression });
const expressionDraft = createTaskWhenDraft(readTaskWhen(expressionTask));
assert.equal(expressionDraft.text, expression);
assert.equal(resolveTaskWhenDraft(editWhen(expressionDraft, expression)), expression);
const expressionApplied = applyTaskWhen({ ...expressionTask, name: 'Renamed' }, resolveTaskWhenDraft(expressionDraft));
assert.equal(taskObject(expressionApplied).when, expression);
assert.equal(loadedYaml(expressionApplied).when, expression);

const multiline = "fleetkite_os_family == 'RedHat'\n&& result.rc == 0\n&& fleetkite_hostname in ['web-1', 'web-2']";
const multilineTask = normalizeTask({ type: 'debug', args: { msg: 'multi' }, when: multiline });
assert.equal(readTaskWhen(multilineTask), multiline);
assert.equal(loadedYaml(multilineTask).when, multiline);
const multilineDraft = createTaskWhenDraft(readTaskWhen(multilineTask));
assert.equal(multilineDraft.text, multiline);
assert.equal(resolveTaskWhenDraft(multilineDraft), multiline);
const multilineEdited = multiline + '\n&& true';
assert.equal(resolveTaskWhenDraft(editWhen(multilineDraft, multilineEdited)), multilineEdited);
const multilineSaved = applyTaskWhen(multilineTask, resolveTaskWhenDraft(editWhen(multilineDraft, multilineEdited)));
assert.equal(loadedYaml(multilineSaved).when, multilineEdited);

// 3. Raw boolean false/true survive unchanged and remain booleans in YAML.
for (const booleanValue of [false, true]) {
  const task = normalizeTask({ name: String(booleanValue), type: 'debug', args: { msg: 'bool' }, when: booleanValue });
  assert.equal(task.when, String(booleanValue), 'normalizeTask is lossy for booleans');
  assert.strictEqual(readTaskWhen(task), booleanValue);
  const draft = createTaskWhenDraft(readTaskWhen(task));
  assert.equal(draft.text, String(booleanValue));
  assert.strictEqual(resolveTaskWhenDraft(draft), booleanValue);
  const applied = applyTaskWhen({ ...task, name: 'Edited name' }, resolveTaskWhenDraft(draft));
  assert.equal(applied.when, String(booleanValue), 'summary stays a string for task lists');
  assert.strictEqual(taskObject(applied).when, booleanValue);
  assert.strictEqual(loadedYaml(applied).when, booleanValue, 'saving must keep a raw boolean');
  const reparsed = parseTasksYaml(yaml.dump([taskObject(applied)]))[0];
  assert.strictEqual(readTaskWhen(reparsed), booleanValue);
}
const falseDraft = createTaskWhenDraft(false);
assert.strictEqual(resolveTaskWhenDraft(editWhen(falseDraft, 'true')), true);
assert.strictEqual(loadedYaml(applyTaskWhen(
  normalizeTask({ type: 'debug', when: false }), resolveTaskWhenDraft(editWhen(falseDraft, 'true')),
)).when, true);
assert.equal(resolveTaskWhenDraft(editWhen(falseDraft, expression)), expression);

// 4. Recursive lists are displayed as YAML and never flattened with join.
const recursiveList = [
  "fleetkite_os_family == 'RedHat'",
  ['result.rc == 0', ['!result.failed', 'line1\nline2']],
  true,
];
const listTask = normalizeTask({ name: 'List', type: 'debug', args: { msg: 'list' }, when: recursiveList });
assert.equal(typeof listTask.when, 'string', 'normalizeTask joins lists into a lossy string');
assert.deepEqual(readTaskWhen(listTask), recursiveList);
const listDraft = createTaskWhenDraft(readTaskWhen(listTask));
assert.equal(listDraft.text.includes('&&'), false, 'list draft must not be rebuilt with conditionText join');
assert.equal(listDraft.text, taskWhenToText(recursiveList));
assert.deepEqual(resolveTaskWhenDraft(listDraft), recursiveList);
const listApplied = applyTaskWhen({ ...listTask, name: 'List edited' }, resolveTaskWhenDraft(listDraft));
assert.equal(typeof listApplied.when, 'string');
assert.deepEqual(taskObject(listApplied).when, recursiveList);
assert.deepEqual(loadedYaml(listApplied).when, recursiveList);
assert.deepEqual(readTaskWhen(parseTasksYaml(yaml.dump([taskObject(listApplied)]))[0]), recursiveList);
assert.throws(() => resolveTaskWhenDraft(editWhen(listDraft, '- &cycle [*cycle]')), /task.when/);
assert.throws(() => resolveTaskWhenDraft(editWhen(listDraft, '- [broken')), /task.when/);
assert.equal(resolveTaskWhenDraft(editWhen(falseDraft, "a ? b : c")), "a ? b : c");
const listEditedText = listDraft.text + '\n- result.changed == false';
const listEditedValue = resolveTaskWhenDraft(editWhen(listDraft, listEditedText));
assert.ok(Array.isArray(listEditedValue));
assert.equal(listEditedValue.length, recursiveList.length + 1);
assert.deepEqual(listEditedValue.slice(0, recursiveList.length), recursiveList);
assert.equal(listEditedValue[recursiveList.length], 'result.changed == false');
assert.deepEqual(loadedYaml(applyTaskWhen(listTask, listEditedValue)).when, listEditedValue);

// 5. Clearing the field (empty or whitespace) removes when for every raw type.
for (const rawValue of [expression, multiline, false, true, recursiveList]) {
  const task = normalizeTask({ type: 'debug', args: { msg: 'clear' }, when: rawValue });
  const draft = createTaskWhenDraft(readTaskWhen(task));
  for (const blank of ['', '   ', '\n\t']) {
    assert.equal(resolveTaskWhenDraft(editWhen(draft, blank)), undefined);
    const cleared = applyTaskWhen(task, resolveTaskWhenDraft(editWhen(draft, blank)));
    assert.equal(Object.prototype.hasOwnProperty.call(cleared, 'when'), false);
    assert.equal(Object.prototype.hasOwnProperty.call(taskObject(cleared), 'when'), false);
    assert.equal(Object.prototype.hasOwnProperty.call(loadedYaml(cleared), 'when'), false);
  }
}

// 6. Switching to YAML or another plugin preserves every raw shape.
for (const rawValue of [expression, multiline, false, true, recursiveList]) {
  const task = normalizeTask({ name: 'Switch', type: 'debug', args: { msg: 'switch' }, when: rawValue });
  const fromForm = applyTaskWhen(task, resolveTaskWhenDraft(createTaskWhenDraft(readTaskWhen(task))));
  const yamlDraft = dumpTaskYaml(fromForm);
  assert.deepEqual(yaml.load(yamlDraft).when, rawValue, 'YAML switch must keep ' + JSON.stringify(rawValue));
  const back = normalizeTask(yaml.load(yamlDraft));
  const backDraft = createTaskWhenDraft(readTaskWhen(back));
  assert.equal(backDraft.text, createTaskWhenDraft(readTaskWhen(task)).text);
  assert.deepEqual(resolveTaskWhenDraft(backDraft), rawValue);
  // Plugin switch to a yamlOnly plugin builds from edited form state.
  const switched = applyTaskWhen({ ...task, name: 'Switched plugin', type: 'external/yaml-only', action_args: {} },
    resolveTaskWhenDraft(createTaskWhenDraft(readTaskWhen(task))));
  assert.deepEqual(yaml.load(dumpTaskYaml(switched)).when, rawValue);
}

// 7. Block tasks and nested subtasks keep their own when values.
const outerBlock = normalizeTask({
  name: 'Outer',
  when: ['outer a', ['outer b', 'outer c']],
  block: [
    { name: 'Child with false', type: 'debug', args: { msg: 'child' }, when: false },
    { name: 'Child without when', type: 'debug', args: { msg: 'plain' } },
  ],
});
const blockChildren = readBlockTasks(outerBlock);
const childDraft = createTaskWhenDraft(readTaskWhen(blockChildren.block[0]));
assert.equal(childDraft.text, 'false');
assert.strictEqual(resolveTaskWhenDraft(childDraft), false);
blockChildren.block[0] = applyTaskWhen(blockChildren.block[0], resolveTaskWhenDraft(childDraft));
const outerDraft = createTaskWhenDraft(readTaskWhen(outerBlock));
assert.deepEqual(resolveTaskWhenDraft(outerDraft), ['outer a', ['outer b', 'outer c']]);
const outerApplied = applyTaskWhen({ ...outerBlock, connection: undefined }, resolveTaskWhenDraft(outerDraft));
const rebuiltBlock = writeBlockTask(outerApplied, 'Outer edited', blockChildren);
const blockDoc = loadedYaml(rebuiltBlock);
assert.deepEqual(blockDoc.when, ['outer a', ['outer b', 'outer c']]);
assert.strictEqual(blockDoc.block[0].when, false);
assert.equal(Object.prototype.hasOwnProperty.call(blockDoc.block[1], 'when'), false);

const clearedChildren = {
  ...blockChildren,
  block: blockChildren.block.map((child, index) => index === 0 ? applyTaskWhen(child, undefined) : child),
};
const clearedBlockDoc = loadedYaml(writeBlockTask(outerApplied, 'Outer edited', clearedChildren));
assert.equal(Object.prototype.hasOwnProperty.call(clearedBlockDoc.block[0], 'when'), false);
assert.deepEqual(clearedBlockDoc.when, ['outer a', ['outer b', 'outer c']]);

assert.equal(taskWhenKindLabel(false, true), '布尔值 (boolean)');
assert.equal(taskWhenKindLabel(recursiveList, true), '列表 (list)');
assert.equal(taskWhenKindLabel(false, false), 'boolean');

// 8. TaskDrawer wires the field into block and plugin forms, plugin switches, and keeps validateDraft.
const drawerSource = readFileSync(path.join(frontendDir, 'src/components/Project/TaskDrawer.tsx'), 'utf8');
assert.match(drawerSource, /function renderWhen\(\)/);
assert.equal((drawerSource.match(/\{renderWhen\(\)\}/g) || []).length, 2, 'when must render in block and plugin forms');
assert.match(drawerSource, /applyTaskWhen\(\{ \.\.\.baseTask, connection \}, resolveTaskWhenDraft\(whenDraft\)\)/);
assert.match(drawerSource, /applyTaskWhen\(\{ \.\.\.baseTask, name, type: next\.type, action_args: \{\} \}/);
assert.match(drawerSource, /api\.projects\.validateDraft\('task', dumpTaskYaml\(next\)\)/);
const drawerCss = readFileSync(path.join(frontendDir, 'src/components/Project/TaskDrawer.css'), 'utf8');
assert.match(drawerCss, /\.task-when-field/);

// 9. Bilingual labels, placeholder example, structured hints, and clear button render in both languages.
async function loadBundle(contents) {
  const result = await esbuild.build({
    stdin: { contents, resolveDir: frontendDir, loader: 'tsx' },
    bundle: true,
    write: false,
    format: 'cjs',
    platform: 'node',
    external: ['react', 'react-dom', 'react-dom/server', 'js-yaml'],
    loader: { '.svg': 'dataurl' },
    plugins: [{
      name: 'stub-css',
      setup(build) {
        build.onResolve({ filter: /\.css$/ }, args => ({ path: args.path, namespace: 'stub-css' }));
        build.onLoad({ filter: /.*/, namespace: 'stub-css' }, () => ({ contents: '' }));
      },
    }],
  });
  const mod = { exports: {} };
  new Function('exports', 'require', 'module', result.outputFiles[0].text)(mod.exports, require, mod);
  return mod.exports;
}

const { I18nProvider, TaskDrawer, TaskWhenField } = await loadBundle(`
  export { I18nProvider } from './src/i18n/index.tsx';
  export { TaskDrawer } from './src/components/Project/TaskDrawer.tsx';
  export { TaskWhenField } from './src/components/Project/TaskWhenField.tsx';
`);

const decodeHtml = (html) => html
  .replace(/&#x27;/g, "'")
  .replace(/&quot;/g, '"')
  .replace(/&amp;/g, '&');

for (const [lang, expected, structured] of [
  ['zh', ['执行条件 (When)', '满足 CEL 表达式时才执行此任务', '示例：', '清除条件', '原始布尔值 (boolean)', '原始列表 (list)'], ['原始布尔值 (boolean)', '原始列表 (list)']],
  ['en', ['Execution Condition (When)', 'Executed only when CEL expression evaluates to true', 'Example:', 'Clear condition', 'Original boolean detected', 'Original list detected'], ['Original boolean detected', 'Original list detected']],
]) {
  const storage = { getItem: () => lang, setItem: () => {} };
  globalThis.localStorage = storage;
  globalThis.window = { localStorage: storage };
  const html = decodeHtml(renderToStaticMarkup(
    React.createElement(I18nProvider, null,
      React.createElement(React.Fragment, null,
        React.createElement(TaskDrawer, { isOpen: true, task: null, onClose: () => {}, onSave: () => {} }),
        React.createElement(TaskWhenField, {
          label: 'when', hint: 'hint', zh: lang === 'zh',
          draft: createTaskWhenDraft(false), onChange: () => {},
        }),
        React.createElement(TaskWhenField, {
          label: 'when', hint: 'hint', zh: lang === 'zh',
          draft: createTaskWhenDraft(recursiveList), onChange: () => {},
        }),
        React.createElement(TaskWhenField, {
          label: 'when', hint: 'hint', zh: lang === 'zh',
          draft: createTaskWhenDraft(multiline), onChange: () => {},
        }),
      ),
    ),
  ));
  assert.ok(html.includes('placeholder="' + TASK_WHEN_EXAMPLE + '"'), 'placeholder must show the CEL example in ' + lang);
  assert.ok(html.includes('class="form-input task-yaml-input task-when-input"'), 'when textarea must be visible');
  assert.ok(html.includes(TASK_WHEN_EXAMPLE), 'CEL example must be visible in ' + lang);
  for (const text of expected) assert.ok(html.includes(text), 'Expected ' + text + ' in ' + lang + ' when field');
  for (const text of structured) assert.ok(html.includes(text), 'Expected structured hint ' + text + ' in ' + lang);
  assert.ok(html.includes('line1') && html.includes('line2'), 'multiline string must remain visible');
}
delete globalThis.window;
delete globalThis.localStorage;

console.log('Desktop task when condition editor tests passed.');
