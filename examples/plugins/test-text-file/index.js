module.exports = function run(host, args) {
  const file = host.text.ensure({ root: args.root, path: args.path, content: args.content });
  return { message: file.action + ' ' + args.path, data: file };
};
