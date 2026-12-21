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
from concurrent.futures import ThreadPoolExecutor
import time
import json
import hashlib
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
    # Retain the real table in memory for verify, redact its fixed launcher only on export.
    raw = raw.replace(b'/usr/bin/python3', b'<PYTHON>')
    (output / (role + '.json')).write_bytes(raw)
    return data

def baseline(name):
    path = root / 'samples' / (name + '.manifest.json')
    line = subprocess.check_output([binary, 'baseline', 'run', '-manifest', path, '-runs', runs], text=True)
    return re.fullmatch(r'run (\S+) sha256 [a-f0-9]{64}', line.strip())[1]

base = baseline('t01/base')
merge = baseline('v86/merge')
restore = baseline('t01/restore-one')
spec = json.loads(Path('examples/p03-bounds/t03.json').read_bytes())

def request(role, path, body=None, status=200):
    conn = http.client.HTTPConnection('127.0.0.1', port, timeout=480)
    try:
        conn.request('GET' if body is None else 'POST', '/v1/'+path,
                     None if body is None else json.dumps(body),
                     {'Authorization':'Bearer '+hello['token'], 'Content-Type':'application/json'})
        reply = conn.getresponse()
        raw = reply.read()
        if reply.status != status:
            raise RuntimeError((role, reply.status, raw.decode()[:500]))
        return save(role, raw) if role else json.loads(raw)
    finally:
        conn.close()

def write(role, path, status=200, retry=None, **fields):
    rid = hashlib.sha256((retry or role).encode()).hexdigest()[:32]
    return request(role, path, dict(fields, request_id=rid), status)

def capture_pending(role, post, target, auth, slot):
    # GET is read-only and does not take the dispatcher lock. Capture the
    # actual reservation before its result, without editing the ledger.
    with ThreadPoolExecutor(max_workers=1) as pool:
        future = pool.submit(post)
        reservation = work / 'authorizations' / auth / 'uses/0' / (slot+'.json')
        while not reservation.exists() and not future.done():
            time.sleep(.005)
        snapshot = request(role, 'proposals')
        states = {x['proposal']['id']: x for x in snapshot['proposals']}
        if not any(not use.get('result') for a in states[target]['authorizations'] for use in a['runs']):
            raise RuntimeError('未取得预留中的 HTTP 快照 ' + role)
        return future.result()

