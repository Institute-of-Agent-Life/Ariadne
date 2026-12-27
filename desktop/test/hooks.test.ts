import { readdirSync, readFileSync } from 'node:fs'
import { join } from 'node:path'
import ts from 'typescript'
import { expect, test } from 'vitest'

// A component calls the same hooks each time that it is drawn. A hook after an early
// return, or in a branch, is skipped at times, and then React gives up on the page.
export function skipped(name: string, text: string): string[] {
  const file = ts.createSourceFile(name, text, ts.ScriptTarget.Latest, true, ts.ScriptKind.TSX), found: string[] = []
  const isFunction = (n: ts.Node): n is ts.FunctionLikeDeclaration => ts.isFunctionDeclaration(n) || ts.isArrowFunction(n) || ts.isFunctionExpression(n) || ts.isMethodDeclaration(n)
  const leaves = (n: ts.Node): boolean => ts.isReturnStatement(n) || ts.isThrowStatement(n) || !isFunction(n) && !!ts.forEachChild(n, c => leaves(c) || undefined)
  const branch = (n: ts.Node, from: ts.Node) => ts.isIfStatement(n) && from !== n.expression || ts.isConditionalExpression(n) && from !== n.condition || ts.isIterationStatement(n, false) || ts.isSwitchStatement(n) || ts.isTryStatement(n)
    || ts.isBinaryExpression(n) && from === n.right && [ts.SyntaxKind.AmpersandAmpersandToken, ts.SyntaxKind.BarBarToken, ts.SyntaxKind.QuestionQuestionToken].includes(n.operatorToken.kind)
  const visit = (n: ts.Node) => {
    const called = ts.isCallExpression(n) && (ts.isIdentifier(n.expression) ? n.expression : ts.isPropertyAccessExpression(n.expression) ? n.expression.name : undefined)
    if (called && /^use[A-Z]/.test(called.text)) {
      let from: ts.Node = n, odd = false
      for (let at = n.parent; at && !isFunction(from); from = at, at = at.parent) {
        odd ||= branch(at, from)
        if (ts.isBlock(at)) odd ||= at.statements.slice(0, at.statements.indexOf(from as ts.Statement)).some(leaves)
      }
      if (odd) found.push(name + ':' + (file.getLineAndCharacterOfPosition(n.getStart()).line + 1) + ' ' + called.text)
    }
    ts.forEachChild(n, visit)
  }
  visit(file)
  return found
}

test('组件每次都调用同样的 Hook，没有哪个在提前返回之后或分支里', () => {
  const root = join(import.meta.dirname, '../src/renderer')
  const files = readdirSync(root, { recursive: true, encoding: 'utf8' }).filter(f => /[.]tsx?$/.test(f))
  expect(files.length).toBeGreaterThan(20)
  expect(files.flatMap(f => skipped(f, readFileSync(join(root, f), 'utf8')))).toEqual([])
})
test('这样的写法查得出来', () => {
  const inside = (body: string) => skipped('a.tsx', 'function A() { ' + body + ' }')
  for (const body of ['if (x) return null; useState(0)', 'if (x) { useState(0) }', 'const y = x && useState(0)', 'const y = x ? useState(0) : 1', 'for (const x of y) useState(x)', 'if (x) { log(); return null } React.useMemo(f, [])', 'try { useState(0) } catch {}'])
    expect(inside(body), body).toHaveLength(1)
  for (const body of ['useState(0); if (x) return null; return 1', 'const f = () => { return 1 }; useState(0)', 'const y = useState(0) ? 1 : 2', 'const f = () => { if (x) return; go() }; useEffect(f, [])', 'if (useState(0)) return null'])
    expect(inside(body), body).toEqual([])
})
