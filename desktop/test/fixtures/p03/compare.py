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
    bind('restore_selection.id', restored['id'])
    sel = data['selection']
    sid = sel['id']
    check('selection.id', sid, 'sel-'+sha((t01['run']+'\n'+sel['request_id']).encode())[:32])
    check('selection.context.run', sel['context']['run'], t01['run'])
    check('selection_saved', data['selection_saved'], sel)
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
        return pin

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

    def states(name):
        ps = data[name]['proposals']
        # The service sorts by proposal ID, which changes on regeneration.
        ps.sort(key=lambda st: roles[st['proposal']['id']])
        indexed = {x['proposal']['id']: x for x in ps}
        check(name+'.unique', len(ps), len(indexed))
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
    data['adoptions']['adoptions'].sort(key=lambda x: x['scope'])
    check('adoptions', data['adoptions']['adoptions'], [data['group_adoption'], data['record_adoption']])
    check('judgments', data['judgments']['judgments'], [data['judgment_v1'], data['judgment_v2']])
    rejected, denied = data['refusals']['refusals']
    check('refusals.conflict', rejected['reason'], data['conflict']['error']['message'])
    check('refusals.request_id', rejected['request_id'], data['group_proposal']['request_id'])
    check('refusals.denied', denied, data['refusal'])
    check('refusals.reason', denied['reason'], data['unauthorized']['error']['message'])
    pending = states('proposals_authorized')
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
