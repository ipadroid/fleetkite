#!/usr/bin/env python3
"""Opt-in CLI integration suite against an explicitly authorized disposable host.

Secrets are read from FLEETKITE_TEST_PASSWORD_FILE, never arguments or checked-in config.
Requires FLEETKITE_TEST_HOST, FLEETKITE_TEST_KNOWN_HOSTS, FLEETKITE_TEST_SSH_HELPER, FLEETKITE_TEST_BINARY,
FLEETKITE_TEST_WORKDIR, FLEETKITE_TEST_REPORT_DIR. The SSH helper reads commands from stdin.
All mutable remote resources have a per-run prefix and are removed in cleanup.
"""
import copy
import gzip
import hashlib
import io
import json
import os
from pathlib import Path
import re
import shlex
import signal
import shutil
import secrets
import subprocess
import tarfile
import time

Q = shlex.quote
ROOT = Path(__file__).resolve().parent.parent
HOST = os.environ['FLEETKITE_TEST_HOST']
USER = os.environ.get('FLEETKITE_TEST_USER', 'root')
WORK = Path(os.environ['FLEETKITE_TEST_WORKDIR'])
REPORT = Path(os.environ['FLEETKITE_TEST_REPORT_DIR'])
REPORT.mkdir(parents=True, exist_ok=True)
PASSWORD = Path(os.environ['FLEETKITE_TEST_PASSWORD_FILE']).read_text()
KNOWN = str(WORK / 'known_hosts.testing')
if Path(os.environ['FLEETKITE_TEST_KNOWN_HOSTS']).resolve() != Path(KNOWN).resolve():
    shutil.copyfile(os.environ['FLEETKITE_TEST_KNOWN_HOSTS'], KNOWN)
Path(KNOWN).chmod(0o600)
SSH = os.environ['FLEETKITE_TEST_SSH_HELPER']
BINARY = os.environ['FLEETKITE_TEST_BINARY']
PREFIX = os.environ.get('FLEETKITE_TEST_PREFIX', 'ma_live_' + time.strftime('%m%d%H%M%S'))
REMOTE = '/tmp/' + PREFIX
TEST_USER = PREFIX[:28]
UNIT = PREFIX + '.service'
RESULTS = []
CURRENT_CATEGORY = 'core'
ANSI = re.compile(r'\x1b\[[0-9;]*m')


def clean(text):
    return ANSI.sub('', text).replace(PASSWORD, '[REDACTED]')


def remote(command, timeout=25, allow_fail=False):
    result = subprocess.run([SSH], input=command, text=True, capture_output=True,
                            env=os.environ.copy(), timeout=timeout)
    if result.returncode and not allow_fail:
        raise AssertionError('remote verifier failed: ' + clean(result.stdout + result.stderr)[-1500:])
    return clean(result.stdout.strip())


def write_remote(path, content):
    import base64
    encoded = base64.b64encode(content.encode()).decode()
    remote('printf %s ' + Q(encoded) + ' | base64 -d > ' + Q(path))


def task(name, plugin, args=None, **control):
    return dict(name=name, type=plugin, args=args or {}, **control)


def shell(command, name='remote verification', **control):
    return task(name, 'shell', {'command': command}, **control)


def assertion(expression, name='assert result'):
    return task(name, 'assert', {'that': [expression]})


def config(tasks=None):
    return {'global': {'default_user': USER, 'default_password': PASSWORD,
                       'strict_host_key_check': True, 'known_hosts_path': KNOWN},
            'servers': [{'ip': HOST, 'groups': ['live']}], 'concurrency': 2,
            'plays': [{'name': 'live verification', 'hosts': 'all', 'tasks': tasks or []}]}


def persist():
    (REPORT / 'summary.json').write_text(json.dumps({
        'host': HOST, 'prefix': PREFIX, 'remote_directory': REMOTE,
        'results': RESULTS,
        'totals': {state: sum(r['status'] == state for r in RESULTS) for state in ['passed', 'failed', 'not_applicable']}
    }, ensure_ascii=False, indent=2) + '\n')


def case(name, tasks=None, cfg=None, flags=(), expected=0, contains=(), excludes=(),
         verify=None, timeout=35, max_seconds=None, interrupt_after=None, subcommand="run", stdin_config=False):
    started = time.monotonic()
    result = {'name': name, 'category': CURRENT_CATEGORY}
    output = ''
    try:
        cfg = copy.deepcopy(cfg if cfg is not None else config(tasks))
        private = WORK / (name + '.json')
        private.write_text(json.dumps(cfg)); private.chmod(0o600)
        config_input = json.dumps(cfg) if stdin_config else None
        command = [BINARY, subcommand]
        if subcommand == 'run':
            command += ['--log', 'stdout', '--level', 'info', '--timeout', '10s']
        if subcommand == 'convert':
            command.append(str(private))
        else:
            command += ['--config', '-' if stdin_config else str(private)]
            if stdin_config:
                command += ['--base-dir', str(WORK)]
        command += flags
        if interrupt_after is None:
            completed = subprocess.run(command, cwd=ROOT, input=config_input, text=True, capture_output=True, timeout=timeout)
            code, output = completed.returncode, completed.stdout + completed.stderr
        else:
            process = subprocess.Popen(command, cwd=ROOT, text=True, stdout=subprocess.PIPE, stderr=subprocess.STDOUT)
            time.sleep(interrupt_after)
            process.send_signal(signal.SIGINT)
            output, _ = process.communicate(timeout=timeout)
            code = process.returncode
        output = clean(output)
        (REPORT / (name + '.log')).write_text(output)
        if code != expected:
            raise AssertionError(f'expected exit {expected}, got {code}: {output[-1300:]}')
        for value in contains:
            if value not in output:
                raise AssertionError('missing output ' + repr(value) + ': ' + output[-1300:])
        for value in excludes:
            if value in output:
                raise AssertionError('unexpected output ' + repr(value))
        if max_seconds and time.monotonic() - started > max_seconds:
            raise AssertionError('execution exceeded cancellation/timeout bound')
        if verify:
            verify(output)
        result['status'] = 'passed'
    except Exception as error:
        result.update(status='failed', error=clean(str(error)))
        if not output:
            (REPORT / (name + '.log')).write_text(clean(str(error)))
    result['seconds'] = round(time.monotonic() - started, 3)
    RESULTS.append(result); persist()
    print(result['status'].upper(), name, (result.get('error', '')[:180]), flush=True)
    return output


