import type { NotebookOutput } from '../types'

// eslint-disable-next-line no-control-regex -- ESC starts a terminal color code
const ANSI_CODES = /\u001b\[[0-9;]*[A-Za-z]/g

const IMAGE_TYPES = ['image/png', 'image/jpeg']

/** A MIME value of the notebook format: a string, or pieces to be joined. */
function joined(value: unknown) {
  return Array.isArray(value) ? value.join('') : String(value)
}

function OutputText({ children }: { children: string }) {
  return <pre className="overflow-x-auto px-2 text-xs leading-5">{children.replace(ANSI_CODES, '')}</pre>
}

/**
 * One output of a cell: text, an error or an image. HTML and scripts are never
 * rendered: an agent's code wrote them, and this page has the reader's session.
 */
export function CellOutput({ output }: { output: NotebookOutput }) {
  if (output.output_type === 'stream') return <OutputText>{joined(output.text ?? [])}</OutputText>
  if (output.output_type === 'error') {
    return <OutputText>{output.traceback?.join('\n') || `${output.ename}: ${output.evalue}`}</OutputText>
  }
  const data = output.data ?? {}
  const image = IMAGE_TYPES.find(type => type in data)
  if (image) return <img className="max-w-full px-2" src={`data:${image};base64,${joined(data[image])}`} alt="Cell output" />
  if ('text/plain' in data) return <OutputText>{joined(data['text/plain'])}</OutputText>
  return <p className="px-2 text-xs text-muted-foreground">Not shown here: {Object.keys(data).join(', ')}. JupyterLab shows it.</p>
}
