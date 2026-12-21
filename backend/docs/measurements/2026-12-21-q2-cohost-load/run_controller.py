#!/usr/bin/env python3
"""Execute the registered Q2 co-host run after preflight succeeds."""
import datetime as dt
import json
import os
import ipaddress
import urllib.request
import secrets
import time
from pathlib import Path

import session3 as s3

ROOT = Path(__file__).resolve().parent
RESULTS = s3.RESULTS
os.environ.setdefault('Q2CO_ADDRESS_DISCOVERY_URL', 'https://checkip.amazonaws.com')


def now():
    return dt.datetime.now(dt.timezone.utc).isoformat()


def put_helpers(session):
    session.put(session.server, 'standard-arm.sh', (ROOT / 'standard-arm.sh').read_bytes())
    session.put(session.server, 'host-sampler.py', (ROOT / 'host-sampler.py').read_bytes())
    session.put(session.generator, 'standard-gen.sh', (ROOT / 'standard-gen.sh').read_bytes())
    session.ssh(session.server, 'chmod 700 ' + s3.previous.shlex.quote(s3.BASE + '/standard-arm.sh'))
    session.ssh(session.generator, 'chmod 700 ' + s3.previous.shlex.quote(s3.BASE + '/standard-gen.sh'))


def run_arm(session, run_id, players, seconds, targets):
    session.hold('renew', 'before-' + run_id)
    if session.cd('run-' + run_id):
        raise RuntimeError('cd active during run ' + run_id)
    start = session.ssh(session.server, 'bash %s/standard-arm.sh run-start %s q2co' % (s3.BASE, run_id), check=False, timeout=300)
    time.sleep(10)
    gen = session.ssh(session.generator, 'GS_HOST=%s bash %s/standard-gen.sh %s %s %s %s' %
                      (session.server.get('PrivateIpAddress'), s3.BASE, run_id, players, seconds, targets),
                      check=False, timeout=seconds + 180)
    stop = session.ssh(session.server, 'bash %s/standard-arm.sh run-stop %s' % (s3.BASE, run_id), check=False, timeout=180)
    session.pull(session.server, s3.BASE + '/runs/' + run_id, 'server/' + run_id)
    session.pull(session.generator, s3.BASE + '/runs/' + run_id, 'generator/' + run_id)
    session.ssh(session.server, 'rm -rf %s/runs/%s' % (s3.BASE, run_id), check=False)
    session.ssh(session.generator, 'rm -rf %s/runs/%s' % (s3.BASE, run_id), check=False)
    session.event('run-finished', run=run_id, players=players, targets=targets,
                  start_exit=start.returncode, generator_exit=gen.returncode, stop_exit=stop.returncode)
    if start.returncode or gen.returncode or stop.returncode:
        raise RuntimeError('run command failed: ' + run_id)
    time.sleep(30)


