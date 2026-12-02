module.exports = function run(host, args) {
  const port = args.port;
  const protocol = args.protocol;

  const current = host.cmd.query('ufw-status');
  const stdout = (current && current.stdout) ? current.stdout : '';

  const rule = port + '/' + protocol;
  const rules = stdout.split(/\r?\n/).map(line => line.trim().split(/\s+#/)[0].split(/\s{2,}/));
  const allows = (target, source) => rules.some(([destination, action, origin]) =>
    destination === target && (action === 'ALLOW' || action === 'ALLOW IN') && origin === source
  );
  const hasIPv6Rules = rules.some(([destination, , origin]) =>
    destination.endsWith(' (v6)') || origin === 'Anywhere (v6)'
  );
  if (allows(rule, 'Anywhere') && (!hasIPv6Rules || allows(rule + ' (v6)', 'Anywhere (v6)'))) {
    return {
      message: 'UFW rule ' + port + '/' + protocol + ' unchanged',
      data: {
        action: 'unchanged',
        port: port,
        protocol: protocol,
        active: stdout.indexOf('Status: active') !== -1
      }
    };
  }

  const change = host.cmd.change('ufw-allow-port', {
    port: port,
    protocol: protocol
  });

  if (change.skipped) {
    return {
      message: 'UFW rule ' + port + '/' + protocol + ' change skipped during preview',
      data: {
        action: 'would_change',
        port: port,
        protocol: protocol
      }
    };
  }

  return {
    message: 'UFW rule ' + port + '/' + protocol + ' applied',
    data: {
      action: 'applied',
      port: port,
      protocol: protocol
    }
  };
};
