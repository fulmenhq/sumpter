# Process-run producer notes (extract-multi)

When a multi-file `extract-multi` run takes minutes or hours, operators need a
stable way to find the live process, watch settled progress, and read the final
outcome — without parsing workdir trees or relying on durable extract paths.

Sumpter can emit an opt-in **process-run/v0** flight recorder from
`recipes run extract-multi`: an owner-only process card (discovery root) and an
append-only NDJSON event stream under a platform runtime directory. This is
additive telemetry. Turning it off leaves extract outputs, exit codes, and
provenance unchanged. The card is **observe-only** in this release (no control
socket).

## Minimal enable

```bash
sumpter recipes run extract-multi \
  ./recipes/summary ./recipes/line-items \
  --file-list ./inputs.txt \
  --output-path ./out \
  --process-run
```

That publishes `card.json` + `events.ndjson` under
`<runtime>/proc/<run_id>/`. Add `--process-run-events <path>` when you want an
explicit stream path (alone = stream-only, no card). Pair with
`--artifact-descriptor --contract-base <dir>` so the sole terminal can carry
reference-only links to published data-artifact descriptors (see
[Terminal → data-artifact bridge](#terminal--data-artifact-bridge-opt-in)).

## Enabling

| Control                            | Effect                                                      |
| ---------------------------------- | ----------------------------------------------------------- |
| `--process-run`                    | Enable card + stream; runtime dir from env/platform default |
| `--process-run-runtime-dir <path>` | Override runtime root (implies process-run)                 |
| `SUMPTER_PROCESS_RUN_RUNTIME_DIR`  | Env override when the flag is empty                         |
| `--process-run-events <path>`      | Explicit stream path; alone enables stream-only (no card)   |

Runtime directory resolution order:

1. `--process-run-runtime-dir`
2. `SUMPTER_PROCESS_RUN_RUNTIME_DIR`
3. `$XDG_RUNTIME_DIR/sumpter`
4. `$TMPDIR/sumpter-process-run` (or the OS temp dir)

The runtime directory must **not** sit under `SUMPTER_HOME` or the workdir.
Ordinary placement/setup failures disable process-run and warn on stderr;
extraction continues (fail-open). A live reused `run_id` is fail-closed.

Layout under the runtime root:

```text
<runtime>/proc/<run_id>/reclaim.lock  # stable OS advisory lock for stale takeover (0600; never unlinked)
<runtime>/proc/<run_id>/claim.json    # exclusive ownership lease + identity tombstone (0600)
<runtime>/proc/<run_id>/claim.taking  # optional mid-takeover diagnostic (0600; non-authoritative)
<runtime>/proc/<run_id>/card.json     # discovery root while published (0600)
<runtime>/proc/<run_id>/events.ndjson # durable event stream (0600)
```

Directories are owner-only (`0700`). The claim carries `(pid, started_at)`, a
unique claim token, and a state (`live` or `exited`). Cleanup and reclaim always
verify the claim token so a loser never deletes a winner's slot. Stale reclaim
is serialized by an exclusive non-blocking kernel lock on `reclaim.lock` (flock
on Unix, LockFileEx on Windows); process death releases ownership automatically.
The lock file inode is never removed while the slot directory remains usable.
`claim.taking` may still be published for diagnostics while the OS lock is held,
but it is not the mutual-exclusion authority.

## Card lifecycle

- The card is schema-validated against the pinned process-run/v0 baseline
  **before** it is published. The final `card.json` appears only after a complete
  temp write (atomic no-replace hard-link only; no rename fallback); readers never observe a partial
  discovery root. Invalid pin material withholds both card and stream.
- The card is **telemetry-only** in this release (no control socket).
- **Clean exit** (including a normal failed extract): the card is withdrawn; the
  claim becomes an `exited` tombstone with the same identity; the event stream is
  **retained**. A later same-`run_id` open reclaims only when that identity is no
  longer live (fail-closed while the producer process is still alive).
- **Crash / kill / unrecovered panic**: the live claim and card remain so
  operators can discover the retained stream. Reclaim requires a proven-stale
  `(pid, started_at)` pair via atomic claim-token quarantine, serialized by
  `reclaim.lock` (active takeover holds the OS lock; busy peers see contention).
- If the event stream fail-open disables for any reason (caller write, autonomous
  heartbeat, or Sync/Close failure), the owned stream is removed and the card is
  withdrawn immediately so the discovery root never points at a missing partial.

## How to read the stream

The terminal event is **authoritative** for run outcome:

| Terminal event                   | Meaning                                           |
| -------------------------------- | ------------------------------------------------- |
| `completed`                      | Run finished successfully                         |
| `failed` with `reason=run_error` | Hard failure                                      |
| `failed` with `reason=partial`   | Continue-on-error partial outcome                 |
| `canceled`                       | Context cancellation (for example SIGINT/SIGTERM) |

Progress counters (`data.done` / `data.total`) count **settled** inputs, not
necessarily successful ones. After a hard failure, `done` may equal `total`
alongside a `failed` or `canceled` terminal. Consumers must not treat
`done == total` alone as success — always read the final terminal event.

Process-complete is also independent of artifact completeness: a process may
finish (or cancel) while output lifecycle is incomplete. That composition is
formalized when terminal events link to data-artifact descriptors.

### Terminal → data-artifact bridge (opt-in)

When both `--process-run` (or stream path) and `--artifact-descriptor` are
enabled, the sole terminal event may carry `data.artifacts[]` after each
referenced descriptor has been **successfully published**. Each entry uses the
process-run/v0 `artifactRef` shape:

| Field         | Value                                                                   |
| ------------- | ----------------------------------------------------------------------- |
| `artifact_id` | Exact `artifact_id` from the published descriptor (`urn:uuid:…`)        |
| `lifecycle`   | Exact descriptor lifecycle (never re-derived from the process terminal) |
| `descriptor`  | Portable non-locator ref: `<artifact_id>#descriptor`                    |

Rules:

- Without `--artifact-descriptor`, `data.artifacts` is **omitted** (not `[]`).
- A descriptor that fails to publish contributes no ref; publish failure remains
  an extract failure (not fail-open telemetry).
- Process terminal class (`completed` / `failed` / `canceled`) never rewrites
  artifact lifecycle — a failed process may still list a `complete` artifact.
- Refs are collected on the finalize/committer path only (single-writer); never
  from worker goroutines.
- The bridge is reference-only: no output paths, cloud URIs, recipe IDs/slugs,
  or secret-bearing locators appear in the event stream.

## Provenance

Process-run flags and paths are omitted from the sanitized provenance argv.
They are operator telemetry surfaces, not portable replay inputs.

## Where to go next

| Need                                         | Document                                                                               |
| -------------------------------------------- | -------------------------------------------------------------------------------------- |
| Multi-recipe extract-multi workflow          | [Extract Workflow](extract-workflow.md#run-multiple-recipes-in-one-pass-extract-multi) |
| Portable extract output (`data-artifact/v0`) | [Data-Artifact Producer Profile](data-artifact-producer-profile.md)                    |
| Product overview                             | [Sumpter Overview](sumpter_overview.md)                                                |
| Release narrative for this surface           | [v0.3.1 release notes](releases/v0.3.1.md)                                             |
