# Experimental Packages (`exp/`)

`exp/` holds GoWebComponents' experimental and specialized packages so the
module root stays focused on the stable core (`ui`, `html`, `css`, `state`,
`fetch`, `router`, `flags`) and supported production companions.

Per [docs/REFERENCE_MANUAL/15-design-notes-and-boundaries.md](../docs/REFERENCE_MANUAL/15-design-notes-and-boundaries.md),
packages in `exp/` are usable and tested, but their APIs may evolve across
minor releases with release notes and migration guidance. Keep app dependencies
on `exp/` behind small app-owned wrappers.

## Packages

- `exp/agentbridge`: live agent bridge protocol and command transport
- `exp/agentui`: declarative UI registry for agent inspection/actions
- `exp/compute`: off-thread compute helpers
- `exp/db`: SQLite (`exp/db/sqlite`), off-thread worker DB (`exp/db/offthread`), and durability (`exp/db/durability`)
- `exp/delta`: structural diff/patch helpers
- `exp/deprecation`: runtime deprecation warning emitter
- `exp/domain`: domain command/event projection helpers
- `exp/escalate`: fault escalation primitives
- `exp/gcpacing`: GC pause pacing and budget guards
- `exp/kvstate`: persisted key-value atom state
- `exp/localfirst`: local-first CRDT replica/text and presence helpers
- `exp/projection`: worker-backed state projections
- `exp/query`: generic-method query cache (`Fetch[T]`, `SWR[T]`, `Mutate[T]`) and devtools
- `exp/scheduler`: standalone scheduler helpers
- `exp/servercomponents`: experimental server components
- `exp/serverfn`: typed JSON-over-HTTP server functions (`CrossOriginProtection`, middleware, timeouts, typed client)
- `exp/textutil`: text helpers
- `exp/timetravel`: time-travel state history and devpanel
- `exp/trace`: UUIDv7 correlation IDs and zero-alloc span ring buffer
- `exp/wholestack`: single-binary embedded-assets + serverfn HTTP handler
- `exp/workbench`: interactive component workbench and fixtures