def require(condition, message):
    if not condition:
        raise AssertionError(message)


def state_is(status, plugin):
    return lambda output: require(f'[{status}] {plugin}:' in output, 'incorrect plugin change status')


def skip(name, reason):
    RESULTS.append(dict(name=name, category=CURRENT_CATEGORY, status='not_applicable', reason=reason)); persist()
    print('NOT_APPLICABLE', name, reason, flush=True)


def prepare():
    remote('test ! -e ' + Q(REMOTE) + ' && mkdir -m 711 ' + Q(REMOTE))
    (WORK / 'payload.txt').write_text('fleetkite payload\n'); (WORK / 'payload.txt').chmod(0o640)
    (WORK / 'config.tpl').write_text('app={{ app_name | upper }}\nport={{ app_port }}\n')
    tarpath = WORK / 'bundle.tar.gz'
    with tarfile.open(tarpath, 'w:gz') as archive:
        content = b'archive content\n'
        item = tarfile.TarInfo('nested/content.txt'); item.size = len(content); item.mode = 0o640
        archive.addfile(item, io.BytesIO(content))
    write_remote(REMOTE + '/existing.txt', 'ready\n')
    write_remote(REMOTE + '/dialog.py', "import sys\nprint('Enter token:', flush=True)\ns = sys.stdin.readline().strip()\nprint('ANSWER=' + s, flush=True)\n")


