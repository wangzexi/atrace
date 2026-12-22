-- What the owner decided and the view's own tables. The facts are in the core; nothing here is a fact.
CREATE TABLE IF NOT EXISTS item (
  ref TEXT PRIMARY KEY,
  source TEXT NOT NULL,
  id TEXT NOT NULL,
  alias TEXT UNIQUE,
  state TEXT NOT NULL DEFAULT 'private' CHECK (state IN ('private', 'public', 'deleted')),
  UNIQUE (source, id)
);
CREATE TABLE IF NOT EXISTS person (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  name TEXT NOT NULL,
  position INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS person_account (
  source TEXT NOT NULL,
  id TEXT NOT NULL,
  person INTEGER NOT NULL REFERENCES person (id) ON DELETE CASCADE,
  PRIMARY KEY (source, id)
);
CREATE TABLE IF NOT EXISTS login (
  hash TEXT PRIMARY KEY,
  created_at INTEGER NOT NULL
);

-- Everything below is rebuilt from the core and may be dropped at any time (never the whole file).
CREATE TABLE IF NOT EXISTS cache_entry (
  source TEXT NOT NULL,
  id TEXT NOT NULL,
  kind TEXT NOT NULL,
  rec INTEGER NOT NULL,         -- the record's number in the core, for a stable order
  author TEXT,
  session TEXT,
  ref TEXT,
  quote INTEGER NOT NULL,       -- 1 for a repost with words of its own
  ts INTEGER,
  first_at INTEGER NOT NULL,    -- when the first version arrived
  gone INTEGER NOT NULL,        -- 1 when the latest version is an empty record
  PRIMARY KEY (source, id)
);
CREATE INDEX IF NOT EXISTS cache_entry_author ON cache_entry (source, author);
CREATE INDEX IF NOT EXISTS cache_entry_session ON cache_entry (source, session);
CREATE INDEX IF NOT EXISTS cache_entry_ref ON cache_entry (source, ref);
CREATE TABLE IF NOT EXISTS cache_use (
  hash TEXT NOT NULL,
  source TEXT NOT NULL,
  id TEXT NOT NULL,
  PRIMARY KEY (hash, source, id)
);
CREATE TABLE IF NOT EXISTS cache_cursor (
  only INTEGER PRIMARY KEY CHECK (only = 1),
  version INTEGER NOT NULL
);
