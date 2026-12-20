import { useState } from 'react'
import { Tabs, TabsList, TabsTrigger } from '@/components/ui/tabs'
import { CopyBlock } from '@/shared/components/CopyBlock'
import { clientSnippets, type ClientId } from '../connect'

/**
 * Setup for each MCP client, filled with the endpoint and `token` (a
 * placeholder, the secret right after create, or null when the server has
 * no authentication).
 */
export function ClientSnippets({ url, name, token }: { url: string; name: string; token: string | null }) {
  const snippets = clientSnippets({ url, name, token })
  const [active, setActive] = useState<ClientId>('claude-code')
  const snippet = snippets.find(s => s.id === active) ?? snippets[0]
  return (
    <div className="space-y-2">
      <Tabs value={active} onValueChange={value => setActive(value as ClientId)}>
        <TabsList>
          {snippets.map(s => <TabsTrigger key={s.id} value={s.id}>{s.label}</TabsTrigger>)}
        </TabsList>
      </Tabs>
      <p className="text-xs text-muted-foreground">{snippet.hint}</p>
      {snippet.setup && <CopyBlock text={snippet.setup} label="Copy Command" />}
      <CopyBlock text={snippet.text} label={`Copy ${snippet.label} Setup`} />
    </div>
  )
}
