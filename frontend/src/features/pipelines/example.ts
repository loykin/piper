// The example a new user starts from (docs/design/example-pipeline.md): an
// ordinary template whose commands hold all of its code, so it needs no
// workspace, repository, package or credential. Its model folder carries the
// program that serves it, with the deploy form's default command: `python3
// $PIPER_MODEL_DIR/serve.py`.
import { getProjectSystemSettings } from '@/features/system/api'
import { createPipeline } from './api'
import { buildPipelineDraftYaml, defaultPipelineDraft, defaultPipelineStep, shellCommand } from './editor'
import { environmentDefaults } from './editorModel'
import type { PipelineTemplate } from './types'

export const EXAMPLE_NAME = 'example-house-price'
const EXAMPLE_IMAGE = 'python:3.12-slim'

const PREPARE = `cat > "$PIPER_OUTPUT_DIR/houses.csv" <<'CSV'
size,price
50,150
80,240
100,310
120,355
CSV
echo "wrote 4 houses"`

const TRAIN = `mkdir -p "$PIPER_OUTPUT_DIR/model"

# Fit a price per square meter and save it.
python3 - <<'PY'
import csv, json, os
houses = list(csv.DictReader(open(os.environ["PIPER_INPUT_DIR"] + "/data/houses.csv")))
sizes = [float(h["size"]) for h in houses]
prices = [float(h["price"]) for h in houses]
slope = sum(s * p for s, p in zip(sizes, prices)) / sum(s * s for s in sizes)
with open(os.environ["PIPER_OUTPUT_DIR"] + "/model/model.json", "w") as f:
    json.dump({"slope": slope}, f)
print("price per square meter:", round(slope, 2))
PY

# The program that serves the model: GET /?size=90 answers its price.
cat > "$PIPER_OUTPUT_DIR/model/serve.py" <<'PY'
import json, os
from http.server import BaseHTTPRequestHandler, HTTPServer
from urllib.parse import parse_qs, urlparse

folder = os.path.dirname(os.path.abspath(__file__))
slope = json.load(open(folder + "/model.json"))["slope"]

class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        size = float(parse_qs(urlparse(self.path).query).get("size", ["100"])[0])
        body = json.dumps({"size": size, "price": round(slope * size, 1)}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.end_headers()
        self.wfile.write(body)

HTTPServer(("0.0.0.0", int(os.environ["PIPER_SERVICE_PORT"])), Handler).serve_forever()
PY`

/** The example's YAML for an installation that owns `runtime`. */
export function examplePipelineYaml(runtime: string, namespaces: string[]): string {
  const draft = defaultPipelineDraft()
  return buildPipelineDraftYaml({
    ...draft,
    name: EXAMPLE_NAME,
    defaults: environmentDefaults(draft.defaults, runtime, EXAMPLE_IMAGE, namespaces),
    steps: [
      {
        ...defaultPipelineStep(),
        name: 'prepare',
        command: shellCommand(PREPARE),
        outputs: [{ name: 'data', path: 'houses.csv' }],
      },
      {
        ...defaultPipelineStep(),
        name: 'train',
        dependsOn: ['prepare'],
        command: shellCommand(TRAIN),
        inputs: [{ name: 'data', from: 'prepare/data' }],
        outputs: [{ name: 'model', path: 'model' }],
      },
    ],
  })
}

/** Submits the example to a project, for the runtime of the Member that owns it. */
export async function addExamplePipeline(projectId: string): Promise<PipelineTemplate> {
  const { runtime } = await getProjectSystemSettings(projectId)
  if (!runtime) throw new Error('System settings are not available.')
  return createPipeline(projectId, { yaml: examplePipelineYaml(runtime.type, runtime.namespaces ?? []) })
}
