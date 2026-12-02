function inspect(host, check) {
  const state = host.service.status(check.unit);
  const expected = { presence: check.presence || 'required' };
  if (expected.presence !== 'absent') {
    expected.active_state = check.active_state || 'active';
    expected.unit_file_state = check.unit_file_state || 'any';
  }

  const observed = {
    present: state.exists,
    load_state: state.loadState,
    active_state: state.activeState || null,
    sub_state: state.subState || null,
    unit_file_state: state.unitFileState || null,
  };

  const violations = [];
  let outcome = 'passed';
  if (expected.presence === 'absent') {
    if (observed.present) {
      violations.push({ field: 'presence', expected: 'absent', actual: 'present' });
    }
  } else if (!observed.present) {
    if (expected.presence === 'optional') {
      outcome = 'skipped';
    } else {
      violations.push({ field: 'presence', expected: 'present', actual: 'missing' });
    }
  } else {
    if (observed.load_state !== 'loaded' && observed.load_state !== 'masked') {
      violations.push({ field: 'load_state', expected: 'loaded', actual: observed.load_state });
    }
    for (const field of ['active_state', 'unit_file_state']) {
      if (expected[field] !== 'any' && observed[field] !== expected[field]) {
        violations.push({ field, expected: expected[field], actual: observed[field] });
      }
    }
  }

  return {
    unit: check.unit,
    canonical_unit: state.unit || check.unit,
    expected,
    observed,
    outcome: violations.length ? 'mismatched' : outcome,
    violations,
  };
}

module.exports = function run(host, args) {
  const units = new Set();
  for (const check of args.checks) {
    if (units.has(check.unit)) throw new Error('duplicate service check: ' + check.unit);
    units.add(check.unit);
  }

  const services = args.checks.map(check => inspect(host, check));
  const counts = { total: services.length, passed: 0, mismatched: 0, skipped: 0 };
  for (const result of services) counts[result.outcome]++;

  const problems = services.filter(result => result.outcome === 'mismatched');
  const healthy = problems.length === 0;
  let message = counts.passed + '/' + counts.total + ' service checks passed';
  if (counts.skipped) message += ', ' + counts.skipped + ' optional services missing';
  if (!healthy) {
    const preview = problems.slice(0, 4).map(result => {
      const reasons = result.violations.map(({ field, expected, actual }) =>
        field + ' expected ' + expected + ', got ' + (actual === null ? 'unavailable' : actual));
      return result.unit + ' (' + reasons.join('; ') + ')';
    });
    message += ', ' + counts.mismatched + ' mismatched: ' + preview.join('; ');
    if (problems.length > preview.length) {
      message += '; and ' + (problems.length - preview.length) + ' more';
    }
    if (args.on_mismatch === 'fail') throw new Error(message);
  }

  return { message, data: { healthy, counts, services } };
};
