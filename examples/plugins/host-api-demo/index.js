module.exports = function run(host, args) {
  const scope = { root: args.root, path: 'demo' };
  const file = { root: args.root, path: 'demo/config.json' };
  host.log.info('Preparing configuration');
  const template = host.bundle.readAsset('assets/config.json.gotmpl');
  const content = std.template.render(template, {
    labelJSON: JSON.stringify(args.label),
    digest: std.crypto.sha256(args.label),
  });
  host.fs.mkdir(scope);
  const write = host.fs.write({ ...file, content, validate: 'json' });
  const readBack = host.fs.readText(file);
  const disk = host.cmd.query('disk-usage');
  if (args.notify && write.status !== 'unchanged') {
    const result = host.http.request('notify', { label: args.label, status: write.status });
    if (!result.skipped && (result.statusCode < 200 || result.statusCode >= 300)) {
      throw new Error('Webhook returned HTTP ' + result.statusCode);
    }
  }
  return {
    message: 'Configuration ' + write.status,
    data: { file: write.status, verified: readBack.content === content, diskRead: !!disk.stdout },
  };
};
