#!/bin/sh
set -eu
[ "$#" -eq 0 ] || { echo '不接受参数' >&2; exit 2; }
cd "$(dirname "$0")/../../../.."
export TMPDIR="$(mktemp -d)"
export GOTOOLCHAIN=local GOPROXY=off GIT_OPTIONAL_LOCKS=0 TEST_TELEMETRY_DIR="$(mktemp -d)"
go build -o "$TMPDIR/ariadne" ./cmd/ariadne
/usr/bin/python3 -I - "$TMPDIR" <<'PY'
from pathlib import Path
import http.client
import json
import os
import pty
import re
import shutil
import subprocess
import sys

root = Path(sys.argv[1]).resolve(strict=True)
runs, work, output = (root / name for name in ('runs', 'workspace', 'fixtures'))
for directory in (runs, work, output):
    directory.mkdir()
source = Path.cwd() / 'examples/p02-three-maps'
if source != source.resolve(strict=True):
    raise ValueError('样例根路径不符')
if any(p.is_symlink() for p in source.rglob('*')):
    raise ValueError('样例内含符号链接')
manifests = [p for p in source.glob('*/*.manifest.json') if not p.name.startswith('._')]
if len(manifests) != 10:
    raise ValueError('应有十份合成清单')
for file in manifests:
    manifest = json.loads(file.read_bytes())
    if manifest['synthetic'] is not True or not manifest['files']:
        raise ValueError(file.name)
    for entry in manifest['files']:
        path = Path(entry['path'])
        if path.is_absolute() or '..' in path.parts or not (file.parent / path).is_file():
            raise ValueError(path)
        (file.parent / path).resolve(strict=True).relative_to(file.parent)
shutil.copytree(source, root / 'samples', ignore=shutil.ignore_patterns('._*'))
if any(runs.iterdir()) or any(work.iterdir()):
    raise ValueError('运行目录或工作区非空')

binary = root / 'ariadne'
locations = ['-runs', runs, '-workspace', work]
actor = 'synthetic-test（非研究者）'
note = '合成 fixture，非研究者授權'

def save(role, raw):
    # Preserve Go key order and escapes for the dispatcher byte digests.
    raw = raw.rstrip(b'\n').replace(bytes(runs), b'<RUNS>').replace(bytes(work), b'<WORKSPACE>')
    if bytes(root) in raw or bytes(Path.cwd()) in raw:
        raise ValueError('未移除本机路径 ' + role)
    data = json.loads(raw)
    (output / (role + '.json')).write_bytes(raw)
    return data

def baseline(name):
    path = root / 'samples' / (name + '.manifest.json')
    line = subprocess.check_output([binary, 'baseline', 'run', '-manifest', path, '-runs', runs], text=True)
    return re.fullmatch(r'run (\S+) sha256 [a-f0-9]{64}', line.strip())[1]

base = baseline('t01/base')
merge = baseline('v86/merge')
# The only HTTP call makes the actual P02 selection in this empty workspace.
with subprocess.Popen([binary, 'serve', *locations], stdin=subprocess.PIPE, stdout=subprocess.PIPE) as core:
    try:
        hello = json.loads(core.stdout.readline())
        port = re.fullmatch(r'http://127\.0\.0\.1:(\d+)', hello['url'])[1]
        conn = http.client.HTTPConnection('127.0.0.1', int(port), timeout=30)
        context = dict(study='t01', branch='base', run=base, map='tree', object=dict(kind='record', id='c00650'),
                       anchor=dict(term='x'), sample=['08-2025-05'], time={'from':'2025-05','to':'2025-05'})
        body = dict(request_id='1'*32, note=note, context=context,
                    items=[dict(run=base, record=k, start=0, end=2) for k in ['c00638', 'c00650']])
        conn.request('POST', '/v1/selections', json.dumps(body),
                     {'Authorization':'Bearer '+hello['token'], 'Content-Type':'application/json'})
        res = conn.getresponse()
        if res.status != 201:
            raise ValueError(res.read())
        selection = save('selection', res.read())['id']
        conn.close()
        save('selection_saved', (work / 'selections' / selection / 'selection.json').read_bytes())
    finally:
        core.stdin.close()
        try:
            core.wait(timeout=10)
        except subprocess.TimeoutExpired:
            core.kill()
            raise

