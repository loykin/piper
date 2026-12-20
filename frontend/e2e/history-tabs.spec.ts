import { expect, test, type Page } from '@playwright/test'

// History is a tab of the page that owns the workload (Notebooks, Serving),
// built from one shared HistoryTab: the same common columns in the same
// order, a server-side name filter, and a detail panel per row.

const api = '/api/projects/e2e'
const ui = '/ui/projects/e2e'

const common = {
  project_id: 'e2e',
  status: 'stopped',
  reason: 'replaced',
  yaml: 'kind: Example\n',
  created_by: 'admin',
  started_at: '2026-12-20T10:00:00Z',
  ended_at: '2026-12-20T10:04:30Z',
}

const tabs = [
  {
    page: 'notebooks',
    firstTab: 'Servers',
    endpoint: `${api}/notebooks/history`,
    nameHeader: 'Notebook',
    specTitle: 'Notebook YAML',
    entry: { ...common, id: 1, name: 'nb-history-e2e', env: '', work_dir: '/w', runtime_id: '', volume_id: 'v1', image: 'jupyter:1' },
    panelEndpoint: undefined,
  },
  {
    page: 'serving',
    firstTab: 'Services',
    endpoint: `${api}/services/history`,
    nameHeader: 'Service',
    specTitle: 'Service YAML',
    entry: { ...common, id: 2, name: 'svc-history-e2e', run_id: 'run-1', artifact: 'train/model', endpoint: 'http://127.0.0.1:9100', namespace: '' },
    // Only a deployment has an endpoint worth keeping once it ended.
    panelEndpoint: 'http://127.0.0.1:9100',
  },
]

const commonHeaders = (nameHeader: string) => [nameHeader, 'Final Status', 'Started', 'Ended', 'Duration']

async function headers(page: Page): Promise<string[]> {
  const cells = page.getByRole('columnheader')
  await expect(cells.first()).toBeVisible()
  return (await cells.allInnerTexts()).map(t => t.trim()).filter(Boolean)
}

for (const tab of tabs) {
  test(`${tab.page} History tab lists ended instances with the common columns and opens a panel`, async ({ page }) => {
    const names: string[] = []
    await page.route(`**${tab.endpoint}?**`, route => {
      const name = new URL(route.request().url()).searchParams.get('name') ?? ''
      names.push(name)
      const items = tab.entry.name.includes(name) ? [tab.entry] : []
      return route.fulfill({ json: items, headers: { 'X-Total-Count': String(items.length) } })
    })

    await page.goto(`${ui}/${tab.page}`)
    await page.getByRole('button', { name: 'History', exact: true }).click()
    await expect(page).toHaveURL(new RegExp(`/${tab.page}\\?tab=history$`))
    await expect(page.getByRole('button', { name: tab.firstTab, exact: true })).toBeVisible()

    const shown = await headers(page)
    const want = commonHeaders(tab.nameHeader)
    expect(shown.filter(h => want.includes(h))).toEqual(want)
    expect(shown.slice(0, 2)).toEqual(want.slice(0, 2))
    expect(shown.slice(-3)).toEqual(want.slice(-3))

    await page.getByText(tab.entry.name, { exact: true }).click()
    // The shared HistoryPanel: eyebrow "History", the entry, its spec.
    await expect(page.getByText(tab.specTitle, { exact: true })).toBeVisible()
    await expect(page.getByRole('heading', { name: tab.entry.name })).toBeVisible()
    await expect(page.getByText('4.5m', { exact: true }).last()).toBeVisible()
    await expect(page.getByText('replaced', { exact: true })).toBeVisible()
    if (tab.panelEndpoint) await expect(page.getByText(tab.panelEndpoint, { exact: true })).toBeVisible()
    else await expect(page.getByText('Endpoint', { exact: true })).toHaveCount(0)

    // The name filter goes to the server, so paging and count agree with it.
    await page.keyboard.press('Escape')
    await page.getByPlaceholder('Search history…').fill('nope')
    await expect.poll(() => names.at(-1)).toBe('nope')
    await expect(page.getByText(tab.entry.name, { exact: true })).toHaveCount(0)

    // The tab survives a reload.
    await page.reload()
    await expect(page.getByPlaceholder('Search history…')).toBeVisible()
  })
}
