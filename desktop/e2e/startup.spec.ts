import { _electron as electron, expect, test } from '@playwright/test'
import { quiet } from './desktop'

async function launch(userData: string, args: string[] = []) {
  return electron.launch({ args: [...quiet, '--user-data-dir=' + userData, ...args] })
}

test('核心不可用时显示启动原因，不显示模拟运行', async ({}, info) => {
  const app = await launch(info.outputPath('profile'), [
    '--ARIADNE_BIN=' + info.outputPath('no-such-ariadne'),
    '--ARIADNE_RUNS=' + info.outputPath('runs'),
    '--ARIADNE_WORKSPACE=' + info.outputPath('workspace')
  ])
  try {
    const page = await app.firstWindow()
    // Nobody who works at this computer may notice the window of a test.
    expect(await app.evaluate(({ BrowserWindow }) => BrowserWindow.getAllWindows().map(w => [w.getOpacity(), w.isVisible(), w.isFocused()])))
      .toEqual([[0, true, false]])
    await expect(page.getByRole('alert')).toContainText('ENOENT')
    await expect(page.getByText('没有可追溯的运行')).toHaveCount(0)
    await expect(page.locator('[data-testid^="tree-run-"], [data-testid^="coef-"]')).toHaveCount(0)
    await expect(page.getByTestId('panel-coefficient')).toHaveCount(0)
    await expect(page.locator('#meniscus-seal')).toBeAttached()
    await expect(page.getByTestId('context-bar')).toHaveCSS('backdrop-filter', /meniscus/)
    expect(await page.evaluate(() => [
      Object.keys(window.ariadne), typeof window.require, typeof window.process
    ])).toEqual([['request'], 'undefined', 'undefined'])
  } finally {
    await app.close()
  }
})

test('连接核心后，空运行目录显示空科技树', async ({}, info) => {
  const app = await launch(info.outputPath('profile'))
  try {
    const page = await app.firstWindow()
    await expect(page.getByTestId('map-switch-tree')).toBeVisible()
    await expect(page.getByText('没有可追溯的运行')).toBeVisible()
    await expect(page.getByRole('alert')).toHaveCount(0)
  } finally {
    await app.close()
  }
})
