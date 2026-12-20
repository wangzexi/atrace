# Xiaohongshu data source

Select a signed-in Ego `profileId` in `config.json`. From this directory, preview with `ATRACE_TARGET=<note id> bun index.mjs --dry-run`. Set `ATRACE_SERVER` for writes, and `ATRACE_TOKEN` if the server requires authentication. `ATRACE_SOURCE` defaults to `xiaohongshu`; `ATRACE_EGO` overrides `ego-browser`. `ATRACE_DRY_RUN=1` also prints NDJSON without writes or checkpoints.

Normal runs read the signed-in account's notes, the comments on them, and its likes and bookmarks. Refresh accepts comma-separated note ids. The source keeps list checkpoints in `state.json`. A liked or bookmarked note is opened to read it whole; if it can no longer be viewed, only the like or bookmark is written. Notes are opened 30 to 60 seconds apart, progress is saved after each, and a run stops after `budgetMinutes` (default 40) so the next one continues; a `--full` run larger than that starts over each time. Likes and bookmarks use stable `kind:actor:target` ids; migrated reactions keyed by historical database rows can overlap. Image addresses keep only the stable part. Exit 0 means success, 10 means sign-in required, and 11 means blocked; do not retry after 11.

Run `bun test` offline. `UPDATE_GOLDEN=1 bun test` regenerates the synthetic contract. A live check is needed for the platform's current page shapes.