def core_cases():
    global CURRENT_CATEGORY
    CURRENT_CATEGORY = 'cli_and_core'
    case('cli_syntax', [shell('true')], subcommand='validate', contains=['Syntax OK'])
    case('cli_list_hosts', [shell('true')], subcommand='inspect', contains=[HOST])
    case('cli_list_tasks', [shell('true', 'listed-task')], subcommand='inspect', contains=['listed-task'])
    case('cli_convert_json',[shell('true')],subcommand='convert',verify=lambda output:require(len(json.loads(output)['plays'])==1,'convert output invalid'))
    cfg=config([task('invalid','unknown-live-plugin')]);case('cli_syntax_rejects_unknown',cfg=cfg,subcommand='validate',expected=2)
    cfg=config([shell('true')]);cfg['servers']=[];case('cli_rejects_empty_inventory',cfg=cfg,expected=2)
    case('shell_success_register', [shell("printf 'hello-live'", register='result'), assertion("result.stdout == 'hello-live' && result.rc == 0")], contains=['hello-live'])
    case('shell_nonzero_exit', [shell("printf 'expected-failure'; exit 7")], expected=1)
    case('failed_when_false_masks_nonzero',[shell('exit 7',failed_when=False,register='r'),assertion('r.rc == 7')])
    case('ignore_errors_continues', [shell('exit 3', ignore_errors=True), shell("printf 'continued'", 'after ignored error')], contains=['continued'])
    case('failed_when', [shell('true', register='result', failed_when='result.rc == 0')], expected=1, contains=['failed_when'])
    case('changed_when_false_boolean',[shell('true',changed_when=False)],verify=state_is('ok','shell'))
    case('changed_when_false', [shell('true', changed_when='false')], verify=state_is('ok', 'shell'))
    case('setup_hardware_facts', [task('facts', 'setup'), assertion("fleetkite_id != '' && fleetkite_os_family != '' && fleetkite_processor_vcpus > 0 && fleetkite_memtotal_mb > 0")])
    case('set_fact_and_debug', [task('facts', 'set_fact', {'app_version': 'v2', 'number': 2}), assertion("app_version == 'v2' && number == 2"), task('debug value', 'debug', {'var': 'app_version'})], contains=['v2'])
    previous=os.environ.get('FLEETKITE_VAULT_PASS')
    try:
        os.environ['FLEETKITE_VAULT_PASS']=secrets.token_hex(24)
        vault=subprocess.run([BINARY,'vault','encrypt','synthetic-vault-value'],text=True,capture_output=True,check=True).stdout.strip()
        plain=subprocess.run([BINARY,'vault','decrypt',vault],text=True,capture_output=True,check=True).stdout.strip()
        require(plain=='synthetic-vault-value','vault roundtrip failed')
        cfg=config([shell('printf '+Q('{{vault_value}}'),register='r'),assertion("r.stdout == 'synthetic-vault-value'")]);cfg['vars']={'vault_value':vault}
        case('vault_variable_execution',cfg=cfg)
        encrypted=subprocess.run([BINARY,'vault','encrypt','-'],input=PASSWORD,text=True,capture_output=True,check=True).stdout.strip()
        protected=config([shell('printf vault-login-ok')]);protected['global']['default_password']=encrypted
        case('vault_ssh_password',cfg=protected,contains=['vault-login-ok'])
        case('cli_json_vault_credentials',cfg=protected,stdin_config=True,contains=['vault-login-ok'])

    finally:
        if previous is None:os.environ.pop('FLEETKITE_VAULT_PASS',None)
        else:os.environ['FLEETKITE_VAULT_PASS']=previous
    case('when_false_skips', [shell('touch ' + Q(REMOTE + '/when-bad'), when='false')], verify=lambda _: require(remote('test ! -e ' + Q(REMOTE + '/when-bad') + ' && echo good') == 'good', 'when false ran'))
    case('loop_when_items', [shell('printf "%s\\n" {{item}} >> ' + Q(REMOTE + '/loop'), loop=[1, 2, 3], when='item != 2')], verify=lambda _: require(remote('cat ' + Q(REMOTE + '/loop')) == '1\n3', 'loop condition/variable incorrect'))
    case('indexed_loop', [shell('printf "%s:%s\\n" {{item.index}} {{item.value}} >> ' + Q(REMOTE + '/indexed'), loop=['a', 'b'], loop_control={'indexed_items': True})], verify=lambda _: require(remote('cat ' + Q(REMOTE + '/indexed')) == '0:a\n1:b', 'indexed loop incorrect'))
    case('dict_loop', [shell('printf "%s=%s\\n" {{item.key}} {{item.value}} >> ' + Q(REMOTE + '/dict'), loop={'a': 1, 'b': 2})], verify=lambda _: require(set(remote('cat ' + Q(REMOTE + '/dict')).splitlines()) == {'a=1', 'b=2'}, 'dictionary loop incorrect'))
    case('tags_filter', [shell('touch ' + Q(REMOTE + '/tag-good'), tags=['selected']), shell('touch ' + Q(REMOTE + '/tag-bad'), tags=['other'])], flags=['--tags', 'selected'], verify=lambda _: remote('test -f ' + Q(REMOTE + '/tag-good') + ' && test ! -e ' + Q(REMOTE + '/tag-bad')))
    cfg = config([]); cfg['plays'] = [{'name': 'one', 'hosts': 'live', 'tasks': [shell('printf one >> ' + Q(REMOTE + '/once'), name='same', run_once=True)]}, {'name': 'two', 'hosts': 'live', 'tasks': [shell('printf two >> ' + Q(REMOTE + '/once'), name='same', run_once=True)]}]
    case('run_once_distinct_plays', cfg=cfg, verify=lambda _: require(remote('cat ' + Q(REMOTE + '/once')) == 'onetwo', 'same-name run_once task lost'))
    case('retry_until', [shell('n=$(cat ' + Q(REMOTE + '/count') + ' 2>/dev/null || echo 0); n=$((n+1)); echo "$n" > ' + Q(REMOTE + '/count') + '; echo "$n"', register='attempt', until="attempt.stdout == '3\\n'", retries=3, delay=1)], verify=lambda _: require(remote('cat ' + Q(REMOTE + '/count')) == '3', 'retry counter incorrect'))
    case('block_rescue_always', [dict(name='block', block=[shell('exit 2')], rescue=[shell('touch ' + Q(REMOTE + '/rescued'))], always=[shell('touch ' + Q(REMOTE + '/always'))])], verify=lambda _: remote('test -f ' + Q(REMOTE + '/rescued') + ' && test -f ' + Q(REMOTE + '/always')))
    case('assert_failure', [assertion('1 == 2')], expected=1)
    case('fail_plugin', [task('fail expected', 'fail', {'msg': 'intentional-live-failure'})], expected=1, contains=['intentional-live-failure'])
    case('delegate_to', [shell('printf delegated', delegate_to=HOST)], contains=['delegated'])
    case('shell_check_is_safe', [shell('touch ' + Q(REMOTE + '/check-unsafe'))], flags=['--check'], contains=['safe prediction'], verify=lambda _: remote('test ! -e ' + Q(REMOTE + '/check-unsafe')))
    case('async_polled_success',[shell("sleep 1; printf async-done",**{'async':4,'poll':1,'register':'job'}),assertion("job.finished && job.stdout == 'async-done' && job.fleetkite_job_id.startsWith('fleetkite_async_')")])
    case('async_nonzero_exit',[shell('exit 4',**{'async':4,'poll':1})],expected=1)
    case('ordinary_timeout', [shell('sleep 10')], flags=['--timeout', '2s'], expected=1, max_seconds=6)
    case('interrupt_cancellation', [shell('sleep 15')], expected=130, interrupt_after=1, max_seconds=6)
    summary=WORK/'summary.json';history=WORK/'history.json'
    case('json_summary_and_history', [shell('true')], flags=['--json-summary', str(summary), '--history', str(history)], verify=lambda _: require(json.loads(summary.read_text())['success_servers'] == 1 and history.exists(), 'missing execution artifacts'))
    secret='live-sensitive-value-' + PREFIX
    case('no_log_redacts', [shell('printf ' + Q(secret), no_log=True)], excludes=[secret])


