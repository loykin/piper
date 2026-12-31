import type { BrowserContext, Page, Route } from '@playwright/test'

/** Answers a list as the server does: the rows and how many there are. */
export const answerList = (route: Route, rows: readonly unknown[]) =>
  route.fulfill({ json: rows, headers: { 'X-Total-Count': String(rows.length) } })

/** Template versions of a project, as the list and each by its id. */
export async function mockTemplates(page: Page, base: string, versions: readonly { id: string; [field: string]: unknown }[]) {
  await page.route(url => url.pathname === `${base}/pipeline-templates`, route => answerList(route, versions))
  for (const version of versions) {
    await page.route(url => url.pathname === `${base}/pipeline-templates/${version.id}`, route => route.fulfill({ json: version }))
  }
}

/** The latest metrics of the runs of an experiment; `runs` says which there are now. */
export async function mockLatestMetrics(
  on: Page | BrowserContext, base: string, runs: () => readonly string[], points: (run: number) => readonly object[],
) {
  await on.route(url => url.pathname === `${base}/runs/metrics/latest`, route => {
    const ids = runs()
    return route.fulfill({
      json: ids.flatMap((run_id, i) => points(i).map(point => ({ run_id, ...point }))),
      headers: { 'X-Total-Count': String(ids.length) },
    })
  })
}
