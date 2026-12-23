# 0013. A Design edit rewrites the template YAML

- Status: Accepted
- Date: 2026-12-22

## Context

The template editor has a YAML tab and a Design tab. Opening a stored version
regenerated its YAML from the Design model, so comments and formatting were
lost without any edit. The first correction went further than that problem: it
tried to keep comments through Design edits by comparing the model before and
after an edit and patching the difference into the author's text. The
comparison has to guess what the user did (a rename looks like a delete and an
add), so each bug led to more bookkeeping for the guess.

Comparable tools: Home Assistant's visual editor drops comments, and GitLab's
pipeline graph is a view beside a YAML editor.

## Decision

- The YAML text is stored and shown as written. Opening a version, switching
  tabs, validating and submitting never change it (ADR 0012).
- A Design edit writes the whole document again from the Design model. Nothing
  is patched into, or carried over from, the old text.
- When that would drop comments or formatting, Design says so before the edit.
- Text that Design cannot represent is edited in the YAML tab only.

## Alternatives considered

- **Patch the difference into the text.** Built and rejected, see Context.
- **Turn each Design control into an edit of its own YAML node.** No guessing,
  but every control needs its own text edit, for a benefit few tools offer.

## Consequences

- Comments survive only while a template is edited as YAML. Stored versions
  keep theirs.