def file_cases():
    global CURRENT_CATEGORY
    CURRENT_CATEGORY='files'
    case('file_directory_create', [task('directory', 'file', {'path': REMOTE+'/data', 'state':'directory'})], verify=lambda _: remote('test -d '+Q(REMOTE+'/data')))
    case('file_directory_idempotent', [task('directory', 'file', {'path': REMOTE+'/data', 'state':'directory'})], verify=state_is('ok','file'))
    case('file_attributes', [task('attributes','file',{'path':REMOTE+'/data','state':'directory','mode':'0750','owner':'root','group':'root'})], verify=lambda _: require(remote('stat -c %a '+Q(REMOTE+'/data'))=='750','mode not applied'))
    case('file_attributes_idempotent', [task('attributes','file',{'path':REMOTE+'/data','state':'directory','mode':'0750','owner':'root','group':'root'})], verify=state_is('ok','file'))
    case('file_check_no_write', [task('check directory','file',{'path':REMOTE+'/predicted','state':'directory'})], flags=['--check'], verify=lambda _: remote('test ! -e '+Q(REMOTE+'/predicted')))
    case('transfer_upload',[task('upload','transfer_file',{'local_path':str(WORK/'payload.txt'),'remote_path':REMOTE+'/payload.txt'})],verify=lambda _:require(remote('sha256sum '+Q(REMOTE+'/payload.txt')).split()[0]==hashlib.sha256((WORK/'payload.txt').read_bytes()).hexdigest(),'upload mismatch'))
    case('transfer_upload_idempotent',[task('upload','transfer_file',{'local_path':str(WORK/'payload.txt'),'remote_path':REMOTE+'/payload.txt'})],verify=state_is('ok','transfer_file'))
    case('transfer_download',[task('download','transfer_file',{'local_path':str(WORK/'download.txt'),'remote_path':REMOTE+'/payload.txt','direction':'download'})],verify=lambda _:require((WORK/'download.txt').read_bytes()==(WORK/'payload.txt').read_bytes(),'download mismatch'))
    case('transfer_download_idempotent',[task('download','transfer_file',{'local_path':str(WORK/'download.txt'),'remote_path':REMOTE+'/payload.txt','direction':'download'})],verify=state_is('ok','transfer_file'))
    case('stat_checksum',[task('stat','stat',{'path':REMOTE+'/payload.txt','get_checksum':True,'get_md5':True},register='info'),assertion("info.exists && info.checksum == '"+hashlib.sha256((WORK/'payload.txt').read_bytes()).hexdigest()+"' && info.md5 == '"+hashlib.md5((WORK/'payload.txt').read_bytes()).hexdigest()+"'")])
    case('stat_path_metadata',[task('metadata','stat',{'path':'/etc/os-release'},register='info'),assertion("info.path == '/etc/os-release' && info.exists")])
    case('stat_missing',[task('missing','stat',{'path':REMOTE+'/not-present'},register='info'),assertion('info.exists == false')])
    cfg=config([task('template','template',{'src':str(WORK/'config.tpl'),'dest':REMOTE+'/app.conf','mode':'0640'})]);cfg['vars']={'app_name':'demo','app_port':8123}
    case('template_render',cfg=cfg,verify=lambda _:require(remote('cat '+Q(REMOTE+'/app.conf'))=='app=DEMO\nport=8123','template values incorrect'))
    case('template_idempotent',cfg=cfg,verify=state_is('ok','template'))
    case('template_mode_change', [task('mode-only','template',{'src':str(WORK/'config.tpl'),'dest':REMOTE+'/app.conf','mode':'0600'})], cfg=dict(cfg,plays=[dict(name='mode',hosts='all',tasks=[task('mode-only','template',{'src':str(WORK/'config.tpl'),'dest':REMOTE+'/app.conf','mode':'0600'})])]),verify=lambda _:require(remote('stat -c %a '+Q(REMOTE+'/app.conf'))=='600','template mode-only change ignored'))
    case('lineinfile_create',[task('line','lineinfile',{'path':REMOTE+'/lines.conf','line':'alpha=1','create':True})],verify=lambda _:require(remote('cat '+Q(REMOTE+'/lines.conf'))=='alpha=1','line not inserted'))
    case('lineinfile_idempotent',[task('line','lineinfile',{'path':REMOTE+'/lines.conf','line':'alpha=1','create':True})],verify=state_is('ok','lineinfile'))
    case('lineinfile_replace_backup_diff',[task('line','lineinfile',{'path':REMOTE+'/lines.conf','regexp':'^alpha=','line':'alpha=2','backup':True})],flags=['--diff'],contains=['-alpha=1','+alpha=2'],verify=lambda _:remote('test "$(cat '+Q(REMOTE+'/lines.conf')+')" = alpha=2 && ls '+Q(REMOTE)+'/lines.conf.*.bak >/dev/null'))
    case('lineinfile_remove',[task('line','lineinfile',{'path':REMOTE+'/lines.conf','regexp':'^alpha=','state':'absent'})],verify=lambda _:remote('test ! -s '+Q(REMOTE+'/lines.conf')))
    case('unarchive_local',[task('archive','unarchive',{'src':str(WORK/'bundle.tar.gz'),'dest':REMOTE+'/unpacked','creates':REMOTE+'/unpacked/nested/content.txt'})],verify=lambda _:require(remote('cat '+Q(REMOTE+'/unpacked/nested/content.txt'))=='archive content','archive mismatch'))
    case('unarchive_idempotent',[task('archive','unarchive',{'src':str(WORK/'bundle.tar.gz'),'dest':REMOTE+'/unpacked','creates':REMOTE+'/unpacked/nested/content.txt'})],verify=state_is('ok','unarchive'))
    case('wait_for_existing_path_regex',[task('wait','wait_for',{'path':REMOTE+'/existing.txt','search_regex':'ready','timeout':2})])
    case('wait_for_absent_timeout',[task('wait','wait_for',{'path':REMOTE+'/existing.txt','state':'absent','timeout':1})],expected=1)
    case('wait_for_port_default_host',[task('wait','wait_for',{'port':22,'timeout':2})])
    case('wait_for_port_stopped_timeout',[task('wait','wait_for',{'host':HOST,'port':22,'state':'stopped','timeout':1})],expected=1)
    for plugin in ['shell','expect']:
        args={'command':'python3 '+Q(REMOTE+'/dialog.py'),'end_prompt':'ANSWER=live-answer','timeout':3}
        if plugin=='shell':args['expect_pairs']=[{'prompt':'Enter token:','answer':'live-answer'}]
        else:args['responses']={'Enter token:':'live-answer'}
        field = 'stdout' if plugin == 'shell' else 'output'
        case('interactive_'+plugin,[task('dialog',plugin,args,register='dialog'), assertion("dialog."+field+".contains('ANSWER=live-answer')")])


