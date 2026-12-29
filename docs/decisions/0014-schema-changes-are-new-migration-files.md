# 0014. After a release the schema changes by a new migration file

- Status: Accepted
- Date: 2026-12-30

## Context

[ADR 0008](0008-no-pre-release-compatibility.md) kept no compatibility while Piper had no
installations: a schema change edited `00001_baseline.sql`, and an existing database started
fresh. It leaves the question to a new ADR once Piper is released. v0.0.1 is released, and
the table `tensorboards` is the first schema change after it.

goose runs a file once per database and records its version, so an edit to a file that a
database has already run never reaches it.

## Decision

A migration file that is part of a release is not edited. The schema changes by a new file
with the next number, in the same change for SQLite and Postgres
(`internal/store/migrations/{control,execution}/{sqlite,postgres}/NNNNN_<what>.sql`). It runs
when the server starts. A file that no release contains yet may still be edited.

This is about the schema alone. The rest of ADR 0008 stands: a wrong structure is replaced at
its owner, with no wrappers, fallbacks or dual reads. A later change that has to convert
stored data decides that for itself.

## Alternatives considered

- **Keep editing the baseline.** A released installation would start without the new table and
  fail on its first use, or its owner would have to delete the database.
- **Create missing tables at startup in code.** A second way to define the schema, beside the
  migrations.

## Consequences

- An installation of the version before upgrades by starting the new one.
- There is no way back to the older version other than a copy of the database.
- The baseline alone no longer shows the whole schema; the files in order do.
