# Development handoff

## State

- Moved here on 2026-12-26 from [Server Inventory and Migration Manager's repository](https://github.com/TechSavageWorks/Server-Inventory-Configuration-Manager), with the history of its own files. Pull request numbers in older commits point there.
- Version: `release/VERSION`. Shared code: the commit `shared` is fixed at.

## Layout exceptions

- `shared/` is a submodule, not a copy (see `AGENTS.md`). There is no `go.mod` in the root; Go runs in `build/tree`.

## Known limits

- UEFI and GPT system drives only. Moving partitions is tested on virtual disks only.
- A power cut while Windows shrinks a partition is not tested.