def system_cases():
    global CURRENT_CATEGORY
    CURRENT_CATEGORY = 'user_cron_become'
    args={'name':TEST_USER,'state':'present','home':REMOTE+'/home','shell':'/bin/bash','comment':'Mini live test'}
    case('user_create',[task('create user','user',args)],verify=lambda _:remote('id '+Q(TEST_USER)))
    case('user_idempotent',[task('same user','user',args)],verify=state_is('ok','user'))
    modified=dict(args,shell='/bin/sh',comment='Updated live test')
    case('user_modify_multiple_fields',[task('modify user','user',modified)],verify=lambda _:require(remote('getent passwd '+Q(TEST_USER)).split(':')[4:7]==['Updated live test',REMOTE+'/home','/bin/sh'],'user attributes incorrect'))
    cron={'name':PREFIX,'user':TEST_USER,'minute':'0','hour':'0','day':'1','month':'1','job':'/bin/true','disabled':True}
    case('cron_create_disabled',[task('cron','cron',cron)],verify=lambda _:require(PREFIX in remote('crontab -u '+Q(TEST_USER)+' -l'),'cron not written'))
    case('cron_idempotent',[task('cron','cron',cron)],verify=state_is('ok','cron'))
    case('cron_delete',[task('cron','cron',dict(name=PREFIX,user=TEST_USER,state='absent'))],verify=lambda _:require(PREFIX not in remote('crontab -u '+Q(TEST_USER)+' -l'),'cron not deleted'))
    case('cron_absent_idempotent',[task('cron','cron',dict(name=PREFIX,user=TEST_USER,state='absent'))],verify=state_is('ok','cron'))
    case('become_sudo_shell',[shell('id -un',become=True,become_user=TEST_USER,become_method='sudo',register='identity'),assertion("identity.stdout == '"+TEST_USER+"\\n'")])
    case('become_su_shell',[shell('id -un',become=True,become_user=TEST_USER,become_method='su',register='identity'),assertion("identity.stdout == '"+TEST_USER+"\\n'")])
    case('user_delete',[task('delete user','user',dict(name=TEST_USER,state='absent'))],verify=lambda _:remote('! id '+Q(TEST_USER)+' >/dev/null 2>&1'))
    case('user_absent_idempotent',[task('delete missing user','user',dict(name=TEST_USER,state='absent'))],verify=state_is('ok','user'))
    CURRENT_CATEGORY='system_services'
    unit='[Unit]\nDescription=FleetKite isolated live test\n[Service]\nType=simple\nExecStart=/usr/bin/sleep infinity\n[Install]\nWantedBy=multi-user.target\n'
    write_remote('/etc/systemd/system/'+UNIT,unit)
    case('systemd_start_reload',[task('service','systemd',dict(name=UNIT,state='started',daemon_reload=True))],verify=lambda _:require(remote('systemctl is-active '+Q(UNIT))=='active','unit not active'))
    case('systemd_idempotent',[task('service','systemd',dict(name=UNIT,state='started'))],verify=state_is('ok','systemd'))
    case('systemd_enable',[task('service','systemd',dict(name=UNIT,enabled=True))],verify=lambda _:require(remote('systemctl is-enabled '+Q(UNIT))=='enabled','not enabled'))
    case('systemd_disable',[task('service','systemd',dict(name=UNIT,enabled=False))],verify=lambda _:require(remote('systemctl is-enabled '+Q(UNIT),allow_fail=True)=='disabled','not disabled'))
    case('systemd_restart',[task('service','systemd',dict(name=UNIT,state='restarted'))],verify=lambda _:require(remote('systemctl is-active '+Q(UNIT))=='active','not active'))
    case('service_stop',[task('service','service',dict(name=UNIT,state='stopped'))],verify=lambda _:require(remote('systemctl is-active '+Q(UNIT),allow_fail=True)=='inactive','not inactive'))
    case('service_start',[task('service','service',dict(name=UNIT,state='started'))],verify=lambda _:require(remote('systemctl is-active '+Q(UNIT))=='active','not active'))
    case('service_idempotent',[task('service','service',dict(name=UNIT,state='started'))],verify=state_is('ok','service'))
    case('service_boolean_enable',[task('service','service',dict(name=UNIT,enabled=True))],verify=lambda _:require(remote('systemctl is-enabled '+Q(UNIT))=='enabled','boolean enabled ignored'))
    case('service_check_no_stop',[task('service','service',dict(name=UNIT,state='stopped'))],flags=['--check'],verify=lambda _:require(remote('systemctl is-active '+Q(UNIT))=='active','check stopped service'))
    CURRENT_CATEGORY='package_and_container'
    case('yum_existing_package',[task('package','yum',dict(name='bash',state='present'))],verify=state_is('ok','yum'))
    case('yum_missing_absent',[task('package','yum',dict(name=PREFIX,state='absent'))],verify=state_is('ok','yum'))
    case('yum_check_no_install',[task('package','yum',dict(name=PREFIX,state='present'))],flags=['--check'],verify=lambda _:require('is not installed' in remote('rpm -q '+Q(PREFIX),allow_fail=True),'check installed package'))
    git_was_missing = 'is not installed' in remote('rpm -q git-core',allow_fail=True)
    if git_was_missing:
        write_remote(REMOTE+'/restore-git-absence','yes')
        case('yum_install_git_core',[task('install test tool','yum',dict(name='git-core',state='present'))],flags=['--timeout','90s'],timeout=110,verify=lambda _:remote('rpm -q git-core'))
    case('yum_installed_git_idempotent',[task('git package','yum',dict(name='git-core',state='present'))],verify=state_is('ok','yum'))
    if remote('command -v git || true'):
        remote('git init -q --bare --initial-branch=main '+Q(REMOTE+'/repo.git')+' && git init -q --initial-branch=main '+Q(REMOTE+'/seed')+' && cd '+Q(REMOTE+'/seed')+' && printf first > version.txt && git add version.txt && git -c user.name=Mini -c user.email=mini@example.invalid commit -qm first && git remote add origin '+Q(REMOTE+'/repo.git')+' && git push -q origin main')
        git_args=dict(repo=REMOTE+'/repo.git',dest=REMOTE+'/checkout',version='main')
        case('git_clone',[task('clone','git',git_args)],verify=lambda _:require(remote('cat '+Q(REMOTE+'/checkout/version.txt'))=='first','clone content incorrect'))
        case('git_idempotent',[task('clone','git',git_args)],verify=state_is('ok','git'))
        remote('cd '+Q(REMOTE+'/seed')+' && printf second > version.txt && git add version.txt && git -c user.name=Mini -c user.email=mini@example.invalid commit -qm second && git push -q origin main')
        case('git_branch_update',[task('update','git',git_args)],verify=lambda _:require(remote('cat '+Q(REMOTE+'/checkout/version.txt'))=='second','branch fetch did not update worktree'))
        remote('printf dirty > '+Q(REMOTE+'/checkout/version.txt')+'; cd '+Q(REMOTE+'/seed')+' && printf third > version.txt && git add version.txt && git -c user.name=Mini -c user.email=mini@example.invalid commit -qm third && git push -q origin main')
        case('git_dirty_worktree_fails',[task('update','git',git_args)],expected=1,verify=lambda _:require(remote('cat '+Q(REMOTE+'/checkout/version.txt'))=='dirty','dirty worktree overwritten'))
        case('git_force_update',[task('update','git',dict(git_args,force=True))],verify=lambda _:require(remote('cat '+Q(REMOTE+'/checkout/version.txt'))=='third','forced update failed'))
    else:
        skip('git_live_lifecycle','git-core installation unavailable')
    if git_was_missing:
        case('yum_remove_git_core',[task('remove test tool','yum',dict(name='git-core',state='absent'))],flags=['--timeout','60s'],timeout=80,verify=lambda _:require('is not installed' in remote('rpm -q git-core',allow_fail=True),'temporary package not removed'))
    apt_container_cases()
    for plugin in ['podman','docker']:
        name=PREFIX
        image='docker.io/library/nginx:latest'
        case(plugin+'_create',[task('container',plugin,dict(name=name,image=image,state='started'))],verify=lambda _:require(remote(plugin+' inspect --format '+Q('{{.State.Running}}')+' '+Q(name)+' 2>/dev/null')=='true','container not running'))
        case(plugin+'_idempotent',[task('container',plugin,dict(name=name,image=image,state='started'))],verify=state_is('ok',plugin))
        case(plugin+'_stop',[task('container',plugin,dict(name=name,image=image,state='stopped'))],verify=lambda _:require(remote(plugin+' inspect --format '+Q('{{.State.Running}}')+' '+Q(name)+' 2>/dev/null')=='false','container still running'))
        case(plugin+'_start_existing',[task('container',plugin,dict(name=name,image=image,state='started'))],verify=lambda _:require(remote(plugin+' inspect --format '+Q('{{.State.Running}}')+' '+Q(name)+' 2>/dev/null')=='true','container not restarted'))
        case(plugin+'_remove',[task('container',plugin,dict(name=name,state='absent'))],verify=lambda _:require(remote(plugin+' container exists '+Q(name)+' 2>/dev/null; printf %s $?')=='1','container still exists'))
        case(plugin+'_absent_idempotent',[task('container',plugin,dict(name=name,state='absent'))],verify=state_is('ok',plugin))


