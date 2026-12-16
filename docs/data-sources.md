# Data sources

A data source is a program on a person’s computer that feeds the Atrace core. The core accepts normalized records only through `POST /v1/put` as newline-delimited JSON. A batch has at most 1,000 records and 4 MiB; records use stable native IDs, so repeating a batch is safe.

The source is configured with `--server`, `--token` (optional), `--source`, `--device`, and `--dir`. These can also be supplied with `ATRACE_SERVER`, `ATRACE_TOKEN`, `ATRACE_SOURCE`, and `ATRACE_DEVICE`. The device is display metadata; routing uses only the source name.

## The data sources in this repository (`client/sources/`)

Each is independent: its own folder, its own record types, no shared code.

| Source | Reads | Written in | Needs |
|---|---|---|---|
| `codex`, `pi`, `claude`, `agy` | the local session files (or databases) of an AI tool; one conversation per session | Go (`<name>-source sync`) | nothing |
| `blog` | the archive of a public GitHub repository; one post per article | JavaScript (`bun index.mjs`) | nothing |
| `weibo`, `xiaohongshu`, `x`, `bilibili`, `zhihu`, `github`, `douyin` | the signed-in account itself: posts, comments, likes, favorites | JavaScript (`bun index.mjs`) | an Ego browser profile signed in to the platform |
| `weibo-user`, `xiaohongshu-user` | the public posts and comments of ONE other account (`accountId` in `config.json`) | JavaScript | the same, any signed-in profile |

Collecting yourself and collecting someone else are two data sources, and so is each other account: copy the `-user` folder under a name of your own (for example `weibo-alice`); the folder name is its `source`.

A JavaScript source takes `ATRACE_SERVER`, `ATRACE_TOKEN`, `ATRACE_SOURCE` (default: its folder name), `ATRACE_TARGET` (comma-separated native ids, for a `refresh`), `ATRACE_FULL=1`, `ATRACE_DRY_RUN=1` or `--dry-run` (print the records, send nothing) and `ATRACE_EGO` (the Ego executable). Its exit code is `0` for success, `10` for not signed in, `11` for blocked by the platform (never retry), anything else is an error. Each folder has a README with its own details, `bun test` runs its offline tests, and `testdata/golden.ndjson` is the contract the core's tests ingest.

## The local session sources

The Codex source runs with `codex-source sync` and defaults to `~/.codex/sessions`. The Pi source runs with `pi-source sync` and defaults to `~/.pi/agent/sessions`. The Claude Code source runs with `claude-source sync` and defaults to `~/.claude/projects`. The Antigravity source runs with `agy-source sync` and defaults to `~/.gemini/antigravity-cli/conversations`. The owner's display name is `ATRACE_SELF_NAME`. They archive the words only: tool names, never commands, arguments or output; and no attachments, images or referenced files (the record has no place for one). The source is recorded, so anything more can be looked up there.

For a local preview without authentication, for example:

```sh
codex-source sync --server http://127.0.0.1:8184 --source codex-mini-eu --device laptop
pi-source sync --server http://127.0.0.1:8184 --source pi-mini-eu --device desktop
```

Use `sync --target <native_id>` to sync one session by its container ID. Both programs also read `ATRACE_TARGET` from the runner, which can include several comma-separated IDs. They check session headers and skip unrelated session bodies. Install each program with an executable `run` that invokes its `sync` command and a `config.json` as described in [the data source guide](../client/sources/AGENTS.md).
