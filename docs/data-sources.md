# Data sources

A data source is a program on a person’s computer that feeds the Atrace core. The core accepts normalized records only through `POST /v1/put` as newline-delimited JSON. A batch has at most 1,000 records and 4 MiB; records use stable native IDs, so repeating a batch is safe.

The source is configured with `--server`, `--token` (optional), `--source`, `--device`, and `--dir`. These can also be supplied with `ATRACE_SERVER`, `ATRACE_TOKEN`, `ATRACE_SOURCE`, and `ATRACE_DEVICE`. The device is display metadata; routing uses only the source name.

The Codex source runs with `codex-source sync` and defaults to `~/.codex/sessions`. The Pi source runs with `pi-source sync` and defaults to `~/.pi/agent/sessions`. Each is an independent Go program with its own module and wire record types.

For a local preview without authentication, for example:

```sh
codex-source sync --server http://127.0.0.1:8184 --source codex-mini-eu --device laptop
pi-source sync --server http://127.0.0.1:8184 --source pi-mini-eu --device desktop
```
