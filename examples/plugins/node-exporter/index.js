module.exports = function run(host, args) {
  const sourceAlias = args.source || 'release';
  const member = args.member;
  const root = args.root;
  const destPath = args.path || 'node_exporter';

  host.artifact.fetch(sourceAlias);

  const install = host.archive.extract({
    alias: sourceAlias,
    member: member,
    root: root,
    path: destPath,
    executable: true
  });

  let serviceStatus = 'not_requested';
  const action = args.serviceAction || 'restart';
  if (args.serviceUnit && (action === 'start' || install.status === 'applied' || install.status === 'would_change')) {
    const service = host.service.ensure({
      unit: args.serviceUnit,
      action: action
    });
    serviceStatus = service.status;
  }

  return {
    message: 'node_exporter ' + install.status,
    data: {
      file: install.status,
      unit: args.serviceUnit || '',
      service: serviceStatus
    }
  };
};
