// Client setup for the project's MCP endpoint: the endpoint URL and
// ready-to-paste snippets for the clients the Agent Access page offers. Pure, so
// connect.test.ts pins the exact commands. The Connect tab passes a
// placeholder token, the create page the real secret once, trusted mode none.

/** The project's MCP endpoint on this server. */
export function mcpEndpoint(origin: string, projectId: string): string {
  return `${origin}/api/projects/${encodeURIComponent(projectId)}/mcp`
}

/** The name the snippets register the server under in a client. */
export function mcpServerName(projectId: string): string {
  return `piper-${projectId}`
}

/** What the Connect tab shows in place of a secret it never has. */
export const TOKEN_PLACEHOLDER = '<token>'

/**
 * The environment variable the .mcp.json setup reads the token from: the
 * file is meant to be committed, so it never holds the secret. Claude Code
 * expands `${VAR}` in .mcp.json headers.
 */
export const TOKEN_ENV_VAR = 'PIPER_TOKEN'

/** What a system admin who is not a member of the project is told instead of a create form. */
export const NOT_A_MEMBER_HINT = 'Add yourself to the project to create a token: a token acts as you, up to your membership role.'

export type ClientId = 'claude-code' | 'mcp-json' | 'claude-desktop'

export interface ClientSnippet {
  id: ClientId
  label: string
  /** Where the snippet goes, in sentence case. */
  hint: string
  /** A command to run first (exporting the token), when the snippet needs one. */
  setup?: string
  text: string
}

/**
 * Snippets for each client. `token` null means the server has no
 * authentication (trusted mode): no Authorization header at all.
 */
export function clientSnippets({ url, name, token }: { url: string; name: string; token: string | null }): ClientSnippet[] {
  const authorization = token === null ? null : `Bearer ${token}`
  const claudeCode = [`claude mcp add --transport http ${name} ${url}`]
  if (authorization) claudeCode.push(`--header "Authorization: ${authorization}"`)

  const httpServer = authorization
    ? { type: 'http', url, headers: { Authorization: `Bearer \${${TOKEN_ENV_VAR}}` } }
    : { type: 'http', url }

  // Claude Desktop speaks stdio to local servers; mcp-remote bridges to HTTP.
  // The header goes through an env var: some clients split args on spaces
  // (mcp-remote README), and an http:// URL other than localhost needs
  // --allow-http.
  const bridgeArgs = ['-y', 'mcp-remote', url]
  if (url.startsWith('http://')) bridgeArgs.push('--allow-http')
  const desktopServer = authorization
    ? { command: 'npx', args: [...bridgeArgs, '--header', 'Authorization:${AUTH_HEADER}'], env: { AUTH_HEADER: authorization } }
    : { command: 'npx', args: bridgeArgs }

  return [
    {
      id: 'claude-code',
      label: 'Claude Code',
      hint: 'Run in a terminal to add the server to Claude Code.',
      text: claudeCode.join(' '),
    },
    {
      id: 'mcp-json',
      label: '.mcp.json',
      hint: authorization
        ? `A project-level MCP config for Claude Code. It holds no secret, so it can be committed: set ${TOKEN_ENV_VAR} to the token in the shell that starts Claude Code.`
        : 'A project-level MCP config (Claude Code .mcp.json and other clients that read mcpServers with type "http").',
      ...(token === null ? {} : { setup: `export ${TOKEN_ENV_VAR}=${token}` }),
      text: JSON.stringify({ mcpServers: { [name]: httpServer } }, null, 2),
    },
    {
      id: 'claude-desktop',
      label: 'Claude Desktop',
      hint: 'Add to claude_desktop_config.json; needs Node.js for npx mcp-remote.',
      text: JSON.stringify({ mcpServers: { [name]: desktopServer } }, null, 2),
    },
  ]
}
