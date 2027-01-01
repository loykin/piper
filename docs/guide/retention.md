# Delete old data

> Files: [`retention.yaml`](../../examples/guide/retention.yaml),
> [`retention-bucket.json`](../../examples/guide/retention-bucket.json)

Piper deletes no run before somebody says when. Records of what happened (requests of AI
agents, histories, sign-ins) go after a while by themselves.

## The runs of a project

**Data › Retention**, for a project admin. Both periods count from the end of a run:

| Period | Deletes | Keeps |
|---|---|---|
| Delete Files | the files and logs of the run | the run, its parameters and metrics, so experiments can still be compared |
| Delete Runs | all of it | the page of the experiment |

Each follows the installation, is never, or is a number of days. The page says what the
periods would delete now, before you save. A pass runs every hour. What it deletes
cannot be brought back.

### What stays

- A run marked **Keep**, with the button on the run or in the comparison of an experiment.
- A run that a service or a TensorBoard uses.
- The newest success of each pipeline, since `run: latest` deploys it.

A run says when it goes, or why it stays. A run whose files are gone can be run again
from the start, but not retried from a failed step.

A schedule can also keep only its last runs (`max_runs`); the same runs stay.

## The defaults of an installation

In the config file of each Member, and of a Home that runs workloads itself. `0` is never.

```yaml
server:
  retention:
    artifact_ttl: 720h   # the files of a run; off unless set
    run_ttl: 0s          # all of a run; off unless set
    record_ttl: 2160h    # finished requests and executions, histories; 90 days unless set
    audit_ttl: 8760h     # sign-ins and federation events; 365 days unless set, only on a Home
stats:
  metrics:
    retention: 0s        # metrics, when they should go before their run
```

**System › Settings** shows a system admin these periods for each Member. What a pass deleted,
or why it failed, is in the log of that server (`retention deleted`, `retention failed`).

With `stats.metrics.url` the metrics are in a store of their own, which keeps them as long as
you set there; see [metric-stores](metric-stores.md). The server does not start with
`stats.metrics.retention` as well. Metrics of a deleted run or project stay there until that store
drops them.

## The disk

| Where | After a delete |
|---|---|
| Built-in store | the files are gone at once |
| SQLite | the file shrinks after the pass |
| PostgreSQL | the space is used again; the files of the database rarely shrink |
| S3 | the objects are gone, but see below |

The first start of a version that can shrink a SQLite file rewrites it once. This needs as
much free disk as the file has data. Without it Piper works, and the file keeps its size.

## With S3

Two things stay in a bucket where Piper cannot see them. Give the bucket a rule for each:

- **Older versions**, when versioning is on. A delete only hides the object. System › Settings
  says whether versioning is on.
- **Parts of an upload that was cut off**, for example when a server stopped during it.

```json
{
  "Rules": [
    {
      "ID": "piper-older-versions",
      "Status": "Enabled",
      "Filter": { "Prefix": "projects/" },
      "NoncurrentVersionExpiration": { "NoncurrentDays": 7 },
      "Expiration": { "ExpiredObjectDeleteMarker": true }
    },
    {
      "ID": "piper-unfinished-uploads",
      "Status": "Enabled",
      "Filter": { "Prefix": "projects/" },
      "AbortIncompleteMultipartUpload": { "DaysAfterInitiation": 7 }
    }
  ]
}
```

```bash
aws s3api put-bucket-lifecycle-configuration --bucket <bucket> --lifecycle-configuration file://retention-bucket.json
```

This replaces all rules of the bucket; add them to the file if it has others. Another S3
server may take only a part of this.

**Never add a rule that expires current objects under `projects/`.** The bucket does not
know what a service uses, and would delete the model of one that runs. Let Piper decide
which files go.

Piper needs the right to delete (`s3:DeleteObject`). `s3:GetBucketVersioning` only lets
System › Settings say whether versioning is on.
