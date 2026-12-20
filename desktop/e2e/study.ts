import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { basename, join, resolve } from 'node:path'
import { cpSync, mkdirSync, mkdtempSync, readFileSync, writeFileSync } from 'node:fs'

function run(file: string, args: string[], cwd?: string) {
  return execFileSync(file, args, { cwd, encoding: 'utf8', timeout: 90_000 }).trim()
}

// One extra synthetic run contains a weight conflict, a non-sampled unit
// and unaffected units. Change the inputs before publication, never the archive.
function blockedVariant(bin: string, source: string, dir: string) {
  cpSync(source, dir, { recursive: true })
  const clean = join(dir, 'scripts/clean.py')
  const original = readFileSync(clean, 'utf8')
  const variant = original
    .replace('reason, number(weight),', 'reason, "0" if key == "c00001" else number(weight),')
    .replace('int(denominator > 0)', 'int(denominator > 0 and unit["unit"] != "02-2025-03")')
  writeFileSync(clean, variant)
  const declaration = join(dir, 'base.lineage.json')
  const graph = JSON.parse(readFileSync(declaration, 'utf8'))
  graph.branch = { id: 'blocked', parent: 'base', label: '双项选区测试', purpose: '权重冲突与未入样' }
  writeFileSync(declaration, JSON.stringify(graph))

  const manifest = join(dir, 'base.manifest.json')
  const data = JSON.parse(readFileSync(manifest, 'utf8'))
  const estimate = run('/usr/bin/python3', ['scripts/pipeline.py', 'text'], dir)
  writeFileSync(join(dir, data.reference.files['out/estimate.txt']), estimate + '\n')
  cpSync(join(dir, 'out/sample.csv'), join(dir, data.reference.sample_file))
  for (const file of data.files) {
    file.sha256 = createHash('sha256').update(readFileSync(join(dir, file.path))).digest('hex')
    data.reference.file_sha256[file.path] = file.sha256
  }
  writeFileSync(manifest, JSON.stringify(data))
  data.confirmation.digest = run(bin, ['baseline', 'digest', '-manifest', manifest])
  writeFileSync(manifest, JSON.stringify(data))
  return manifest
}

export function prepare(outputDir: string, runs: string) {
  const bin = process.env.ARIADNE_BIN
  if (!bin) throw Error('缺少 ARIADNE_BIN，请传入已构建的 ariadne')
  run('/usr/bin/python3', ['--version'])
  run('Rscript', ['--vanilla', '-e', 'if (!requireNamespace("fixest", quietly=TRUE)) stop("缺少 R 套件 fixest")'])

  // Keep the CI startup test's empty runs and workspace independent of test order.
  mkdirSync(outputDir, { recursive: true })
  const root = mkdtempSync(join(outputDir, 'study-'))
  const source = join(root, 'p02-three-maps')
  cpSync(resolve('../examples/p02-three-maps'), source, {
    recursive: true, filter: path => !basename(path).startsWith('._')
  })
  const ids: Record<string, string> = {}
  const publish = (branch: string, manifest: string) => {
    const message = run(bin, ['baseline', 'run', '-manifest', manifest, '-runs', runs])
    const match = /^run (\S+) sha256 [a-f0-9]{64}$/.exec(message)
    if (!match) throw Error(branch + ' 运行未返回编号 ' + message)
    ids[branch] = match[1]
  }
  const studies = {
    t01: ['base', 'restore-one', 'all', 'user', 'interaction', 'missing-map', 'missing-key'],
    v86: ['merge', 'keep', 'exclude']
  }
  for (const [study, branches] of Object.entries(studies)) {
    for (const branch of branches) publish(branch, join(source, study, branch + '.manifest.json'))
  }
  publish('blocked', blockedVariant(bin, join(source, 't01'), join(root, 'blocked')))
  return { runs, ids }
}
