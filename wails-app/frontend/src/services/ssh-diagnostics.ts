const stages = {
  dns: ['主机名解析失败。请检查地址和 DNS。', 'Could not resolve the hostname. Check the address and DNS.'],
  network: ['无法连接 SSH 端口。请检查网络、端口或防火墙。', 'Could not reach the SSH port. Check the network, port, and firewall.'],
  proxy: ['代理连接失败。请检查代理地址、凭证和目标的可达性。', 'The proxy connection failed. Check its address, credentials, and access to the target.'],
  host_key: ['主机密钥校验失败。请核对指纹和已信任的主机记录。', 'Host key verification failed. Verify the fingerprint and trusted host entry.'],
  credentials: ['无法读取或使用本地 SSH 凭证。请检查密码和私钥配置。', 'Could not use the local SSH credentials. Check the password and private key settings.'],
  authentication: ['服务器拒绝了 SSH 认证。请检查账号、凭证及服务器允许的登录方式。', 'The server rejected SSH authentication. Check the account, credentials, and allowed login methods.'],
  handshake: ['SSH 握手失败。请检查目标端口的服务和 SSH 协议配置。', 'The SSH handshake failed. Check the service on the target port and the SSH protocol settings.'],
  session: ['SSH 已通过认证，但服务器未能打开终端会话。', 'SSH authentication succeeded, but the server could not open a terminal session.'],
} as const;

export function sshDiagnostic(stage: string | undefined, chinese: boolean, detail = ''): string | undefined {
  if (stage === 'authentication' && detail.includes('attempted methods [none password]')) {
    return chinese
      ? '服务器未接受 SSH 密码认证。请检查账号密码和服务器的登录策略。'
      : 'The server did not accept SSH password authentication. Check the credentials and the server login policy.';
  }
  if (!stage || !Object.prototype.hasOwnProperty.call(stages, stage)) return undefined;
  return stages[stage as keyof typeof stages][chinese ? 0 : 1];
}
