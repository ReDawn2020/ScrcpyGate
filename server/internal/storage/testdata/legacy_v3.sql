-- Three tables from an isolated, synthetic ScrcpyGate e29f44f database.
-- init_db, create_session and the two legacy encryptors produced these rows.
-- Keep their wire formats independent of the Go schema and encoders.
PRAGMA user_version = 3;
CREATE TABLE users (
    username TEXT PRIMARY KEY,
    password_hash TEXT NOT NULL,
    role TEXT NOT NULL CHECK(role IN ('admin','user')),
    created_at TEXT NOT NULL,
    must_change_password INTEGER NOT NULL DEFAULT 0 CHECK(must_change_password IN (0, 1)),
    video_mode TEXT NOT NULL DEFAULT 'normal' CHECK(video_mode IN ('normal','alas')),
    expires_at INTEGER NULL,
    enabled INTEGER NOT NULL DEFAULT 1 CHECK(enabled IN (0, 1)),
    last_login_at INTEGER NULL,
    last_login_ip TEXT NULL,
    alas_visible INTEGER NOT NULL DEFAULT 1 CHECK(alas_visible IN (0, 1)),
    password_reminder_pending INTEGER NOT NULL DEFAULT 0 CHECK(password_reminder_pending IN (0, 1)),
    qq TEXT NOT NULL DEFAULT ''
);
CREATE TABLE sessions (
    sid TEXT PRIMARY KEY,
    username TEXT NOT NULL,
    csrf_token TEXT NOT NULL,
    created_at INTEGER NOT NULL,
    expires_at INTEGER NOT NULL,
    idle_expires_at INTEGER NOT NULL,
    absolute_expires_at INTEGER NOT NULL,
    last_seen_at INTEGER,
    client_ip TEXT,
    user_agent TEXT,
    device_id TEXT
);
CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL);

INSERT INTO users (username, password_hash, role, created_at) VALUES
    ('admin', 'pbkdf2_sha256$310000$df277c635d0c0a86cb59a61820f511e6ada92c366b275b5d4990489181551704$fc60b0f72a85f3208e4e4985f4d305bd1c3dfabe5d165e10f85bfc18303f33fa', 'admin', '2026-12-28 01:25:02');
INSERT INTO sessions (sid, username, csrf_token, created_at, expires_at, idle_expires_at, absolute_expires_at, last_seen_at) VALUES
    ('b2d89a2e059a6bd465f1b1921e41d9f1f841cd29d3d00600b1d15b677484b27f', 'admin', 'LJ66ce1LKTmQn99D1NG0Dl38bQcJukx6', 1798392302, 1798435502, 1798435502, 1798997102, 1798392302);
INSERT INTO settings (key, value) VALUES
    ('alas_redawn_password', 'v1:siILpbBTzd_5Lbec61yFqo-4gwvdXNJyLFI2MLBybA5fhknesYCvL6oo'),
    ('push_onepush_config', 'p1:cOycL3PiLwC8c_mLEaemJyZJmxGEG7szfPSCciC5TEw');
