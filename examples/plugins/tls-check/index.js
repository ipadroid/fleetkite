module.exports = function run(host, args) {
  const endpoint = args.endpoint || 'cert';
  const cert = host.net.probe(endpoint);
  if (!cert || !cert.reachable) {
    throw new Error('TLS probe failed: endpoint ' + endpoint + ' is unreachable');
  }
  if (!cert.notAfter) {
    throw new Error('TLS probe succeeded but certificate expiration date is missing');
  }

  const expireTime = Date.parse(cert.notAfter);
  if (isNaN(expireTime)) {
    throw new Error('Invalid certificate expiration timestamp: ' + cert.notAfter);
  }

  const msRemaining = expireTime - Date.now();
  const days = Math.floor(msRemaining / 86400000);
  const expired = days < 0;
  const warnThreshold = typeof args.warnDays === 'number' ? args.warnDays : 30;
  const expiringSoon = days <= warnThreshold;

  if (args.failOnExpiring && (expired || expiringSoon)) {
    if (expired) {
      throw new Error('TLS certificate expired ' + Math.abs(days) + ' days ago');
    }
    throw new Error('TLS certificate expires in ' + days + ' days (below threshold of ' + warnThreshold + ' days)');
  }

  let message = 'Certificate expires in ' + days + ' days';
  if (expired) {
    message = 'Certificate expired ' + Math.abs(days) + ' days ago';
  } else if (expiringSoon) {
    message = 'Certificate expiring soon: ' + days + ' days remaining (threshold: ' + warnThreshold + ' days)';
  }

  return {
    message: message,
    data: {
      days: days,
      reachable: cert.reachable,
      verified: cert.verified,
      notAfter: cert.notAfter,
      issuer: cert.issuer || '',
      san: cert.san || [],
      expired: expired,
      expiringSoon: expiringSoon
    }
  };
};