def branch(role, action, *flags, payload=None, code=0):
    cmd = [binary, 'branch', *action.split(), *locations, *flags]
    if payload is not None:
        file = root / 'input.json'
        file.write_text(json.dumps(payload))
        cmd.extend(['-in', file])
    if action == 'authorize':
        cmd.extend(['-by', actor, '-note', note])
        master, slave = pty.openpty()
        try:
            os.write(master, '我授权运行这些提案\n'.encode())
            result = subprocess.run(cmd, stdin=slave, capture_output=True, timeout=90)
        finally:
            os.close(master)
            os.close(slave)
    else:
        result = subprocess.run(cmd, stdin=subprocess.DEVNULL, capture_output=True)
    if result.returncode != code:
        raise RuntimeError((role, result.returncode, result.stderr.decode()))
    if code == 2:
        return save(role, (work / 'refusals.jsonl').read_bytes())
    return save(role, result.stdout)

answers = {q:dict(value='undetermined', basis='仅有同文，证据不足') for q in
           'duplicate_capture same_account same_event same_phenomenon original_speaker text_source'.split()}
judgment = dict(selection=selection, answers=answers, missing_evidence=['独立事件记录'])
j = branch('judgment_v1', 'judge', payload=judgment)
answers['same_account'] = dict(value='no', basis='账号字段不同')
branch('judgment_v2', 'judge', payload=dict(judgment, supersedes=1))

def propose(name, scope, change=None, **extra):
    req = dict(request_id=('%032x' % ['group','record','keep','definition','cell'].index(name)), reason='合成核对：'+name,
               label=name, purpose='检查范围', created_by=actor, scope=scope,
               changes=[change] if change else [], base=dict(run=base if scope in ('group','record') else merge))
    if req['base']['run'] == base:
        req.update(selection=dict(id=selection), judgment=dict(id=j['id'], version=1))
    p = branch(name+'_proposal', 'propose', payload=dict(req, **extra))
    branch(name+'_preview_v1', 'preview', '-proposal', p['id'])
    return p['id']

group = propose('group','group',dict(lever='restore', add=['08-2025-05']))
branch('group_preview_v2','preview','-proposal',group)
record = propose('record','record',dict(lever='restore_record', add=['c00650']))
keep = propose('keep','batch',dict(lever='dedupe', old='merge', new='keep'))
definition = propose('definition','definition',dict(lever='definition', old='a', new='b'))
cell = propose('cell','cell',parents=[keep, definition])
branch('refusal','run','-proposal',group,'-by',actor,'-request-id','2'*32,code=2)
auth = branch('local_auth','authorize',payload=[dict(proposal=p,version=1) for p in (group,record)])
gap = branch('cell_auth','authorize','-proposal',cell,'-preview','1')
for index,(role,p,a) in enumerate([('group',group,auth),('record',record,auth),('cell',cell,gap)]):
    rid = str(index+3)*32
    r = branch(role+'_result','run','-by',actor,'-proposal',p,'-authorization',a['id'],'-request-id',rid,
               code=1 if p == cell else 0)
    save(role+'_use', next((work/'authorizations'/a['id']/'uses').glob('*/'+rid+'.json')).read_bytes())
    if p != cell:
        branch(role+'_adoption','adopt','-proposal',p,'-run',r['run'],'-by',actor)

s = branch('sweep','sweep create','-base',base,'-lever','restore','-each','unit')
flags = ['-sweep',s['id']]
branch('before','sweep summary',*flags)
a = branch('sweep_auth','authorize',*flags)
flags.extend(['-authorization',a['id']])
branch('sweep_result','sweep run',*flags,'-request-id','6'*32)
branch('after','sweep summary',*flags)
collections = {'proposals': {}, 'previews': {}, 'uses': {}}
for item in s['entries']:
    folder = work/'proposals'/item['proposal']
    key = item['key']
    collections['proposals'][key] = (folder/'proposal.json').read_bytes()
    collections['previews'][key] = (folder/'previews/1/preview.json').read_bytes()
    collections['uses'][key] = next((work/'authorizations'/a['id']/'uses').glob('*/'+key+'.json')).read_bytes()
for kind, objects in collections.items():
    save('sweep_'+kind, b'{' + b','.join(json.dumps(k).encode()+b':'+v for k,v in objects.items()) + b'}')
print(output)
PY
