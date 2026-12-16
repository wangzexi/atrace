# Blog data source

Reads the articles of a public GitHub repository from its source archive: every top-level directory holds a `README.md` (the article, with `created_at` in its front matter) and an `assets/` directory with its images. No login and no browser are needed. Set `repository`, `branch`, `login` (the author's account) and `name` in `config.json`. From this directory, preview with `bun index.mjs --dry-run`; set `ATRACE_SERVER` for writes, and `ATRACE_TOKEN` if the server requires authentication. `ATRACE_SOURCE` defaults to `blog`; `ATRACE_TARGET` is a comma-separated list of article ids (`id` in the front matter, else the first 12 hex digits of the SHA-256 of the directory name).

Each article is a post by the author; the Markdown is the text, its title is the entry's name (the text does not open with it again), and the images under its own `assets/` are uploaded as blobs and listed in `attrs.attachment` by their raw.githubusercontent.com address. Directories whose name starts with a dot, files outside article directories, and a directory's `refs/` are not read. Exit 0 means success; 11 means GitHub rate-limited the download.

Run `bun test` offline. `UPDATE_GOLDEN=1 bun test` regenerates the synthetic contract.
