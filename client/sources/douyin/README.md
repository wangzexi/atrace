# Douyin data source

Select the signed-in Ego `profileId` in `config.json`. Bun launches `ego-browser nodejs`; set `ATRACE_EGO` to override the executable. The folder name is the source name (`ATRACE_SOURCE`, default `douyin`).

Preview a small sample with `ATRACE_TARGET=101 bun index.mjs --dry-run`. Targets are comma-separated video IDs. Dry runs read Douyin and hash covers, but print NDJSON without contacting the core or advancing state. `ATRACE_DRY_RUN=1` is equivalent.

For writes, set `ATRACE_SERVER` and optionally `ATRACE_TOKEN`. Without targets, the source reads own works, likes, favorites and recommendations. It stores videos, authors, likes and bookmarks; recommendations are distinct bookmarks. It saves list checkpoints in `state.json` after successful writes. Normal runs read at most ten pages per list; `ATRACE_FULL=1` bypasses checkpoints and limits. Keep development samples small. Comments are not read.

Likes and bookmarks use stable IDs based on the action, actor and target. Cover URLs are normalized and uploaded as files. Exit 0 means success, 10 means sign-in required, and 11 means blocked; do not retry after 11.

Run `bun test` offline. Regenerate the synthetic contract with `UPDATE_GOLDEN=1 bun test`. Live verification of profile discovery, list requests, media and platform blocking is still needed.

A failed cover download stops the run. Checkpoints stop at the first saved ID, so pinned or reordered items may cause older unseen items to be missed.
