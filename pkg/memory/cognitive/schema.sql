-- Version 2. All secondary indexes use the private internal rowid.
-- External IDs are meaningful only together with the authenticated scope.
CREATE TABLE IF NOT EXISTS memory_jobs (
    source TEXT PRIMARY KEY,
    scope TEXT NOT NULL,
    payload BLOB NOT NULL,
    created INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS memory_checkpoints (
    scope TEXT NOT NULL,
    action TEXT NOT NULL,
    marker INTEGER NOT NULL,
    PRIMARY KEY(scope,action)
);
CREATE TABLE IF NOT EXISTS memory_cost (
    day TEXT PRIMARY KEY,
    calls INTEGER NOT NULL,
    tokens INTEGER NOT NULL
);
CREATE TABLE IF NOT EXISTS memory_turns (
    scope TEXT NOT NULL,
    source TEXT NOT NULL,
    payload BLOB NOT NULL,
    at INTEGER NOT NULL,
    PRIMARY KEY(scope,source)
);
CREATE INDEX IF NOT EXISTS memory_turn_time ON memory_turns(scope,at DESC);
CREATE TABLE IF NOT EXISTS memory_turn_refs (
    scope TEXT NOT NULL,
    source TEXT NOT NULL,
    session TEXT NOT NULL,
    content_hash TEXT NOT NULL,
    at INTEGER NOT NULL,
    pending INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(scope,source)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS memory_turn_pending ON memory_turn_refs(scope,pending);
CREATE TABLE IF NOT EXISTS memories (
    -- Sleep workers checkpoint on this key. Never reuse a forgotten rowid.
    rowid INTEGER PRIMARY KEY AUTOINCREMENT,
    scope TEXT NOT NULL,
    id TEXT NOT NULL,
    session TEXT NOT NULL,
    kind TEXT NOT NULL,
    subject TEXT NOT NULL,
    digest BLOB NOT NULL,
    status TEXT NOT NULL,
    sensitive INTEGER NOT NULL CHECK(sensitive IN (0,1)),
    pinned INTEGER NOT NULL,
    at INTEGER NOT NULL,
    updated INTEGER NOT NULL,
    expires INTEGER NOT NULL,
    valid_until INTEGER NOT NULL,
    supersedes TEXT NOT NULL,
    version INTEGER NOT NULL CHECK(version > 0),
    body TEXT NOT NULL CHECK(json_valid(body)),
    vector BLOB,
    recalls INTEGER NOT NULL,
    last_access INTEGER NOT NULL,
    UNIQUE(scope,id)
);
CREATE INDEX IF NOT EXISTS memory_timeline ON memories(scope,status,at DESC,rowid DESC);
CREATE INDEX IF NOT EXISTS memory_type ON memories(scope,status,kind,at DESC,rowid DESC);
CREATE INDEX IF NOT EXISTS memory_session ON memories(scope,session,status,at DESC,rowid DESC);
CREATE INDEX IF NOT EXISTS memory_pins ON memories(scope,status,pinned,at DESC,rowid DESC);
CREATE INDEX IF NOT EXISTS memory_updated ON memories(scope,updated,rowid);
CREATE INDEX IF NOT EXISTS memory_sweep ON memories(scope,rowid) WHERE sensitive=0 AND pinned=0 AND status IN ('active','cold');
CREATE INDEX IF NOT EXISTS memory_digest ON memories(scope,kind,sensitive,status,digest);
CREATE INDEX IF NOT EXISTS memory_predecessor ON memories(scope,supersedes) WHERE supersedes <> '';
CREATE UNIQUE INDEX IF NOT EXISTS memory_fact ON memories(scope,kind,sensitive,subject)
    WHERE subject <> '' AND status = 'active';

CREATE TABLE IF NOT EXISTS memory_versions (
    owner INTEGER NOT NULL REFERENCES memories(rowid) ON DELETE CASCADE,
    version INTEGER NOT NULL,
    body TEXT NOT NULL CHECK(json_valid(body)),
    PRIMARY KEY(owner,version)
) WITHOUT ROWID;

-- Keep historical source references until erasure, even after an edit.
CREATE TABLE IF NOT EXISTS memory_sources (
    owner INTEGER NOT NULL REFERENCES memories(rowid) ON DELETE CASCADE,
    digest BLOB NOT NULL,
    derived INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY(owner,digest)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS memory_by_source ON memory_sources(digest,owner);
CREATE TABLE IF NOT EXISTS memory_tombstones (
    scope TEXT NOT NULL,
    digest BLOB NOT NULL,
    PRIMARY KEY(scope,digest)
) WITHOUT ROWID;
CREATE TABLE IF NOT EXISTS memory_entities (
    owner INTEGER NOT NULL REFERENCES memories(rowid) ON DELETE CASCADE,
    entity TEXT NOT NULL,
    PRIMARY KEY(owner,entity)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS memory_by_entity ON memory_entities(entity,owner);
CREATE TABLE IF NOT EXISTS memory_relations (
    owner INTEGER NOT NULL REFERENCES memories(rowid) ON DELETE CASCADE,
    related TEXT NOT NULL,
    PRIMARY KEY(owner,related)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS memory_by_related ON memory_relations(related,owner);

-- Four independent projection bands keep semantic retrieval bounded.
CREATE TABLE IF NOT EXISTS memory_bands (
    owner INTEGER NOT NULL REFERENCES memories(rowid) ON DELETE CASCADE,
    scope TEXT NOT NULL,
    bucket INTEGER NOT NULL,
    PRIMARY KEY(owner,bucket)
) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS memory_by_band ON memory_bands(scope,bucket,owner DESC);

-- Input has already been split into Unicode words and overlapping CJK grams.
CREATE VIRTUAL TABLE IF NOT EXISTS memory_fts USING fts5(terms, tokenize='unicode61 remove_diacritics 0');
INSERT INTO memory_fts(memory_fts,rank) VALUES ('secure-delete',1);
CREATE TRIGGER IF NOT EXISTS memory_erase_fts AFTER DELETE ON memories BEGIN
    DELETE FROM memory_fts WHERE rowid = OLD.rowid;
END;
PRAGMA user_version = 2;