def execute():
    # Earlier blocked attempts already wrote append-only top-level evidence;
    # keep this continuation isolated while retaining the registered root.
    attempt_results = RESULTS / 'session3-run10'
    s3.previous.p.RESULTS = attempt_results
    session = s3.previous.Session()
    outcome, reason = 'SUCCEEDED', None
    try:
        session.preflight()
        session.check_clock(session.server, 'server-setup')
        session.hold('take', 'taken')
        blob = session.build()
        session.hold('renew', 'before-generator')
        with urllib.request.urlopen(os.environ['Q2CO_ADDRESS_DISCOVERY_URL'], timeout=20) as response:
            operator_ip = str(ipaddress.IPv4Address(response.read().decode().strip()))
        session.add_rule(session.generator, 'tcp', 22, operator_ip + '/32', 'generator-ssh-prestart')
        try:
            session.start_generator(blob)
        except Exception as exc:
            if 'clock' not in str(exc).lower() or not session.started_generator:
                raise
            # A fresh cloud boot can take a short interval to discipline NTP;
            # continue only once the registered offset and leap checks pass.
            for _ in range(12):
                time.sleep(10)
                try:
                    session.check_clock(session.generator, 'generator-retry')
                    session.ssh(session.generator, 'mkdir -m 700 ' + s3.previous.shlex.quote(s3.BASE))
                    session.generator_dir_created = True
                    session.put(session.generator, 'loadtest', blob)
                    session.event('generator-ready-after-clock-wait', state='running')
                    break
                except Exception:
                    continue
            else:
                raise
        setup = session.server_setup()
        put_helpers(session)
        session.hold('renew', 'before-provision')
        for port in (setup['ports'][2], setup['ports'][18]):
            session.add_rule(session.server, 'udp', port, session.generator['PrivateIpAddress'] + '/32', 'game-udp')
        session.tenant_attempted = True
        provision = session.remote('provision', check=False)
        s3.previous.write('session/provision-output.json', {'at': now(), 'exit': provision.returncode,
            'stdout': provision.stdout.decode(errors='replace'), 'stderr': provision.stderr.decode(errors='replace')})
        if provision.returncode:
            raise RuntimeError('provision failed')
        started = session.remote('start', check=False, timeout=600)
        s3.previous.write('tenant/start-output.json', {'at': now(), 'exit': started.returncode,
            'stdout': started.stdout.decode(errors='replace'), 'stderr': started.stderr.decode(errors='replace')})
        if started.returncode:
            raise RuntimeError('tenant start failed')
        vals = dict(line.split('=', 1) for line in session.remote('secrets').stdout.decode().splitlines() if '=' in line)
        jwt = secrets.token_hex(32)
        s3.previous.p.KNOWN.update(vals.values())
        s3.previous.p.KNOWN.add(jwt)
        session.ssh(session.generator, 'mkdir -m 700 %s/env' % s3.BASE)
        session.put(session.generator, 'env/q2co.env', ('JOIN_TOKEN_SECRET=%s\nTRANSPORT_KEY=%s\nJWT_SECRET=%s\n' %
                    (vals['JOIN_TOKEN_SECRET'], vals['TRANSPORT_KEY'], jwt)).encode(), '600')
        s3.previous.write('session/timed-start.txt', now() + '\n')
        run_arm(session, 'q2co-20261221-c0-r1', 0, 70, 'none')
        for idx in (1, 2, 3):
            run_arm(session, 'q2co-20261221-A-r%d' % idx, 25, 60, 'map01')
            run_arm(session, 'q2co-20261221-B-r%d' % idx, 25, 60, 'both')
        run_arm(session, 'q2co-20261221-Ap-r1', 25, 60, 'map02')
        run_arm(session, 'q2co-20261221-c0-r2', 0, 70, 'none')
        s3.previous.write('section8-run-results.json', {'at': now(), 'status': 'COMPLETE',
            'verdict': 'PASS_PENDING_ANALYSIS'})
    except Exception as exc:
        outcome, reason = 'BLOCKED', s3.previous.p.mask(str(exc))
        s3.previous.write('section8-blocked.json', {'at': now(), 'status': outcome, 'reason': reason})
        session.event('blocked', reason=reason)
    finally:
        if session.generator and session.generator_dir_created:
            try:
                session.ssh(session.generator, 'find %s/env -type f -exec shred -u {} + 2>/dev/null || true' % s3.BASE, check=False)
            except Exception:
                pass
        session.cleanup()
        summary = {'status': outcome, 'reason': reason, 'at': now(),
                   'evidence_root': str(attempt_results.relative_to(s3.previous.REPO)),
                   'result_files': len(list(attempt_results.glob('generator/*/q2co-*/result.json'))),
                   'verdict': 'INCONCLUSIVE' if outcome != 'SUCCEEDED' else 'PASS_PENDING_ANALYSIS'}
        s3.previous.write('summary.json', summary)
    print(outcome, reason or '')


if __name__ == '__main__':
    execute()
