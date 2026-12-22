# Xiaohongshu user data source

Set `profileId` to a signed-in Ego profile and `accountId` to the account whose public notes should be read in `config.json`. The signed-in account supplies the session only. The source reads the configured author's notes and their comments; it does not read likes or bookmarks. Notes are checked against the configured author before they are written.

From this directory, preview a single note with `ATRACE_TARGET=<note id> bun index.mjs --dry-run`. `ATRACE_TARGET` accepts comma-separated note IDs and finds each profile card for its access token. Set `ATRACE_SERVER` for writes and `ATRACE_TOKEN` if authentication is required. `ATRACE_SOURCE` defaults to `xiaohongshu-user`; `ATRACE_EGO` overrides `ego-browser`. `ATRACE_DRY_RUN=1` also prints NDJSON without writes or checkpoints. `ATRACE_FULL=1` requests a full run; ordinary runs use `state.json` checkpoints.

Exit 0 means success, 10 means sign-in required, and 11 means blocked; do not retry after 11. Run `bun test` offline. `UPDATE_GOLDEN=1 bun test` regenerates the synthetic contract. A live check is needed for the platform's current page shapes and access tokens.
