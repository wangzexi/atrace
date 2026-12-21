-- Only collected facts live here. A view layer opens this file read-only and keeps its own data elsewhere.
CREATE TABLE IF NOT EXISTS record (
  n INTEGER PRIMARY KEY,
  source TEXT NOT NULL,
  id TEXT NOT NULL,
  type TEXT NOT NULL,
  UNIQUE (source, id)
);
CREATE TABLE IF NOT EXISTS version (
  n INTEGER PRIMARY KEY,
  record INTEGER NOT NULL REFERENCES record (n),
  body TEXT NOT NULL,          -- the record as submitted, without raw, keys sorted
  received_at INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS version_record ON version (record, n);
-- The content is in files/ under its hash; only the declared type may change.
CREATE TABLE IF NOT EXISTS file (
  sha256 TEXT PRIMARY KEY,
  mime TEXT NOT NULL
);
CREATE TRIGGER IF NOT EXISTS version_no_update BEFORE UPDATE ON version BEGIN SELECT RAISE(ABORT, 'versions are never changed'); END;
CREATE TRIGGER IF NOT EXISTS version_no_delete BEFORE DELETE ON version BEGIN SELECT RAISE(ABORT, 'versions are never deleted'); END;
CREATE TRIGGER IF NOT EXISTS record_no_update BEFORE UPDATE ON record BEGIN SELECT RAISE(ABORT, 'records are never changed'); END;
CREATE TRIGGER IF NOT EXISTS record_no_delete BEFORE DELETE ON record BEGIN SELECT RAISE(ABORT, 'records are never deleted'); END;