def apt_container_cases():
    global CURRENT_CATEGORY
    CURRENT_CATEGORY='apt_in_isolated_debian'
    name=PREFIX+'-apt'
    remote('podman run -d --name '+Q(name)+' --network none --entrypoint /bin/sleep docker.io/library/nginx:latest infinity')
    if not remote('podman exec '+Q(name)+' sh -c '+Q('command -v apt-get; command -v dpkg-deb')):
        skip('apt_live_lifecycle','existing image lacks apt or dpkg-deb');return
    key=WORK/'apt-test-key'
    if not key.exists():
        subprocess.run(['ssh-keygen','-q','-t','ed25519','-N','','-f',str(key)],check=True)
    write_remote(REMOTE+'/apt_authorized_keys',key.with_suffix('.pub').read_text())
    remote('chmod 600 '+Q(REMOTE+'/apt_authorized_keys'))
    wrapper='#!/bin/sh\nexec /usr/bin/podman exec -i '+Q(name)+' /bin/sh -c "$SSH_ORIGINAL_COMMAND"\n'
    write_remote(REMOTE+'/apt-wrapper',wrapper);remote('chmod 700 '+Q(REMOTE+'/apt-wrapper'))
    port=int(remote("python3 -c 'import socket;s=socket.socket();s.bind((\"127.0.0.1\",0));print(s.getsockname()[1]);s.close()'"))
    sshd='Port '+str(port)+'\nListenAddress 127.0.0.1\nHostKey /etc/ssh/ssh_host_ed25519_key\nPidFile '+REMOTE+'/sshd.pid\nAuthorizedKeysFile '+REMOTE+'/apt_authorized_keys\nStrictModes no\nPasswordAuthentication no\nPermitRootLogin prohibit-password\nUsePAM no\nForceCommand '+REMOTE+'/apt-wrapper\nAllowTcpForwarding no\n'
    write_remote(REMOTE+'/sshd_config',sshd)
    remote('/usr/sbin/sshd -t -f '+Q(REMOTE+'/sshd_config')+' && /usr/sbin/sshd -f '+Q(REMOTE+'/sshd_config')+' -E '+Q(REMOTE+'/sshd.log'))
    env=dict(os.environ,FLEETKITE_TEST_FORWARD_TARGET='127.0.0.1:'+str(port))
    forward=subprocess.Popen([SSH],env=env,stdout=subprocess.PIPE,stderr=subprocess.PIPE,text=True)
    try:
        address=forward.stdout.readline().strip()
        require(':' in address,'SSH tunnel did not start')
        localport=int(address.rsplit(':',1)[1])
        public=remote('cat /etc/ssh/ssh_host_ed25519_key.pub').split()
        with Path(KNOWN).open('a') as stream:stream.write('[127.0.0.1]:'+str(localport)+' '+' '.join(public[:2])+'\n')
        cfg=config();cfg['global']['default_password']='';cfg['global']['default_key_path']=str(key);cfg['servers']=[dict(ip='127.0.0.1',port=localport,user='root')]
        def aptcase(test,args,**kwargs):
            current=copy.deepcopy(cfg);current['plays'][0]['tasks']=[task('apt package','apt',args)];return case(test,cfg=current,**kwargs)
        json_cfg=copy.deepcopy(cfg);json_cfg['plays'][0]['tasks']=[shell('printf json-input-ok')]
        case('cli_json_input_key_auth',cfg=json_cfg,stdin_config=True,contains=['json-input-ok'])
        aptcase('apt_existing_package',dict(name='bash',state='present'),verify=state_is('ok','apt'))
        aptcase('apt_missing_absent',dict(name='ma-cli-not-installed',state='absent'),verify=state_is('ok','apt'))
        # A tiny locally built package has no network/dependencies or maintainer scripts.
        control='Package: ma-cli-fixture\nVersion: 1.0\nSection: misc\nPriority: optional\nArchitecture: all\nMaintainer: Mini Test <mini@example.invalid>\nDescription: disposable CLI integration fixture\n'
        build='mkdir -p /tmp/fixture/DEBIAN /tmp/fixture/usr/share/ma-cli-fixture && printf %s '+Q(control)+' > /tmp/fixture/DEBIAN/control && printf fixture > /tmp/fixture/usr/share/ma-cli-fixture/data && dpkg-deb --build /tmp/fixture /tmp/fixture.deb'
        remote('podman exec '+Q(name)+' sh -c '+Q(build))
        aptcase('apt_install_local_deb',dict(name='/tmp/fixture.deb',state='present'),flags=['--timeout','30s'],verify=lambda _:remote('podman exec '+Q(name)+' dpkg -s ma-cli-fixture'))
        aptcase('apt_installed_idempotent',dict(name='ma-cli-fixture',state='present'),verify=state_is('ok','apt'))
        aptcase('apt_check_no_remove',dict(name='ma-cli-fixture',state='absent'),flags=['--check'],verify=lambda _:remote('podman exec '+Q(name)+' dpkg -s ma-cli-fixture'))
        aptcase('apt_remove_package',dict(name='ma-cli-fixture',state='absent'),flags=['--timeout','30s'],verify=lambda _:remote('podman exec '+Q(name)+' sh -c '+Q('! dpkg -s ma-cli-fixture >/dev/null 2>&1')))
    finally:
        forward.terminate()
        try:forward.communicate(timeout=5)
        except subprocess.TimeoutExpired:forward.kill();forward.communicate()


