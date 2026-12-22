"""Check each publication chain before comparing independently generated roles."""
import hashlib
import json
from pathlib import Path
import sys


def sha(data):
    return hashlib.sha256(data).hexdigest()


def digest(value, *omit, canonical=False):
    # Go canonical() sorts map keys recursively. For disk hashes retain struct order.
    if omit:
        value = {k: v for k, v in value.items() if k not in omit}
    text = json.dumps(value, separators=(',', ':'), ensure_ascii=False, sort_keys=canonical or bool(omit))
    for ch in '<>&\u2028\u2029':
        text = text.replace(ch, '\\u%04x' % ord(ch))
    return sha(text.encode())


def check(field, left, right):
    if type(left) is not type(right):
        raise ValueError(f'{field}: {left!r} != {right!r}')
    if isinstance(left, dict):
        check(field+'.keys', sorted(left), sorted(right))
        for key in left:
            check(field+'.'+key, left[key], right[key])
    elif isinstance(left, list):
        check(field+'.length', len(left), len(right))
        for i, (a, b) in enumerate(zip(left, right)):
            check(f'{field}[{i}]', a, b)
    elif left != right:
        raise ValueError(f'{field}: {left!r} != {right!r}')


def verify(folder):
    files = {p.stem: p for p in folder.glob('*.json') if not p.name.startswith('._')}
    data = {k: json.loads(p.read_bytes()) for k, p in files.items()}
    roles = {}

    def bind(name, value):
        check(name, roles.setdefault(value, name), name)

    def run(name, obj):
        for key in ('run', 'run_sha256'):
            bind(name+'.'+key, obj[key])

    t01, v86 = (data[k+'_proposal']['base'] for k in ('group', 'keep'))
    run('base', t01)
    run('merge', v86)
    restore = data['levers_restore_one']['base']
    run('restore_one', restore)
    check('levers_base.base', data['levers_base']['base'], t01)
    check('levers_merge.base', data['levers_merge']['base'], v86)
    restored = data['restore_selection']
    check('restore_selection.run', restored['context']['run'], restore['run'])
    check('restore_selection.id',restored['id'],'sel-'+sha((restore['run']+'\n'+restored['request_id']).encode())[:32])
    bind('restore_selection.id', restored['id'])
    bind('restore_selection.sha256', digest(restored))
    sel = data['selection']
    sid = sel['id']
    check('selection.id', sid, 'sel-'+sha((t01['run']+'\n'+sel['request_id']).encode())[:32])
    check('selection.context.run', sel['context']['run'], t01['run'])
    check('selection_saved', data['selection_saved'], sel)
    data['selections']['selections'].sort(key=lambda x: x['context']['branch'])
    check('selections', data['selections'], dict(selections=[sel, restored], damaged=[]))
    located = data['locate_selection']
    check('locate_selection.back', located['back'], dict(sel['context'], object=dict(kind='selection', id=sid)))
    check('locate_selection.context', located['context'], dict(sel['context'], object=dict(kind='coefficient', id='x')))
    ancestors = {t01['run']:t01, restore['run']:restore, v86['run']:v86}
    for study in data['baseline_tree']['studies']:
        for branch in study['branches']:
            for node in branch['runs']:
                check('baseline_tree.branch', branch['id'], ancestors[node['run_id']]['branch'])
                node['comparable_runs'].sort(key=lambda rid: roles[rid])
    bind('selection.id', sid)
    saved = sha(files['selection_saved'].read_bytes())
    bind('selection.sha256', saved)
    jid = 'judg-'+sha(sid.encode())[:32]
    bind('judgment.id', jid)
    for n in (1, 2):
        role = f'judgment_v{n}'
        j = data[role]
        for k, val in dict(id=jid, selection=sid, selection_sha256=saved, version=n).items():
            check(role+'.'+k, j[k], val)
        check(role+'.supersedes', j.get('supersedes', 0), n-1)
    jsha = sha(files['judgment_v1'].read_bytes())
    bind('judgment_v1.sha256', jsha)

    def proposal(role, p, base, previews):
        check(role+'.base', p['base'], base)
        check(role+'.id', p['id'], 'prop-'+sha((base['run']+'\n'+p['request_id']).encode())[:32])
        check(role+'.content_sha256', p['content_sha256'], digest(p, 'created_at', 'content_sha256'))
        for k in ('id', 'content_sha256'):
            bind(role+'.'+k, p[k])
        for version, preview in enumerate(previews, 1):
            name = f'{role}_preview_v{version}'
            check(name+'.proposal', preview['proposal'], p['id'])
            check(name+'.version', preview['version'], version)
            check(name+'.content_sha256', preview['content_sha256'], p['content_sha256'])
            if version == 1:
                pin = dict(proposal=p['id'], content_sha256=p['content_sha256'], base_run_sha256=base['run_sha256'],
                           version=1, preview_sha256=digest(preview))
                bind(name+'.sha256', pin['preview_sha256'])
        return pin if previews else None

    pins = {}
    for role in ('group','record','global','product','keep','definition','cell'):
        p = data[role+'_proposal']
        local = role in ('group','record','product')
        if local:
            check(role+'.selection', p['selection'], dict(id=sid, sha256=saved))
            check(role+'.judgment', p['judgment'], dict(id=jid, version=1, sha256=jsha))
        previews = [data[role+'_preview_v1']]
        if role == 'group':
            previews.append(data['group_preview_v2'])
        pins[role] = proposal(role, p, t01 if local or role == 'global' else v86, previews)
        check(role+'.preview_file', sha(files[role+'_preview_v1'].read_bytes()), pins[role]['preview_sha256'])
    for name, base, entry in [('base',t01,sel), ('restore_one',restore,restored)]:
        role = 'class_'+name
        p = data[role]
        proposal(role, p, base, [])
        distribution = data['coefficient_'+name]
        units = [r['unit'] for r in distribution['units']]
        check(role+'.sample', sorted(units), data['sweep']['expected'])
        check(role+'.n', distribution['n'], len(units))
        existing = data['levers_'+name]['current']['restore']
        add = sorted(k for k in units if k.startswith('08-') and k not in existing)
        expected = dict(lever='restore',add=add)
        if existing:
            expected['base'] = existing
        check(role+'.scope', p['scope'], 'class')
        check(role+'.changes', p['changes'], [expected])
        check(role+'.selection', p['selection'], dict(id=entry['id'], sha256=digest(entry)))
    check('cell.parents', data['cell_proposal']['parents'], [pins[k]['proposal'] for k in ('keep','definition')])
    check('refusal.proposal', data['refusal']['proposal'], pins['group']['proposal'])

    def authorization(role, items):
        a = data[role]
        check(role+'.items', a['items'], items)
        check(role+'.id', a['id'], 'auth-'+digest(dict(a,id=''), canonical=True)[:32])
        bind(role+'.id', a['id'])
        return a['id']

    def result(role, use, auth, index, pin, base, key=''):
        expected = dict(authorization=auth, item=index, proposal=pin['proposal'], base_run=base['run'],
                        base_run_sha256=base['run_sha256'], content_sha256=pin['content_sha256'],
                        sweep_key=key, preview=dict(version=pin['version'], sha256=pin['preview_sha256']))
        for k, value in expected.items():
            check(role+'_use.'+k, use[k], value)
        run(role, use['result'])
        return use['result']

    local = authorization('local_auth', [pins['group'], pins['record']])
    gap = authorization('cell_auth', [pins['cell']])
    extra = ['global','product','keep','definition']
    other = authorization('other_auth', [pins[k] for k in extra])
    grants = [('group',local,0), ('record',local,1), ('cell',gap,0)]
    for role, auth, index in grants + [(k,other,i) for i,k in enumerate(extra)]:
        r = result(role, data[role+'_use'], auth, index, pins[role], data[role+'_proposal']['base'])
        check(role+'_result', data[role+'_result'], r)
        if role in ('group','record'):
            a = data[role+'_adoption']
            bind(role+'_adoption.id', a['id'])
            check(role+'_adoption.proposal', a['proposal'], pins[role]['proposal'])
            for k in ('run', 'run_sha256'):
                check(role+'_adoption.'+k, a[k], r[k])

    s = data['sweep']
    check('sweep.base', s['base'], t01)
    check('sweep.expected', s['expected'], [e['key'] for e in s['entries']])
    for k in ('proposals','previews','uses'):
        check('sweep_'+k+'.keys', sorted(data['sweep_'+k]), s['expected'])
    for entry in s['entries']:
        key = entry['key']
        p = data['sweep_proposals'][key]
        check('sweep.'+key+'.changes', p['changes'], [dict(lever='restore',add=[key])])
        check('sweep.'+key+'.request_id', p['request_id'], sha((s['id']+'\n'+key).encode())[:32])
        bind(key+'.request_id', p['request_id'])
        pin = proposal(key, p, t01, [data['sweep_previews'][key]])
        check(f'sweep.entries[{key}]', entry, dict(pin, key=key))
    check('sweep.sweep_sha256', s['sweep_sha256'], digest(s, 'sweep_sha256'))
    bind('sweep.id', s['id'])
    bind('sweep.sha256', s['sweep_sha256'])
    ref = dict(sweep=s['id'], sweep_sha256=s['sweep_sha256'])
    auth = authorization('sweep_auth', [ref])
    entries = {e['key']: e for e in s['entries']}
    results = {k:result(k,data['sweep_uses'][k],auth,0,entries[k],t01,k) for k in entries}
    check('before.sweep', data['before']['sweep'], s)
    check('before.summary', data['before']['summary'], None)
    check('after.sweep', data['after']['sweep'], s)
    summary = data['sweep_result']
    check('after.summary', data['after']['summary'], summary)
    for k, value in dict(ref, version=1, expected=s['expected'], authorization=auth,
                         request_ids=[summary['request_id']]).items():
        check('sweep_result.'+k, summary[k], value)
    rows = summary['rows'] + summary['failed'] + summary['unrun']
    check('sweep_result.keys', sorted(r['key'] for r in rows), s['expected'])
    for row in rows:
        key = row['key']
        for k, value in dict(entries[key], **results[key]).items():
            check('sweep_result.'+key+'.'+k, row[k], value)
        check(key+'.request_id', data['sweep_uses'][key]['request_id'],
              sha((summary['request_id']+'\n'+key).encode())[:32])
    check('sweep_result.summary_sha256', summary['summary_sha256'], digest(summary,'summary_sha256'))
    bind('sweep_result.sha256', summary['summary_sha256'])
    bind('sweep.pin', s['id']+':'+str(summary['version']))

    auth_b = authorization('sweep_auth_b', [ref])

    def states(name):
        ps = data[name]['proposals']
        # The service sorts by proposal ID, which changes on regeneration.
        ps.sort(key=lambda st: roles[st['proposal']['id']])
        indexed = {x['proposal']['id']: x for x in ps}
        check(name+'.unique', len(ps), len(indexed))
        # These earlier snapshots now also include B. Verify its unused
        # binding for every key before comparing the original A timeline.
        if name in ('proposals_dual_unused','proposals_sweep_partial','proposals','proposals_multiple'):
            for pid, state in indexed.items():
                if state['proposal'].get('generated'):
                    grants = state['authorizations']
                    grants.sort(key=lambda item: item['id'] != auth)
                    check(name+'.'+pid+'.count',len(grants),2)
                    check(name+'.'+pid+'.A',grants[0]['id'],auth)
                    check(name+'.'+pid+'.B',grants[1],dict(grants[0],id=auth_b,used=0,runs=[]))
                    indexed[pid] = dict(state,authorizations=grants[:1])
        return indexed

    manual = states('proposals_manual')
    all_states = states('proposals')
    check('proposals_manual.count', len(manual), len(pins))
    check('proposals.count', len(all_states), len(pins)+len(entries))
    for role, pin in pins.items():
        proposal_id = pin['proposal']
        st = manual[proposal_id]
        check(role+'.status', all_states[proposal_id], st)
        check(role+'.proposal', st['proposal'], data[role+'_proposal'])
        check(role+'.versions', st['previews'], [1,2] if role == 'group' else [1])
        use = data[role+'_use']
        check(role+'.authorizations', st['authorizations'][0]['id'], use['authorization'])
        check(role+'.runs', st['authorizations'][0]['runs'], [use])
        for k, v in pin.items():
            check(role+'.authorization.'+k, st['authorizations'][0][k], v)
    check('proposal_status_group', data['proposal_status_group'], manual[pins['group']['proposal']])
    for key, entry in entries.items():
        st = all_states[entry['proposal']]
        check(key+'.proposal', st['proposal'], data['sweep_proposals'][key])
        check(key+'.runs', st['authorizations'][0]['runs'], [data['sweep_uses'][key]])
    for pid, st in all_states.items():
        for item in st['authorizations']:
            check(roles[pid]+'.used', item['used'], len(item['runs']))
    ready = states('proposals_sweep_ready')
    check('proposals_dual_unused',states('proposals_dual_unused'),ready)
    partial = states('proposals_sweep_partial')
    for name, snapshot in [('ready',ready), ('partial',partial)]:
        check('proposals_sweep_'+name+'.ids',sorted(snapshot),sorted(all_states))
    for pid, st in all_states.items():
        for name, snapshot, used in [('ready',ready,0), ('partial',partial,2)]:
            expected = st
            if st['proposal'].get('generated'):
                key = st['proposal']['changes'][0]['add'][0]
                grant, = st['authorizations']
                for field, value in dict(ref, id=auth, limit=1, **{k:v for k,v in entries[key].items() if k!='key'}).items():
                    check('sweep.'+key+'.'+field, grant[field], value)
                if key not in s['expected'][:used]:
                    expected = dict(st,authorizations=[dict(grant,used=0,runs=[])])
                elif key == s['expected'][1]:
                    pending_use = {k:v for k,v in grant['runs'][0].items() if k!='result'}
                    expected = dict(st,authorizations=[dict(grant,runs=[pending_use])])
            check('proposals_sweep_'+name+'.'+roles[pid],snapshot[pid],expected)

    repeat = authorization('repeat_auth',[pins['group']])
    multiple = states('proposals_multiple')
    pid = pins['group']['proposal']
    multiple[pid]['authorizations'].sort(key=lambda a: roles[a['id']])
    check('proposals_multiple.ids', sorted(multiple), sorted(all_states))
    previous, grant = multiple[pid]['authorizations']
    check('proposals_multiple.previous', dict(multiple[pid], authorizations=[previous]), manual[pid])
    for other_id, st in all_states.items():
        if other_id != pid:
            check('proposals_multiple.'+roles[other_id], multiple[other_id], st)
    for field, value in dict(pins['group'], id=repeat, used=1, limit=1).items():
        check('repeat_auth.'+field,grant[field],value)
    use, = grant['runs']
    r = result('repeat', use, repeat, 0, pins['group'], t01)
    check('repeat_result',data['repeat_result'],r)
    summary_b = data['sweep_result_b']
    check('after_b',data['after_b'],dict(sweep=s,summary=summary_b))
    for k, value in dict(ref, version=2, expected=s['expected'], authorization=auth_b, status='complete',
                         request_ids=[summary['request_id'],summary_b['request_id']]).items():
        check('sweep_result_b.'+k, summary_b[k], value)
    check('sweep_result_b.summary_sha256',summary_b['summary_sha256'],digest(summary_b,'summary_sha256'))
    bind('sweep_result_b.sha256',summary_b['summary_sha256'])
    check('sweep_result_b.keys', sorted(row['key'] for row in summary_b['rows']), s['expected'])
    rows_b = {row['key']:row for row in summary_b['rows']}
    for role in ('proposals_dual_ready','proposals_dual_done'):
        dual = states(role)
        check(role+'.ids',sorted(dual),sorted(multiple))
        for proposal_id, original in multiple.items():
            state = dual[proposal_id]
            if not original['proposal'].get('generated'):
                state['authorizations'].sort(key=lambda a: roles[a['id']])
                check(role+'.'+roles[proposal_id],state,original)
                continue
            key = original['proposal']['changes'][0]['add'][0]
            grants = state['authorizations']
            grants.sort(key=lambda a: a['id'] != auth)
            check(role+'.'+key+'.count',len(grants),2)
            check(role+'.'+key+'.A',dict(state,authorizations=grants[:1]),original)
            count = int(role == 'proposals_dual_done')
            check(role+'.'+key+'.B',dict(grants[1],runs=[]),dict(grants[0],id=auth_b,used=count,runs=[]))
            check(role+'.'+key+'.uses',len(grants[1]['runs']),count)
            if count:
                use_b = grants[1]['runs'][0]
                result_b = result('B.'+key,use_b,auth_b,0,entries[key],t01,key)
                check(role+'.'+key+'.request_id',use_b['request_id'],
                      sha((summary_b['request_id']+'\n'+key).encode())[:32])
                for k,v in dict(entries[key], **result_b).items():
                    check('sweep_result_b.'+key+'.'+k,rows_b[key][k],v)

    a = data['repeat_adoption']
    bind('repeat_adoption.id',a['id'])
    for field,value in dict(proposal=pid, run=r['run'],run_sha256=r['run_sha256']).items():
        check('repeat_adoption.'+field,a[field],value)
    data['adoptions']['adoptions'].sort(key=lambda x: x['scope'])
    check('adoptions', data['adoptions']['adoptions'], [data['group_adoption'], data['record_adoption']])
    check('judgments', data['judgments']['judgments'], [data['judgment_v1'], data['judgment_v2']])
    rejected, denied = data['refusals']['refusals']
    check('refusals.conflict', rejected['reason'], data['conflict']['error']['message'])
    check('refusals.request_id', rejected['request_id'], data['group_proposal']['request_id'])
    check('refusals.denied', denied, data['refusal'])
    check('refusals.reason', denied['reason'], data['unauthorized']['error']['message'])
    pending = states('proposals_authorized')
    reserved = states('proposals_pending')
    check('proposals_pending.ids',sorted(reserved),sorted(pending))
    group_use = {k:v for k,v in data['group_use'].items() if k!='result'}
    for key, st in pending.items():
        expected = st if key != pid else dict(st, authorizations=[dict(st['authorizations'][0], used=1,runs=[group_use])])
        check('proposals_pending.'+roles[key],reserved[key],expected)
    for role in ('group','record'):
        st = pending[pins[role]['proposal']]['authorizations'][0]
        check(role+'.unused', [st['id'], st['used'], st['runs']], [local, 0, []])
    for role in ('contrast', 'contrast_ref'):
        table = data[role]
        check(role+'.summary_sha256', table['sweep']['summary_sha256'], summary['summary_sha256'])
        check(role+'.sweep_sha256', table['sweep']['sweep_sha256'], s['sweep_sha256'])
        check(role+'.runs', [row['run'] for row in table['rows']],
              [t01['run'],data['group_result']['run'],data['global_result']['run']])

    def normalize(value):
        if isinstance(value, dict):
            return {k: ('<time>' if k in ('at','created_at') else normalize(v)) for k,v in value.items()}
        if isinstance(value, list):
            return [normalize(v) for v in value]
        return '@'+roles[value] if value in roles else value
    return normalize(data)


if __name__ == '__main__':
    if len(sys.argv) < 3:
        sys.exit('usage: compare.py DIR DIR [DIR ...]')
    try:
        sets = [verify(Path(arg)) for arg in sys.argv[1:]]
        for other in sets[1:]:
            check('fixtures', sets[0], other)
        print(f'PASS {len(sets)} suites, {len(sets[0])} roles, {len(sets[0]["sweep"]["entries"])} sweep keys')
    except (KeyError, ValueError, TypeError, OSError) as exc:
        sys.exit(f'FAIL {exc}')
