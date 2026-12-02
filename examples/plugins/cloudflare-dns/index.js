function recordAddress(type, address) {
  if (type === 'CNAME') {
    return address.toLowerCase().replace(/\.$/, '');
  }
  if (address.includes(':') !== (type === 'AAAA')) {
    throw new Error('DNS address does not match the requested record type');
  }
  const bits = type === 'AAAA' ? 128 : 32;
  return std.ops.net.parseCIDR(address + '/' + bits).split('/')[0];
}

function readResponse(response, action) {
  if (response.statusCode !== 200) {
    throw new Error('Cloudflare DNS ' + action + ' returned HTTP ' + response.statusCode);
  }
  const payload = JSON.parse(response.content);
  if (!payload || payload.success !== true || !payload.result) {
    throw new Error('Cloudflare DNS ' + action + ' did not return a successful record response');
  }
  return payload.result;
}

module.exports = function run(host, args) {
  const lookupEndpoint = args.lookupEndpoint || 'lookup';
  const updateEndpoint = args.updateEndpoint || 'update';
  const recordID = args.recordID;
  const desiredType = args.type || 'A';
  const address = recordAddress(desiredType, args.address);

  const options = {
    authorization: 'Bearer ' + args.token,
    pathSegment: recordID
  };

  const query = host.http.request(lookupEndpoint, undefined, options);
  const result = readResponse(query, 'query');
  if (result.id !== recordID || typeof result.content !== 'string' || typeof result.type !== 'string') {
    throw new Error('Cloudflare DNS query returned an unexpected record');
  }

  if (result.type === desiredType && recordAddress(desiredType, result.content) === address &&
      (typeof args.proxied !== 'boolean' || result.proxied === args.proxied)) {
    return {
      message: 'DNS record unchanged',
      data: {
        action: 'unchanged',
        recordID: recordID,
        address: result.content,
        type: result.type,
        proxied: result.proxied
      }
    };
  }

  const patchBody = {
    content: address,
    type: desiredType
  };
  if (typeof args.proxied === 'boolean') {
    patchBody.proxied = args.proxied;
  }

  const update = host.http.request(updateEndpoint, patchBody, options);
  if (update.skipped) {
    return {
      message: 'DNS update skipped during preview',
      data: {
        action: 'would_change',
        recordID: recordID,
        before: result.content,
        after: address,
        type: desiredType
      }
    };
  }

  readResponse(update, 'update');

  return {
    message: 'DNS record updated',
    data: {
      action: 'updated',
      recordID: recordID,
      before: result.content,
      after: address,
      type: desiredType
    }
  };
};
