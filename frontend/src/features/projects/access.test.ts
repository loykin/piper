import { describe, expect, it } from 'vitest'
import { requiredRole, roleAllows } from './access'

describe('roleAllows', () => {
  it('ranks viewer < member < admin against the operation minimum', () => {
    expect(requiredRole('GET /runs')).toBe('viewer')
    expect(requiredRole('POST /runs')).toBe('member')
    expect(requiredRole('POST /members')).toBe('admin')

    expect(roleAllows('viewer', 'GET /runs')).toBe(true)
    expect(roleAllows('viewer', 'POST /runs')).toBe(false)
    expect(roleAllows('viewer', 'POST /members')).toBe(false)

    expect(roleAllows('member', 'GET /runs')).toBe(true)
    expect(roleAllows('member', 'POST /runs')).toBe(true)
    expect(roleAllows('member', 'POST /members')).toBe(false)

    expect(roleAllows('admin', 'GET /runs')).toBe(true)
    expect(roleAllows('admin', 'POST /runs')).toBe(true)
    expect(roleAllows('admin', 'POST /members')).toBe(true)
  })

  it('allows nothing without a role', () => {
    expect(roleAllows(null, 'GET /runs')).toBe(false)
  })
})