def collect():
    for role, run in [('base',base), ('restore_one',restore), ('merge',merge)]:
        request('levers_'+role, 'runs/'+run+'/levers')

    def select(role, run, branch):
        context = dict(study='t01', branch=branch, run=run, map='tree', object=dict(kind='record', id='c00650'),
                       anchor=dict(term='x'), sample=['08-2025-05'], time={'from':'2025-05','to':'2025-05'})
        return write(role, 'selections', 201, note=note, context=context,
                     items=[dict(run=run, record=k, start=0, end=2) for k in ['c00638','c00650']])['id']
    selection = select('selection', base, 'base')
    restore_id = select('restore_selection', restore, 'restore-one')
    request('baseline_tree','tree')
    request('selections','selections')
    for name, run in [('base',base), ('restore_one',restore)]:
        request('coefficient_'+name, 'runs/'+run+'/coefficient')
    saved = request('selection_saved', 'selections/'+selection)
    request('locate_selection','locate',dict(to='tree',context=dict(saved['context'],
            object=dict(kind='selection',id=selection))))
    answers = {q:dict(value='undetermined', basis='仅有同文，证据不足') for q in
               'duplicate_capture same_account same_event same_phenomenon original_speaker text_source'.split()}
    judgment = dict(selection=selection, answers=answers, fields=[], missing_evidence=['独立事件记录'])
    request('judgments_empty','judgments?selection='+selection)
    j = write('judgment_v1','judgments', **judgment)
    answers['same_account'] = dict(value='no', basis='账号字段不同')
    write('judgment_v2','judgments', supersedes=1, **judgment)
    request('judgments','judgments?selection='+selection)

    def propose(name, run, scope, change=None, **extra):
        if scope in ('group','record','product'):
            extra.update(selection=dict(id=selection), judgment=dict(id=j['id'], version=1))
        p = write(name+'_proposal','proposals', reason='合成核对：'+name, label=name, purpose='检查范围',
                  created_by=actor, scope=scope, changes=[change] if change else [], base=dict(run=run), **extra)
        write(name+'_preview_v1', 'proposals/'+p['id']+'/previews')
        return p['id']

    request('proposals_empty','proposals')
    group = propose('group',base,'group',dict(lever='restore', add=['08-2025-05']))
    write('conflict','proposals',409,retry='group_proposal', reason='同号不同内容',label='group',purpose='检查范围',
          created_by=actor, scope='group',changes=[dict(lever='restore',add=['08-2025-05'])],
          base=dict(run=base), selection=dict(id=selection),judgment=dict(id=j['id'],version=1))
    write('group_preview_v2','proposals/'+group+'/previews')
    record = propose('record',base,'record',dict(lever='restore_record', add=['c00650']))
    batch = propose('global',base,'batch',dict(lever='dedupe', old='text', new='all'))
    product = propose('product',base,'product',dict(lever='exclude_product', add=['08']))
    keep = propose('keep',merge,'batch',dict(lever='dedupe', old='merge', new='keep'))
    definition = propose('definition',merge,'definition',dict(lever='definition', old='a', new='b'))
    cell = propose('cell',merge,'cell',parents=[keep, definition])
    write('unauthorized','proposals/'+group+'/runs',403,requested_by=actor,authorization='')
    denied = request('refusals','refusals')
    store_object('refusal', next(r for r in denied['refusals'] if r['request_id'] == hashlib.sha256(b'unauthorized').hexdigest()[:32]))

    def grant(role, items):
        return write(role,'authorizations', by=actor, note=note, items=items, confirm='我授权运行这些提案')
    results = {}
    for name, pairs in [('local',[('group',group),('record',record)]), ('cell',[('cell',cell)]),
                        ('other',[('global',batch),('product',product),('keep',keep),('definition',definition)])]:
        auth = grant(name+'_auth',[dict(proposal=p,version=1) for _,p in pairs])
        if name == 'local':
            request('proposals_authorized','proposals')
        for role, p in pairs:
            def execute():
                return write(role+'_result','proposals/'+p+'/runs',requested_by=actor,authorization=auth['id'])
            r = capture_pending('proposals_pending', execute, group, auth['id'],
                                hashlib.sha256(b'group_result').hexdigest()[:32]) if role == 'group' else execute()
            results[role] = r['run']
            if role in ('group','record'):
                write(role+'_adoption','adoptions',proposal=p,run=r['run'],by=actor)
    request('adoptions','adoptions')
    request('proposal_status_group','proposals/'+group)
    request('proposals_manual','proposals')
    s = write('sweep','sweeps',base=base,lever='restore',each='unit')
    path = 'sweeps/'+s['id']
    request('before',path)
    a = grant('sweep_auth',[dict(sweep=s['id'],sweep_sha256=s['sweep_sha256'])])
    request('proposals_sweep_ready','proposals')
    b = grant('sweep_auth_b',[dict(sweep=s['id'],sweep_sha256=s['sweep_sha256'])])
    request('proposals_dual_unused','proposals')
    summary = capture_pending('proposals_sweep_partial',
        lambda: write('sweep_result',path+'/runs',authorization=a['id'],requested_by=actor),
        s['entries'][1]['proposal'], a['id'], s['expected'][1])
    request('after',path)
    if summary['status'] != 'complete':
        raise ValueError('扫描未完成')
    states = request('proposals','proposals')['proposals']
    proposals, previews, uses = {}, {}, {}
    for state in states:
        p = state['proposal']
        use, = [r for grant in state['authorizations'] for r in grant['runs']]
        if p.get('generated'):
            key = use['sweep_key']
            proposals[key], uses[key] = p, use
            previews[key] = request(None, 'proposals/'+p['id']+'/previews/1')
        else:
            store_object(p['label']+'_use',use)
    for kind, objects in [('proposals',proposals),('previews',previews),('uses',uses)]:
        store_object('sweep_'+kind, objects)

    query = dict(base=base,against=[results['group'],results['global']],ref=base,focus='08-2025-05',
                 sweep=s['id']+':'+str(summary['version']),trace='c00650',grid=[])
    table = request('contrast','contrast',query)
    request('contrast_verify_ok','contrast/verify',table)
    table['rows'][1]['delta'] = '9.000000000000'
    request('contrast_verify_bad','contrast/verify',table)
    request('contrast_ref','contrast',dict(query,ref=results['group']))
    request('contrast_product','contrast',dict(base=base,against=[results['product']]))
    grid = [results[k] for k in ('keep','definition','cell')]
    request('contrast_grid','contrast',dict(base=merge,against=grid,grid=grid,trace='c00002'))
    request('bounds_t03','bounds',spec)

    again = grant('repeat_auth',[dict(proposal=group,version=1)])
    second = write('repeat_result','proposals/'+group+'/runs',requested_by=actor,authorization=again['id'])
    request('proposals_multiple','proposals')
    write('repeat_adoption','adoptions',proposal=group,run=second['run'],by=actor)
    request('proposals_dual_ready','proposals')
    if request(None,path)['summary'] != summary:
        raise ValueError('第二份授权不应改变已发布的摘要')
    done = write('sweep_result_b',path+'/runs',authorization=b['id'],requested_by=actor)
    if done['status'] != 'complete' or request('after_b',path)['summary'] != done:
        raise ValueError('第二份扫描摘要未完成')
    request('proposals_dual_done','proposals')
    for name, run, sid, existing in [('base',base,selection,[]), ('restore_one',restore,restore_id,['08-2025-05'])]:
        add = [k for k in s['expected'] if k.startswith('08-') and k not in existing]
        write('class_'+name,'proposals',base=dict(run=run),selection=dict(id=sid),scope='class',
              changes=[dict(lever='restore',base=existing,add=add,remove=[])],
              reason='检查同类',label='同类',purpose='检查范围',created_by=actor)

def store_object(role, obj):
    save(role,json.dumps(obj, ensure_ascii=False, separators=(',',':')).encode())

with subprocess.Popen([binary,'serve',*locations], stdin=subprocess.PIPE, stdout=subprocess.PIPE) as core:
    try:
        hello = json.loads(core.stdout.readline())
        port = int(re.fullmatch(r'http://127\.0\.0\.1:(\d+)', hello['url'])[1])
        collect()
    finally:
        core.stdin.close()
        try:
            if core.wait(timeout=15) != 0:
                raise RuntimeError('serve 退出失败')
        except subprocess.TimeoutExpired:
            core.kill()
            raise
print(output)
PY
