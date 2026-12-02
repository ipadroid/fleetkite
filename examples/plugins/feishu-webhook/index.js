function hexToBase64(hex) {
  const bytes = [];
  for (let i = 0; i < hex.length; i += 2) {
    bytes.push(parseInt(hex.substr(i, 2), 16));
  }
  const b64chars = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
  let result = '';
  let i = 0;
  for (; i + 2 < bytes.length; i += 3) {
    const b0 = bytes[i], b1 = bytes[i + 1], b2 = bytes[i + 2];
    result += b64chars[b0 >> 2];
    result += b64chars[((b0 & 3) << 4) | (b1 >> 4)];
    result += b64chars[((b1 & 15) << 2) | (b2 >> 6)];
    result += b64chars[b2 & 63];
  }
  if (i < bytes.length) {
    const b0 = bytes[i];
    if (i + 1 < bytes.length) {
      const b1 = bytes[i + 1];
      result += b64chars[b0 >> 2];
      result += b64chars[((b0 & 3) << 4) | (b1 >> 4)];
      result += b64chars[(b1 & 15) << 2];
      result += '=';
    } else {
      result += b64chars[b0 >> 2];
      result += b64chars[(b0 & 3) << 4];
      result += '==';
    }
  }
  return result;
}

module.exports = function run(host, args) {
  const endpoint = args.endpoint || 'feishu';
  const payload = {
    msg_type: 'text',
    content: {
      text: args.text
    }
  };

  if (args.secret && typeof args.secret === 'string' && args.secret.length > 0) {
    const timestamp = Math.floor(Date.now() / 1000).toString();
    const stringToSign = timestamp + '\n' + args.secret;
    const hmacHex = std.crypto.hmacSha256(stringToSign, '');
    const sign = hexToBase64(hmacHex);
    payload.timestamp = timestamp;
    payload.sign = sign;
  }

  const res = host.http.request(endpoint, payload);
  if (res.skipped) {
    return {
      message: 'Feishu notification skipped during preview',
      data: { delivery: 'skipped' }
    };
  }

  if (res.statusCode < 200 || res.statusCode >= 300) {
    throw new Error('Feishu webhook returned HTTP ' + res.statusCode);
  }

  const reply = JSON.parse(res.content);
  const code = reply && (reply.code !== undefined ? reply.code : reply.StatusCode);
  if (!Number.isInteger(code)) {
    throw new Error('Feishu webhook response is missing a numeric result code');
  }
  if (code !== 0) {
    throw new Error('Feishu robot returned error code ' + code);
  }

  return {
    message: 'Feishu notification sent successfully',
    data: {
      delivery: 'sent',
      statusCode: res.statusCode,
      signed: !!args.secret
    }
  };
};