def advanced_cases():
    global CURRENT_CATEGORY
    CURRENT_CATEGORY='includes_roles_inventory'
    varsfile=WORK/'vars.yml';varsfile.write_text('extra_value: 42\n')
    include=WORK/'tasks.yml';include.write_text('- name: included task\n  type: shell\n  args:\n    command: "touch '+REMOTE+'/included"\n')
    case('include_vars',[task('vars','include_vars',{'file':str(varsfile)}),assertion('extra_value == 42')])
    case('include_vars_relative',[task('relative vars','include_vars',{'file':'vars.yml'}),assertion('extra_value == 42')])
    case('include_tasks_relative',[task('relative include','include_tasks',{'file':'tasks.yml'})],verify=lambda _:remote('test -f '+Q(REMOTE+'/included')))
    case('include_tasks',[task('include','include_tasks',{'file':str(include)})],verify=lambda _:remote('test -f '+Q(REMOTE+'/included')))
    case('include_when_false',[task('skip include','include_tasks',{'file':str(include)},when='false')],verify=lambda _:require('Executing task' in _, 'task trace missing'))
    role=WORK/'roles'/'demo'/'tasks';role.mkdir(parents=True,exist_ok=True)
    (role/'main.yml').write_text('- name: role task\n  type: shell\n  args:\n    command: "touch '+REMOTE+'/role"\n')
    handler_file=REMOTE+'/handler'
    cfg=config([shell('true',notify=['live handler'])]);cfg['handlers']=[shell('touch '+Q(handler_file),name='live handler')]
    case('global_handlers_notify',cfg=cfg,verify=lambda _:remote('test -f '+Q(handler_file)))
    cfg=config();cfg['plays'][0]['roles']=['demo']
    case('role_resolution',cfg=cfg,verify=lambda _:remote('test -f '+Q(REMOTE+'/role')))
    cfg=config([shell('printf inventory-okay')]);cfg['servers']=[];cfg['inventory']={'web':{'hosts':[HOST],'vars':{'user':USER,'password':PASSWORD,'environment':'live'}}};cfg['plays'][0]['hosts']='web'
    case('inventory_groups_vars',cfg=cfg,contains=['inventory-okay'])
    case('inventory_host_variables',cfg=dict(cfg,plays=[dict(name='vars',hosts='web',tasks=[assertion("environment == 'live'")])]))
    CURRENT_CATEGORY='downloads'
    # An isolated loopback HTTP server tests authenticated headers and checksum validation.
    port=int(remote("python3 -c 'import socket;s=socket.socket();s.bind((\"127.0.0.1\",0));print(s.getsockname()[1]);s.close()'"))
    server="import http.server\nimport sys\nclass Handler(http.server.BaseHTTPRequestHandler):\n def do_GET(self):\n  if self.path == '/private' and self.headers.get('X-Test') != 'live':\n   self.send_response(403);self.end_headers();return\n  self.send_response(200);self.end_headers();self.wfile.write(b'live download\\n')\n def log_message(self,*args): pass\nhttp.server.HTTPServer(('127.0.0.1',int(sys.argv[1])),Handler).serve_forever()\n"
    write_remote(REMOTE+'/web_fixture.py',server)
    remote('systemd-run --quiet --unit='+Q(PREFIX+'-http')+' /usr/bin/python3 '+Q(REMOTE+'/web_fixture.py')+' '+str(port))
    time.sleep(.3)
    url='http://127.0.0.1:'+str(port)+'/private'
    digest=hashlib.sha256(b'live download\n').hexdigest()
    args=dict(url=url,dest=REMOTE+'/downloaded',headers={'X-Test':'live'},checksum='sha256:'+digest)
    case('get_url_header_checksum',[task('download','get_url',args)],verify=lambda _:require(remote('sha256sum '+Q(REMOTE+'/downloaded')).split()[0]==digest,'download hash mismatch'))
    case('get_url_idempotent',[task('download','get_url',args)],verify=state_is('ok','get_url'))
    wrong=dict(args,checksum='sha256:'+'0'*64,force=True)
    case('get_url_bad_checksum_preserves_old',[task('download','get_url',wrong)],expected=1,verify=lambda _:require(remote('sha256sum '+Q(REMOTE+'/downloaded')).split()[0]==digest,'failed checksum overwrote destination'))
    case('get_url_bad_http_status',[task('download','get_url',dict(url=url,dest=REMOTE+'/forbidden'))],expected=1,verify=lambda _:remote('test ! -e '+Q(REMOTE+'/forbidden')))
    case('wait_for_remote_loopback',[task('wait','wait_for',dict(host='127.0.0.1',port=port,timeout=2))])
    CURRENT_CATEGORY='safety'
    cfg=config([task('denied upload','transfer_file',{'local_path':str(WORK/'payload.txt'),'remote_path':REMOTE+'/outside/file'})]);cfg['global']['transfer_security']={'allowed_directories':[REMOTE+'/data'],'max_file_size':100}
    case('transfer_allowlist_rejects',cfg=cfg,expected=1,verify=lambda _:remote('test ! -e '+Q(REMOTE+'/outside/file')))
    cfg=config([task('size','transfer_file',{'local_path':str(WORK/'payload.txt'),'remote_path':REMOTE+'/oversize'})]);cfg['global']['transfer_security']={'max_file_size':2}
    case('transfer_max_size_rejects',cfg=cfg,expected=1,verify=lambda _:remote('test ! -e '+Q(REMOTE+'/oversize')))
    case('when_invalid_does_not_execute',[shell('touch '+Q(REMOTE+'/invalid-condition'),when='missing_variable == true')],expected=1,verify=lambda _:remote('test ! -e '+Q(REMOTE+'/invalid-condition')))
    case('failed_when_invalid_is_error',[shell('true',failed_when='missing_variable == true')],expected=1)
    case('until_invalid_is_error',[shell('true',register='r',until='missing_variable == true',retries=2,delay=1)],expected=1)


