module.exports = function run(host, args) {
  const template = host.bundle.readAsset('assets/health.conf.gotmpl');
  const content = std.template.render(template, { port: args.port, name: args.name });
  const result = host.fs.write({ root: args.root, path: 'fleetkite-health.conf', content, validate: 'nginx-site' });
  if (result.status === 'applied' || result.status === 'would_change') {
    host.service.ensure({ unit: 'nginx.service', action: 'reload' });
  }
  return { message: 'Nginx site ' + result.status, data: { file: result.status } };
};
