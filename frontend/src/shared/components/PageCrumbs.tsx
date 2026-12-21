import { Link, useLocation, useRouteParam } from '@/lib/router'
import { Fragment } from 'react'
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbLink,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from '@loykin/designkit'
import { navLocation } from '@/nav'

export type PageCrumb = string | { label: string; to?: string }

/**
 * The page hierarchy for `PageTopBar`'s `left` slot. The trail starts from
 * the sidebar: the current route's nav group, then its nav item (`nav.ts`
 * `navLocation`), linked when the page is below it. `items` is only what is
 * below the nav item: a detail name, "New …", "Edit", a tab. A page with
 * no nav item (project creation) shows `items` alone.
 *
 * Same markup and sizing as DesignKit's `PageBreadcrumb`, but ancestor links
 * go through the router (`PageBreadcrumb`'s plain `href` ignores the app's
 * `/ui` basepath). The last crumb is the current page and is never a link.
 */
export function PageCrumbs({ items = [] }: { items?: PageCrumb[] }) {
  const projectId = useRouteParam('project_id') ?? ''
  const { pathname } = useLocation()
  const at = navLocation(projectId, pathname)
  const trail: PageCrumb[] = at
    ? [at.group.label, { label: at.item.label, to: at.item.to }, ...items]
    : items
  return (
    <Breadcrumb>
      <BreadcrumbList className="gap-1 text-xs">
        {trail.map((item, i) => {
          const label = typeof item === 'string' ? item : item.label
          const to = typeof item === 'string' ? undefined : item.to
          const isLast = i === trail.length - 1
          return (
            <Fragment key={i}>
              {i > 0 && <BreadcrumbSeparator />}
              <BreadcrumbItem>
                {isLast
                  ? <BreadcrumbPage className="text-xs">{label}</BreadcrumbPage>
                  : to
                    ? <BreadcrumbLink className="text-xs" render={<Link to={to} />}>{label}</BreadcrumbLink>
                    : <span className="text-xs text-muted-foreground">{label}</span>}
              </BreadcrumbItem>
            </Fragment>
          )
        })}
      </BreadcrumbList>
    </Breadcrumb>
  )
}
