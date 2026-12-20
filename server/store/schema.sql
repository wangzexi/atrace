-- 1. 人与平台账号
CREATE TABLE IF NOT EXISTS person (
  id INTEGER PRIMARY KEY,
  name TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS account (
  id INTEGER PRIMARY KEY,
  source TEXT NOT NULL,                     -- 数据源名（如 'wechat'、'x'、'source-air'、'gmail-work'）
  native_id TEXT NOT NULL,                  -- 平台账号 ID
  name TEXT NOT NULL DEFAULT '',
  is_self INTEGER NOT NULL DEFAULT 0 CHECK (is_self IN (0, 1)),
  person_id INTEGER REFERENCES person (id) ON DELETE SET NULL,
  UNIQUE (source, native_id)
);

CREATE INDEX IF NOT EXISTS account_person ON account (person_id);

-- 2. 容器（feed：来源的活动集合；session：一段会话）
CREATE TABLE IF NOT EXISTS container (
  id INTEGER PRIMARY KEY,
  source TEXT NOT NULL,
  native_id TEXT NOT NULL,                  -- 如 'public'、'<pi_session_uuid>'
  kind TEXT NOT NULL CHECK (kind IN ('feed', 'session')),
  title TEXT NOT NULL DEFAULT '',
  head_native_id TEXT,                      -- 可选：分支型 AI 会话的当前活跃末尾 entry native_id
  meta TEXT CHECK (meta IS NULL OR json_valid(meta)), -- 轻量元信息（如 cwd、model）
  created_at BIGINT NOT NULL,               -- 创建时间（UTC 毫秒，会话的开始时间）
  updated_at BIGINT NOT NULL,               -- 最近活跃时间（UTC 毫秒）
  UNIQUE (source, native_id)
);

CREATE INDEX IF NOT EXISTS container_kind_created ON container (kind, created_at DESC);
CREATE INDEX IF NOT EXISTS container_kind_updated ON container (kind, updated_at DESC);

-- 3. 统一条目（帖子 / 评论 / 消息 / 事件 / 转发 / 点赞 / 收藏）
CREATE TABLE IF NOT EXISTS entry (
  id INTEGER PRIMARY KEY AUTOINCREMENT,     -- 永不复用 ID，同时作为 entry_fts 的稳定 rowid
  source TEXT NOT NULL,
  native_id TEXT NOT NULL,                  -- 同 source 内全局唯一
  container_id INTEGER NOT NULL REFERENCES container (id) ON DELETE RESTRICT,
  kind TEXT NOT NULL CHECK (kind IN ('post', 'comment', 'message', 'event', 'repost', 'like', 'bookmark')),
  actor_id INTEGER NOT NULL REFERENCES account (id),
  ref_native_id TEXT,                       -- 可选：指向同源的另一条 entry（评论目标 / 引用回复 / 转发 / 点赞 / 收藏 / AI 分支上一句）
  ts BIGINT NOT NULL,                       -- 发生时间（UTC 毫秒）
  seq INTEGER NOT NULL DEFAULT 0,           -- 同毫秒排序序号
  text TEXT NOT NULL DEFAULT '',            -- 正文（语音转写、转发评语、表情 emoji 均直接写在此列）
  attrs TEXT CHECK (attrs IS NULL OR json_valid(attrs)), -- 轻量扩展（如标题、链接、工具名）
  state TEXT NOT NULL DEFAULT 'live' CHECK (state IN ('live', 'undone', 'gone', 'deleted')),
  observed_at BIGINT NOT NULL,              -- 数据源上报的观察时间（UTC 毫秒）
  UNIQUE (source, native_id)
);

CREATE INDEX IF NOT EXISTS entry_container_order ON entry (container_id, ts, seq, id);
CREATE INDEX IF NOT EXISTS entry_actor ON entry (actor_id, ts DESC);
CREATE INDEX IF NOT EXISTS entry_ref ON entry (source, ref_native_id) WHERE ref_native_id IS NOT NULL;

-- 4. 历史修订（新快照与当前内容不同时，把旧内容推入本表和 entry_revision_blob）
CREATE TABLE IF NOT EXISTS entry_revision (
  entry_id INTEGER NOT NULL REFERENCES entry (id) ON DELETE CASCADE,
  rev INTEGER NOT NULL,
  text TEXT NOT NULL DEFAULT '',
  attrs TEXT CHECK (attrs IS NULL OR json_valid(attrs)),
  observed_at BIGINT NOT NULL,
  PRIMARY KEY (entry_id, rev)
);

-- 旧版本当时的整份附件列表
CREATE TABLE IF NOT EXISTS entry_revision_blob (
  entry_id INTEGER NOT NULL,
  rev INTEGER NOT NULL,
  idx INTEGER NOT NULL,
  kind TEXT NOT NULL,
  sha256 TEXT REFERENCES blob (sha256),
  name TEXT NOT NULL DEFAULT '',
  mime TEXT NOT NULL DEFAULT '',
  still_sha256 TEXT,
  original_url TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (entry_id, rev, idx),
  FOREIGN KEY (entry_id, rev) REFERENCES entry_revision (entry_id, rev) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS entry_revision_blob_sha256 ON entry_revision_blob (sha256) WHERE sha256 IS NOT NULL;

-- 5. 媒体与文件附件（SHA-256 内容寻址；仅存真正的文件附件，链接放 text/attrs）
CREATE TABLE IF NOT EXISTS blob (
  sha256 TEXT PRIMARY KEY NOT NULL,
  size_bytes BIGINT NOT NULL
);

CREATE TABLE IF NOT EXISTS entry_blob (
  entry_id INTEGER NOT NULL REFERENCES entry (id) ON DELETE CASCADE,
  idx INTEGER NOT NULL,
  kind TEXT NOT NULL CHECK (kind IN ('image', 'audio', 'video', 'file', 'draft')),
  sha256 TEXT REFERENCES blob (sha256),     -- NULL 表示按策略未下载，保留文件名与类型占位
  name TEXT NOT NULL DEFAULT '',
  mime TEXT NOT NULL DEFAULT '',
  still_sha256 TEXT CHECK (still_sha256 IS NULL OR kind = 'video'),
  original_url TEXT NOT NULL DEFAULT '',
  PRIMARY KEY (entry_id, idx)
);

CREATE INDEX IF NOT EXISTS entry_blob_sha256 ON entry_blob (sha256) WHERE sha256 IS NOT NULL;

-- 6. 公开发布（支持发布单条 entry 或整个会话 container；真外键防孤儿，禁止整体发布 feed 广场容器）
CREATE TABLE IF NOT EXISTS publication (
  id INTEGER PRIMARY KEY AUTOINCREMENT,
  ref TEXT NOT NULL UNIQUE,                 -- 对外公开的随机短串（不暴露内部整数主键）
  entry_id INTEGER REFERENCES entry (id) ON DELETE CASCADE,
  container_id INTEGER REFERENCES container (id) ON DELETE CASCADE,
  alias TEXT UNIQUE,                        -- 可选可读短链 /<alias>
  published_at BIGINT NOT NULL,
  CHECK ((entry_id IS NULL) != (container_id IS NULL))
);

CREATE UNIQUE INDEX IF NOT EXISTS publication_entry_uniq ON publication (entry_id) WHERE entry_id IS NOT NULL;
CREATE UNIQUE INDEX IF NOT EXISTS publication_container_uniq ON publication (container_id) WHERE container_id IS NOT NULL;

CREATE TRIGGER IF NOT EXISTS publication_guard_insert
BEFORE INSERT ON publication
BEGIN
  SELECT CASE
    WHEN NEW.entry_id IS NOT NULL AND EXISTS (SELECT 1 FROM entry WHERE id = NEW.entry_id AND state = 'deleted')
      THEN RAISE(ABORT, 'cannot publish deleted entry')
    WHEN NEW.container_id IS NOT NULL AND EXISTS (SELECT 1 FROM container WHERE id = NEW.container_id AND kind = 'feed')
      THEN RAISE(ABORT, 'cannot publish feed container as a whole')
  END;
END;

CREATE TRIGGER IF NOT EXISTS publication_guard_update
BEFORE UPDATE ON publication
BEGIN
  SELECT CASE
    WHEN NEW.entry_id IS NOT NULL AND EXISTS (SELECT 1 FROM entry WHERE id = NEW.entry_id AND state = 'deleted')
      THEN RAISE(ABORT, 'cannot publish deleted entry')
    WHEN NEW.container_id IS NOT NULL AND EXISTS (SELECT 1 FROM container WHERE id = NEW.container_id AND kind = 'feed')
      THEN RAISE(ABORT, 'cannot publish feed container as a whole')
  END;
END;

-- 7. 访问令牌（scope 如 'admin'、'write:*'、'write:source-air'、'read:feed'）
CREATE TABLE IF NOT EXISTS access_token (
  id INTEGER PRIMARY KEY,
  token_hash BLOB NOT NULL UNIQUE,
  scope TEXT NOT NULL,
  created_at BIGINT NOT NULL,
  revoked_at BIGINT
);

-- 8. 中文全文检索（contentless + contentless_delete + secure-delete；rowid 直接绑定 entry.id）
CREATE VIRTUAL TABLE IF NOT EXISTS entry_fts USING fts5(
  tokens,
  content = '',
  contentless_delete = 1,
  tokenize = 'unicode61 remove_diacritics 0'
);

INSERT INTO entry_fts(entry_fts, rank) VALUES ('secure-delete', 1);

CREATE TRIGGER IF NOT EXISTS entry_fts_delete
AFTER DELETE ON entry
BEGIN
  DELETE FROM entry_fts WHERE rowid = OLD.id;
END;

CREATE TABLE IF NOT EXISTS person_order (
  person_id INTEGER PRIMARY KEY REFERENCES person(id) ON DELETE CASCADE,
  position INTEGER NOT NULL UNIQUE
);

-- A reversible timeline preference, separate from permanent archive deletion.
CREATE TABLE IF NOT EXISTS web_hidden (
  entry_id INTEGER PRIMARY KEY REFERENCES entry(id) ON DELETE CASCADE
);