def cleanup():
    try:
        # Only per-run resources; never touch unrelated units, accounts or containers.
        command='''systemctl stop {httpunit} 2>/dev/null || true
systemctl stop {unit} 2>/dev/null || true
systemctl disable {unit} 2>/dev/null || true
systemctl reset-failed {unit} {httpunit} 2>/dev/null || true
rm -f /etc/systemd/system/{unit}
systemctl daemon-reload
crontab -u {user} -r 2>/dev/null || true
if id {user} >/dev/null 2>&1; then userdel {user}; fi
if getent group {user} >/dev/null 2>&1; then groupdel {user}; fi
rm -f -- /var/spool/mail/{user} /var/spool/cron/{user}
if test -f {base}/sshd.pid; then kill "$(cat {base}/sshd.pid)" 2>/dev/null || true; fi
podman rm -f {aptcontainer} >/dev/null 2>&1 || true
for engine in podman docker; do if command -v "$engine" >/dev/null 2>&1; then "$engine" rm -f {container} >/dev/null 2>&1 || true; fi; done
if test -f {base}/restore-git-absence; then yum remove -y git-core >/dev/null 2>&1; fi
if test -f {base}/http.pid; then kill "$(cat {base}/http.pid)" 2>/dev/null || true; fi
rm -rf -- {base}
'''.format(unit=Q(UNIT),httpunit=Q(PREFIX+'-http'),user=Q(TEST_USER),container=Q(PREFIX),aptcontainer=Q(PREFIX+'-apt'),base=Q(REMOTE))
        remote(command, timeout=30)
        RESULTS.append(dict(name='cleanup',category='cleanup',status='passed'))
    except Exception as error:
        RESULTS.append(dict(name='cleanup',category='cleanup',status='failed',error=clean(str(error))))
    persist()


if __name__=='__main__':
    print('Testing',HOST,'isolated prefix',PREFIX,flush=True)
    try:
        prepare();core_cases();file_cases();advanced_cases();system_cases()
    except Exception as error:
        RESULTS.append(dict(name='fixture_setup',category=CURRENT_CATEGORY,status='failed',error=clean(str(error))))
        persist()
        print('FAILED fixture_setup',clean(str(error)),flush=True)
    finally:
        cleanup()
    print(json.dumps(json.loads((REPORT/'summary.json').read_text())['totals']),flush=True)
    raise SystemExit(1 if any(r['status']=='failed' for r in RESULTS) else 0)
