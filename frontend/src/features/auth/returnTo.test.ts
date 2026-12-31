import { describe, expect, it } from 'vitest'
import { loginPath, returnPath } from './returnTo'

const origin = 'https://piper.test'
const back = (next: string) => returnPath(`?${new URLSearchParams({ next })}`, origin)
const page = (path: string) => new URL(path, origin)

describe('the address to open after sign-in', () => {
  it('is the page that was asked for, with its search and hash', () => {
    for (const path of ['/ui/projects/default/experiments', '/ui/projects/a/experiments/%EC%84%B1%EC%A0%81%ED%91%9C/compare?baseline=1&x=a%26b&x=c#charts']) {
      expect(returnPath(loginPath(page(path)).slice('/login'.length), origin)).toBe(path)
    }
  })

  it('is the landing page when none was asked for', () => {
    for (const path of ['/ui', '/ui/', '/ui/login', '/ui/login/']) {
      expect(loginPath(page(path))).toBe('/login')
      expect(back(path)).toBeUndefined()
    }
    expect(returnPath('', origin)).toBeUndefined()
  })

  it('is never outside this app', () => {
    for (const next of ['https://evil.test/ui/x', '//evil.test/ui/x', '/\\evil.test/ui/x', 'javascript:alert(1)', '/api/auth/logout', '/ui/../api/x', 'https://']) {
      expect(back(next)).toBeUndefined()
    }
  })
})
