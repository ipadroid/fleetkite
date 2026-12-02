module.exports = function run(host, args) {
  const port = args.port;
  const protocol = args.protocol;

  const state = host.cmd.query('firewalld-state');
  const stateOutput = (state && state.stdout) ? state.stdout.trim() : '';
  if (stateOutput !== 'running') {
    throw new Error('firewalld is not running (state output: ' + stateOutput + ')');
  }

  // 重要约束说明：
  // 现有只读 Profile "firewalld-state" 仅输出运行状态（"running"），无法列出已开放端口列表。
  // 因此当前无法通过只读 API 预先核实端口幂等性，插件直接请求已获批的运行时规则添加 profile。
  const change = host.cmd.change('firewalld-add-runtime-port', {
    port: port,
    protocol: protocol
  });

  if (change.skipped) {
    return {
      message: 'Firewalld runtime rule ' + port + '/' + protocol + ' skipped during preview',
      data: {
        action: 'would_change',
        port: port,
        protocol: protocol,
        idempotencyVerified: false
      }
    };
  }

  return {
    message: 'Firewalld runtime rule ' + port + '/' + protocol + ' requested',
    data: {
      action: 'applied',
      port: port,
      protocol: protocol,
      idempotencyVerified: false
    }
  };
};
