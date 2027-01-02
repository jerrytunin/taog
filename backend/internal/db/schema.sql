CREATE TABLE IF NOT EXISTS sources (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    host TEXT NOT NULL,
    root_path TEXT NOT NULL,
    enabled INTEGER NOT NULL DEFAULT 1,
    io_concurrency INTEGER NOT NULL DEFAULT 2,
    cron_schedule TEXT NOT NULL DEFAULT '',
    last_scan_at TEXT,
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE TABLE IF NOT EXISTS files (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    rel_path TEXT NOT NULL,
    filename TEXT NOT NULL,
    ext TEXT NOT NULL DEFAULT '',
    size_bytes INTEGER NOT NULL DEFAULT 0,
    mtime_ns INTEGER NOT NULL DEFAULT 0,
    device_id INTEGER NOT NULL DEFAULT 0,
    inode INTEGER NOT NULL DEFAULT 0,
    magic_mime TEXT NOT NULL DEFAULT '',
    ext_mismatch INTEGER NOT NULL DEFAULT 0,
    is_corrupt INTEGER NOT NULL DEFAULT 0,
    partial_hash TEXT NOT NULL DEFAULT '',
    blake3_hash TEXT NOT NULL DEFAULT '',
    phash INTEGER,
    thumb_path TEXT NOT NULL DEFAULT '',
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(source_id, rel_path)
);

CREATE TABLE IF NOT EXISTS file_texts (
    file_id INTEGER PRIMARY KEY REFERENCES files(id) ON DELETE CASCADE,
    extracted_text TEXT NOT NULL DEFAULT ''
);

CREATE INDEX IF NOT EXISTS idx_files_size ON files(size_bytes);
CREATE INDEX IF NOT EXISTS idx_files_blake3 ON files(blake3_hash);
CREATE INDEX IF NOT EXISTS idx_files_dev_inode ON files(device_id, inode);
CREATE INDEX IF NOT EXISTS idx_files_source_mtime ON files(source_id, mtime_ns);
CREATE INDEX IF NOT EXISTS idx_files_source_meta
    ON files(source_id, rel_path, size_bytes, mtime_ns, device_id, inode);
CREATE INDEX IF NOT EXISTS idx_files_health_issues
    ON files(source_id, rel_path)
    WHERE is_corrupt = 1 OR ext_mismatch = 1;
CREATE INDEX IF NOT EXISTS idx_files_phash_ready
    ON files(id, source_id)
    WHERE is_corrupt = 0 AND phash IS NOT NULL;
CREATE INDEX IF NOT EXISTS idx_files_audio
    ON files(id, source_id)
    WHERE is_corrupt = 0 AND magic_mime LIKE 'audio/%';
CREATE INDEX IF NOT EXISTS idx_files_blake3_present
    ON files(source_id, rel_path)
    WHERE is_corrupt = 0 AND blake3_hash != '';
CREATE INDEX IF NOT EXISTS idx_files_dedup_size
    ON files(size_bytes, source_id)
    WHERE is_corrupt = 0 AND size_bytes > 0;

CREATE VIEW IF NOT EXISTS files_fts_view AS
SELECT
    f.id AS id,
    f.filename AS filename,
    f.rel_path AS rel_path,
    COALESCE(ft.extracted_text, '') AS extracted_text
FROM files f
LEFT JOIN file_texts ft ON ft.file_id = f.id;

CREATE VIRTUAL TABLE IF NOT EXISTS files_fts USING fts5(
    filename,
    rel_path,
    extracted_text,
    content='files_fts_view',
    content_rowid='id'
);

CREATE TRIGGER IF NOT EXISTS files_ai AFTER INSERT ON files BEGIN
    INSERT INTO files_fts(rowid, filename, rel_path, extracted_text)
    VALUES (new.id, new.filename, new.rel_path, '');
END;

-- CRITICAL: MUST be BEFORE DELETE ON files so file_texts row still exists before ON DELETE CASCADE removes it!
CREATE TRIGGER IF NOT EXISTS files_bd BEFORE DELETE ON files BEGIN
    INSERT INTO files_fts(files_fts, rowid, filename, rel_path, extracted_text)
    VALUES ('delete', old.id, old.filename, old.rel_path,
        COALESCE((SELECT extracted_text FROM file_texts WHERE file_id = old.id), ''));
END;

-- Scoped to filename/rel_path AND guarded by WHEN so hash/corrupt/phash updates and same-name re-upserts do ZERO FTS5 work.
CREATE TRIGGER IF NOT EXISTS files_au AFTER UPDATE OF filename, rel_path ON files
WHEN old.filename IS NOT new.filename OR old.rel_path IS NOT new.rel_path
BEGIN
    INSERT INTO files_fts(files_fts, rowid, filename, rel_path, extracted_text)
    VALUES ('delete', old.id, old.filename, old.rel_path,
        COALESCE((SELECT extracted_text FROM file_texts WHERE file_id = old.id), ''));
    INSERT INTO files_fts(rowid, filename, rel_path, extracted_text)
    VALUES (new.id, new.filename, new.rel_path,
        COALESCE((SELECT extracted_text FROM file_texts WHERE file_id = new.id), ''));
END;

CREATE TRIGGER IF NOT EXISTS file_texts_ai AFTER INSERT ON file_texts BEGIN
    INSERT INTO files_fts(files_fts, rowid, filename, rel_path, extracted_text)
    SELECT 'delete', f.id, f.filename, f.rel_path, ''
    FROM files f WHERE f.id = new.file_id;
    INSERT INTO files_fts(rowid, filename, rel_path, extracted_text)
    SELECT f.id, f.filename, f.rel_path, new.extracted_text
    FROM files f WHERE f.id = new.file_id;
END;

CREATE TRIGGER IF NOT EXISTS file_texts_au AFTER UPDATE OF extracted_text ON file_texts
WHEN old.extracted_text IS NOT new.extracted_text
BEGIN
    INSERT INTO files_fts(files_fts, rowid, filename, rel_path, extracted_text)
    SELECT 'delete', f.id, f.filename, f.rel_path, old.extracted_text
    FROM files f WHERE f.id = old.file_id;
    INSERT INTO files_fts(rowid, filename, rel_path, extracted_text)
    SELECT f.id, f.filename, f.rel_path, new.extracted_text
    FROM files f WHERE f.id = new.file_id;
END;

CREATE TRIGGER IF NOT EXISTS file_texts_ad AFTER DELETE ON file_texts BEGIN
    INSERT INTO files_fts(files_fts, rowid, filename, rel_path, extracted_text)
    SELECT 'delete', f.id, f.filename, f.rel_path, old.extracted_text
    FROM files f WHERE f.id = old.file_id;
    INSERT INTO files_fts(rowid, filename, rel_path, extracted_text)
    SELECT f.id, f.filename, f.rel_path, ''
    FROM files f WHERE f.id = old.file_id;
END;

CREATE TABLE IF NOT EXISTS dir_merkle (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    dir_path TEXT NOT NULL,
    merkle_hash TEXT NOT NULL,
    file_count INTEGER NOT NULL DEFAULT 0,
    total_bytes INTEGER NOT NULL DEFAULT 0,
    updated_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    UNIQUE(source_id, dir_path)
);

CREATE INDEX IF NOT EXISTS idx_dir_merkle_hash ON dir_merkle(merkle_hash);

CREATE TABLE IF NOT EXISTS snapshots (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    source_id INTEGER NOT NULL REFERENCES sources(id) ON DELETE CASCADE,
    dir_path TEXT NOT NULL,
    total_bytes INTEGER NOT NULL DEFAULT 0,
    file_count INTEGER NOT NULL DEFAULT 0,
    captured_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE INDEX IF NOT EXISTS idx_snapshots_source_dir_time ON snapshots(source_id, dir_path, captured_at);

CREATE TABLE IF NOT EXISTS tags (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    name TEXT NOT NULL UNIQUE,
    color TEXT NOT NULL DEFAULT '#f59e0b'
);

CREATE TABLE IF NOT EXISTS file_tags (
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    tag_id INTEGER NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
    PRIMARY KEY(file_id, tag_id)
);

CREATE TABLE IF NOT EXISTS protected_paths (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    path_prefix TEXT NOT NULL UNIQUE,
    reason TEXT NOT NULL DEFAULT '',
    created_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now'))
);

CREATE TABLE IF NOT EXISTS bitrot_events (
    id INTEGER PRIMARY KEY AUTOINCREMENT,
    file_id INTEGER NOT NULL REFERENCES files(id) ON DELETE CASCADE,
    expected_blake3 TEXT NOT NULL,
    actual_blake3 TEXT NOT NULL,
    detected_at TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%SZ', 'now')),
    healed_at TEXT,
    healed_from_file_id INTEGER REFERENCES files(id) ON DELETE SET NULL,
    status TEXT NOT NULL DEFAULT 'detected'
);
