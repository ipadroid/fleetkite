module.exports = function run(host, args) {
  const service = host.service.status(args.unit);
  return {
    message: service.exists ? service.unit + ': ' + service.activeState : service.unit + ': not found',
    data: service,
  };
};
