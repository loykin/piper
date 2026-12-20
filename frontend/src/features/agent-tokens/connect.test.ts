import { describe, expect, it } from 'vitest'
import { clientSnippets, mcpEndpoint, mcpServerName, TOKEN_PLACEHOLDER } from './connect'

const url = mcpEndpoint('https://piper.example.com', 'team-a')
const name = mcpServerName('team-a')
const snippet = (token: string | null, id: string) =>
  clientSnippets({ url, name, token }).find(s => s.id === id)!.text

describe('agent token client snippets', () => {
  it('builds the project endpoint', () => {
    expect(url).toBe('https://piper.example.com/api/projects/team-a/mcp')
    expect(name).toBe('piper-team-a')
  })

  it('adds the server to Claude Code with the bearer header', () => {
    expect(snippet('piper_agent_abc', 'claude-code')).toBe(
      'claude mcp add --transport http piper-team-a https://piper.example.com/api/projects/team-a/mcp --header "Authorization: Bearer piper_agent_abc"',
    )
    expect(snippet(TOKEN_PLACEHOLDER, 'claude-code')).toContain('Bearer <token>')
  })

  it('writes an http mcpServers entry that reads the token from the environment', () => {
    const mcpJson = clientSnippets({ url, name, token: 'piper_agent_abc' }).find(s => s.id === 'mcp-json')!
    expect(JSON.parse(mcpJson.text)).toEqual({
      mcpServers: { 'piper-team-a': { type: 'http', url, headers: { Authorization: 'Bearer ${PIPER_TOKEN}' } } },
    })
    // The file is meant to be committed: the secret is only in the command.
    expect(mcpJson.text).not.toContain('piper_agent_abc')
    expect(mcpJson.setup).toBe('export PIPER_TOKEN=piper_agent_abc')
    expect(mcpJson.hint).toContain('PIPER_TOKEN')
  })

  it('bridges Claude Desktop through mcp-remote with the header in an env var', () => {
    expect(JSON.parse(snippet('piper_agent_abc', 'claude-desktop'))).toEqual({
      mcpServers: {
        'piper-team-a': {
          command: 'npx',
          args: ['-y', 'mcp-remote', url, '--header', 'Authorization:${AUTH_HEADER}'],
          env: { AUTH_HEADER: 'Bearer piper_agent_abc' },
        },
      },
    })
  })

  it('allows plain http for mcp-remote', () => {
    const local = mcpEndpoint('http://localhost:8080', 'p')
    const desktop = clientSnippets({ url: local, name: 'piper-p', token: null }).find(s => s.id === 'claude-desktop')!
    expect(JSON.parse(desktop.text).mcpServers['piper-p'].args).toEqual(['-y', 'mcp-remote', local, '--allow-http'])
  })

  it('leaves out every Authorization header without authentication', () => {
    for (const s of clientSnippets({ url, name, token: null })) {
      expect(s.text, s.id).not.toContain('Authorization')
      expect(s.text, s.id).not.toContain('Bearer')
    }
    expect(clientSnippets({ url, name, token: null }).every(s => s.setup === undefined)).toBe(true)
    expect(snippet(null, 'claude-code')).toBe('claude mcp add --transport http piper-team-a https://piper.example.com/api/projects/team-a/mcp')
  })
})
