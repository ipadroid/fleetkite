const maxFileBytes = 256 * 1024;
const maxBatchBytes = 1024 * 1024;

function isObject(value) {
  return value !== null && typeof value === 'object' && !Array.isArray(value);
}

function mergeObjects(defaults, document) {
  const merged = Object.assign(Object.create(null), defaults);
  for (const key of Object.keys(document)) {
    const base = merged[key];
    const override = document[key];
    merged[key] = isObject(base) && isObject(override) ? mergeObjects(base, override) : override;
  }
  return merged;
}

function utf8Bytes(value) {
  let bytes = 0;
  for (let i = 0; i < value.length; i += 1) {
    const codeUnit = value.charCodeAt(i);
    if (codeUnit <= 0x7f) bytes += 1;
    else if (codeUnit <= 0x7ff) bytes += 2;
    else {
      const next = value.charCodeAt(i + 1);
      if (codeUnit >= 0xd800 && codeUnit <= 0xdbff && next >= 0xdc00 && next <= 0xdfff) {
        bytes += 4;
        i += 1;
      } else bytes += 3;
    }
  }
  return bytes;
}

function render(document, indent, position) {
  const chunks = [];
  let bytes = 0;
  function append(chunk) {
    bytes += utf8Bytes(chunk);
    if (bytes > maxFileBytes) throw new Error('files[' + position + '] exceeds the 256 KiB rendered size limit');
    chunks.push(chunk);
  }

  function write(value, depth) {
    if (value === null || typeof value !== 'object') {
      append(JSON.stringify(value));
      return;
    }

    const array = Array.isArray(value);
    const children = array ? value : Object.keys(value).sort();
    const newline = indent > 0 ? '\n' : '';
    const padding = ' '.repeat((depth + 1) * indent);
    append(array ? '[' : '{');
    for (let i = 0; i < children.length; i += 1) {
      if (i > 0) append(',');
      append(newline + padding);
      const child = children[i];
      if (!array) {
        append(JSON.stringify(child));
        append(indent > 0 ? ': ' : ':');
      }
      write(array ? child : value[child], depth + 1);
    }
    if (children.length > 0) append(newline + ' '.repeat(depth * indent));
    append(array ? ']' : '}');
  }

  write(document, 0);
  append('\n');
  return { bytes, content: chunks.join('') };
}

function planFiles(args) {
  const indent = args.indent === undefined ? 2 : args.indent;
  const paths = new Set();
  for (const [index, file] of args.files.entries()) {
    const hasForbiddenCharacter = /[\\\x00-\x1f\x7f]/.test(file.path);
    const hasInvalidSegment = file.path.split('/').some(segment => segment === '' || segment === '.' || segment === '..');
    if (hasForbiddenCharacter || hasInvalidSegment) {
      throw new Error('files[' + index + '].path must be relative and contain no empty, dot, dot-dot or control segments');
    }
    if (paths.has(file.path)) throw new Error('files[' + index + '].path repeats a destination');
    paths.add(file.path);
  }

  let totalBytes = 0;
  return args.files.map((file, index) => {
    const segments = file.path.split('/');
    while (segments.length > 1) {
      segments.pop();
      if (paths.has(segments.join('/'))) {
        throw new Error('files[' + index + '].path uses another destination as a parent directory');
      }
    }
    const document = mergeObjects(args.defaults || {}, file.document);
    const rendered = render(document, indent, index);
    totalBytes += rendered.bytes;
    if (totalBytes > maxBatchBytes) throw new Error('rendered files exceed the 1 MiB aggregate size limit');
    return { path: file.path, content: rendered.content, bytes: rendered.bytes };
  });
}

module.exports = function run(host, args) {
  const plans = planFiles(args);
  const counts = { create: 0, update: 0, unchanged: 0 };
  const files = plans.map(plan => {
    const outcome = host.text.ensure({ root: args.root, path: plan.path, content: plan.content });
    counts[outcome.action] += 1;
    return { path: plan.path, action: outcome.action, applied: outcome.applied, bytes: plan.bytes };
  });
  return {
    message: counts.create + ' create, ' + counts.update + ' update, ' + counts.unchanged + ' unchanged',
    data: { root: args.root, counts, files },
  };
};
