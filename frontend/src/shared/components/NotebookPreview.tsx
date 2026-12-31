import { useMemo, useState } from 'react'
import Markdown, { defaultUrlTransform } from 'react-markdown'
import remarkGfm from 'remark-gfm'
import { errorMessage } from '@/lib/format'
import { parseNotebook, type NotebookCell, type NotebookOutput } from '@/shared/notebook'

const TEXT = 'max-h-96 overflow-auto whitespace-pre-wrap wrap-anywhere font-mono text-xs leading-5'

const MARKDOWN = [
  'space-y-2 text-sm wrap-anywhere',
  '[&_h1]:text-lg [&_h1]:font-semibold [&_h2]:text-base [&_h2]:font-semibold [&_h3]:font-semibold',
  '[&_ul]:list-disc [&_ul]:pl-5 [&_ol]:list-decimal [&_ol]:pl-5 [&_a]:text-primary [&_a]:underline',
  '[&_code]:font-mono [&_code]:text-xs [&_pre]:overflow-auto [&_pre]:rounded [&_pre]:bg-muted [&_pre]:p-2',
  '[&_blockquote]:border-l-2 [&_blockquote]:border-border [&_blockquote]:pl-3 [&_blockquote]:text-muted-foreground',
  '[&_th]:border [&_th]:border-border [&_th]:px-2 [&_td]:border [&_td]:border-border [&_td]:px-2',
].join(' ')

/** The name in a link to a pasted picture, or as it stands when its escapes are no text. */
function attachmentName(url: string): string {
  const name = url.replace(/^attachment:/, '')
  try {
    return decodeURIComponent(name)
  } catch {
    return name
  }
}

/** Markdown without its raw HTML. A picture is shown only when the notebook holds it: another one would call out to its server. */
export function MarkdownText({ text, attachments = {} }: { text: string; attachments?: Record<string, string> }) {
  return (
    <div className={MARKDOWN}>
      <Markdown
        remarkPlugins={[remarkGfm]}
        urlTransform={(url, key) => key === 'src'
          ? url.startsWith('data:image/') ? url : attachments[attachmentName(url)]
          : defaultUrlTransform(url)}
        components={{
          a: ({ href, children }) => <a href={href} target="_blank" rel="noopener noreferrer">{children}</a>,
          img: ({ src, alt }) => src
            ? <img src={src} alt={alt ?? ''} className="max-w-full" />
            : <span className="text-muted-foreground">[Picture not in this file{alt && `: ${alt}`}]</span>,
        }}
      >
        {text}
      </Markdown>
    </div>
  )
}

// The notebook's author wrote this HTML. The sandbox and the policy both keep its
// scripts from running, and the policy keeps it from loading anything. Without
// scripts, allow-same-origin gives it nothing: it lets this page read its height.
const POLICY = `<meta http-equiv="Content-Security-Policy" content="default-src 'none'; img-src data:; font-src data:; style-src 'unsafe-inline'">`
const STYLE = '<style>body{margin:8px;font:12px sans-serif}table{border-collapse:collapse}th,td{padding:2px 8px;text-align:right}</style>'

function HtmlOutput({ html }: { html: string }) {
  const [height, setHeight] = useState(80)
  return (
    <>
      <iframe
        title="HTML Output"
        srcDoc={POLICY + STYLE + html}
        sandbox="allow-same-origin"
        onLoad={event => setHeight(Math.min(480, (event.currentTarget.contentDocument?.documentElement.scrollHeight ?? 80) + 2))}
        className="w-full rounded border border-border"
        style={{ height, background: 'white' }}
      />
      {/<script/i.test(html) && (
        <p className="text-xs text-muted-foreground">This output has scripts, which a preview does not run. Download the notebook to see it whole.</p>
      )}
    </>
  )
}

function Output({ output }: { output: NotebookOutput }) {
  switch (output.kind) {
    case 'image': return <img src={output.src} alt="Cell output" className="max-w-full rounded" style={{ background: 'white' }} />
    case 'html': return <HtmlOutput html={output.text} />
    case 'markdown': return <MarkdownText text={output.text} />
    case 'error': return <pre className={`${TEXT} text-destructive`}>{output.text}</pre>
    case 'text': return <pre className={TEXT}>{output.text}</pre>
  }
}

function Cell({ cell }: { cell: NotebookCell }) {
  if (cell.type === 'markdown') return <MarkdownText text={cell.source} attachments={cell.attachments} />
  return (
    <div className="space-y-2">
      {cell.source && (
        <div className="rounded border border-border bg-muted/50 px-3 py-2">
          {(cell.count !== undefined || cell.tags.length > 0) && (
            <p className="mb-1 font-mono text-xs text-muted-foreground">
              {[cell.count !== undefined && `[${cell.count}]`, ...cell.tags].filter(Boolean).join(' ')}
            </p>
          )}
          <pre className={TEXT}>{cell.source}</pre>
        </div>
      )}
      {cell.outputs.map((output, i) => <Output key={i} output={output} />)}
    </div>
  )
}

/** The tag of the cells whose outputs stand beside those of other runs: a whole notebook is too long for that. */
const COMPARE = 'compare'

/** The outputs of the cells its author tagged for comparing. */
export function TaggedOutputs({ content }: { content: string }) {
  const parsed = useMemo(() => {
    try { return { cells: parseNotebook(content) } } catch (error) { return { error } }
  }, [content])
  if (!parsed.cells) return <p className="text-sm text-muted-foreground">{errorMessage(parsed.error)}</p>
  const cells = parsed.cells.filter(cell => cell.tags.includes(COMPARE))
  if (cells.length === 0) return <p className="text-sm text-muted-foreground">No cell of this notebook has the tag {COMPARE}.</p>
  return (
    <div className="space-y-2">
      {cells.map((cell, i) => cell.type === 'markdown'
        ? <MarkdownText key={i} text={cell.source} attachments={cell.attachments} />
        : cell.outputs.map((output, j) => <Output key={`${i} ${j}`} output={output} />))}
    </div>
  )
}

/** A notebook file, read only: its text, code and stored outputs. Nothing in it runs. */
export default function NotebookPreview({ content }: { content: string }) {
  const parsed = useMemo(() => {
    try { return { cells: parseNotebook(content) } } catch (error) { return { error } }
  }, [content])
  if (!parsed.cells) return <p className="text-sm text-destructive">{errorMessage(parsed.error)}</p>
  if (parsed.cells.length === 0) return <p className="text-sm text-muted-foreground">This notebook is empty.</p>
  return (
    <div className="max-h-[68vh] space-y-4 overflow-auto pr-2">
      {parsed.cells.map((cell, i) => <Cell key={i} cell={cell} />)}
    </div>
  )
}
