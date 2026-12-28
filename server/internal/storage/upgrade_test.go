package storage_test

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/Ange-Katrina/ScrcpyGate/server/internal/audit"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
)

func checkV4(t *testing.T, db *storage.Store) {
	t.Helper()
	var version, retired int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 4 {
		t.Fatal("schema version", version, err)
	}
	err := db.QueryRow(`SELECT
		(SELECT count(*) FROM sqlite_schema WHERE name IN ('login_challenges','viewer_watch_sessions','access_ip_summary','audit_alerts','idx_access_records_country')) +
		(SELECT count(*) FROM pragma_table_info('access_records') WHERE name IN ('country','geo_db_epoch')) +
		(SELECT count(*) FROM settings WHERE key GLOB 'geo_*' OR key GLOB '_geo_*' OR key IN (
		'session_token_hash_v1','video_adaptive','video_quality_migration_version','auto_stop_time','auto_stop_minutes',
		'disconnect_seconds','unwatched_seconds','_access_log_last_drop_ts','_access_log_dropped_total',
		'ui_system_name','ui_language','ui_theme_mode'))`).Scan(&retired)
	if err != nil || retired != 0 {
		t.Fatal("retired schema or settings", retired, err)
	}
	if _, err = db.Exec(`SELECT id,expires,report FROM codec_cache LIMIT 0`); err != nil {
		t.Fatal(err)
	}
}

// Exercise a fresh installation, a populated v3 upgrade and an ordinary restart.
func TestUpgradeV3(t *testing.T) {
	dir := t.TempDir()
	s, err := storage.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	checkV4(t, s)
	if s.Setting("_admin_setup_pending", "") != "1" || s.Setting("alas_base_url", "") != "" {
		t.Fatal("incorrect setup or ALAS defaults")
	}
	public := s.PublicID("screen")
	const network = `{"revision":5,"scope":"lan","http_scope":"local","allowlist":["192.0.2.1"]}`
	if err := s.Save(map[string]string{"network_access_v1": network}); err != nil {
		t.Fatal(err)
	}
	_, err = s.Exec(`PRAGMA user_version=3;
		DROP TABLE codec_cache;
		CREATE TABLE login_challenges(id);
		CREATE TABLE viewer_watch_sessions(id);
		CREATE TABLE access_ip_summary(id);
		CREATE TABLE audit_alerts(id);
		ALTER TABLE access_records ADD COLUMN country TEXT NOT NULL DEFAULT '';
		ALTER TABLE access_records ADD COLUMN geo_db_epoch INTEGER;
		CREATE INDEX idx_access_records_country ON access_records(country, ts DESC);
		INSERT INTO access_records(ts,source_ip,status,decision,country) VALUES(1,'192.0.2.3',403,'deny_network','DE');
		INSERT INTO ip_bans(ip,created_ts,updated_ts,permanent) VALUES('192.0.2.3',1,1,1);
		DELETE FROM settings WHERE key='_admin_setup_pending';
		INSERT INTO users(username,password_hash,role,created_at) VALUES('owner','hash','admin','today');
		INSERT INTO devices(id,name,address,created_at) VALUES('screen','Demo','usb','today');
		INSERT INTO user_devices(username,device_id,can_control) VALUES('owner','screen',0);
		INSERT INTO user_alas_configs(username,config_name,config_key,device_id,can_run,can_edit,updated_at)
			VALUES('owner','Daily','daily','screen',0,1,1);
		INSERT INTO login_guard_state VALUES('state','{}','{}',1);
		INSERT INTO login_pow_challenges(challenge_id,provider,fingerprint,expires,ip,username) VALUES('active','pow','test',1,'local','owner');
		INSERT INTO settings(key,value) VALUES('session_token_hash_v1','1'),('geo_mode','observe'),('_geo_update_state','{}'),
			('ui_language','en'),('video_adaptive','false'),('_access_log_last_drop_ts','1'),
			('runtime_options_v1','{"VIEWER_WATCH_RETENTION_DAYS":7,"ADB_ROTATION_POLL_INTERVAL":1,"GEO_MODE":"off","SESSION_IDLE_HOURS":6}'),
			('runtime_options_v1:screen','{"webrtc":true}');`)
	if err != nil {
		t.Fatal(err)
	}
	log := audit.Start(s)
	log.Write(audit.Event{User: "owner", Action: "login_success", Status: 200})
	log.Close()
	before := audit.Verify(t.Context(), s)
	if before["ok"] != true || before["checked"] != 1 {
		t.Fatal(before)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		next, err := storage.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer next.Close()
		checkV4(t, next)
		if next.PublicID("screen") != public || next.Setting("_admin_setup_pending", "") != "" ||
			next.Setting("network_access_v1", "") != network || next.Setting("runtime_options_v1", "") != `{"SESSION_IDLE_HOURS":6}` ||
			next.Setting("runtime_options_v1:screen", "") != `{"webrtc":true}` {
			t.Fatal("lost device identity or active settings")
		}
		var retained int
		err = next.QueryRow(`SELECT count(*) FROM user_devices JOIN user_alas_configs USING(username,device_id)
			JOIN login_pow_challenges USING(username) WHERE config_key='daily' AND can_control=0 AND can_run=0 AND can_edit=1
			AND challenge_id='active' AND EXISTS (SELECT 1 FROM login_guard_state WHERE singleton='state')
			AND EXISTS (SELECT 1 FROM access_records WHERE status=403 AND decision='deny_network')
			AND EXISTS (SELECT 1 FROM ip_bans WHERE ip='192.0.2.3' AND permanent=1)`).Scan(&retained)
		if err != nil || retained != 1 {
			t.Fatal("lost grants, proof, ban or access records", retained, err)
		}
		if after := audit.Verify(t.Context(), next); after["ok"] != true || after["head_event_hash"] != before["head_event_hash"] {
			t.Fatal("changed audit chain", after)
		}
		if err = next.Close(); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"codec-cache.db", "mirror-history.sqlite3"} {
		if _, err := os.Stat(filepath.Join(dir, name)); !os.IsNotExist(err) {
			t.Fatal("unexpected side database", name, err)
		}
	}
}

// Even an error after setting the new version must restore all data and DDL.
func TestUpgradeRollback(t *testing.T) {
	s, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	_, err = s.Exec(`PRAGMA user_version=3;
		DROP TABLE codec_cache;
		CREATE TABLE login_challenges(id);
		INSERT INTO login_challenges VALUES(1);
		ALTER TABLE access_records ADD COLUMN country TEXT;
		ALTER TABLE access_records ADD COLUMN geo_db_epoch INTEGER;
		INSERT INTO settings VALUES('video_adaptive','false');
		CREATE TRIGGER fail_upgrade BEFORE INSERT ON settings WHEN new.key='device_public_salt'
		BEGIN SELECT RAISE(ABORT,'stop upgrade'); END;`)
	if err != nil {
		t.Fatal(err)
	}
	if other, err := storage.Open(s.Dir); err == nil {
		other.Close()
		t.Fatal("unexpected upgrade success")
	} else if !strings.Contains(err.Error(), "stop upgrade") {
		t.Fatal(err)
	}
	var version, old int
	if err = s.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 3 || s.Setting("video_adaptive", "") != "false" {
		t.Fatal("partial migration", version, err)
	}
	if err = s.QueryRow(`SELECT id FROM login_challenges WHERE NOT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='codec_cache')`).Scan(&old); err != nil || old != 1 {
		t.Fatal("partially committed DDL", old, err)
	}
	if _, err = s.Exec(`SELECT country,geo_db_epoch FROM access_records`); err != nil {
		t.Fatal(err)
	}
}

func TestUnsupportedSchema(t *testing.T) {
	for _, tc := range []struct{ name, sql string }{
		{"unversioned", `PRAGMA user_version=0`},
		{"old", `PRAGMA user_version=2`},
		{"future", `PRAGMA user_version=5`},
		{"missing accounts", `PRAGMA user_version=3; DROP TABLE users`},
		{"malformed sessions", `PRAGMA user_version=3; ALTER TABLE sessions DROP COLUMN csrf_token`},
		{"malformed runtime", `PRAGMA user_version=3; INSERT INTO settings VALUES('runtime_options_v1','{')`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, err := storage.Open(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err = s.Exec(`DELETE FROM settings WHERE key='_admin_setup_pending'; ` + tc.sql); err != nil {
				t.Fatal(err)
			}
			if db, err := storage.Open(s.Dir); err == nil {
				db.Close()
				t.Fatal("opened unsupported or malformed schema")
			}
			if s.Setting("_admin_setup_pending", "") != "" {
				t.Fatal("reopened first-run setup")
			}
		})
	}
}

func TestConcurrentFreshSetup(t *testing.T) {
	dir := t.TempDir()
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			db, err := storage.Open(dir)
			if err != nil {
				t.Error(err)
				return
			}
			defer db.Close()
			if db.Setting("_admin_setup_pending", "") != "1" {
				t.Error("missing first-run setup marker")
			}
		})
	}
	group.Wait()
}

func TestConcurrentV3Upgrade(t *testing.T) {
	s, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.Exec(`PRAGMA user_version=3; DELETE FROM settings WHERE key='_admin_setup_pending';
		ALTER TABLE access_records ADD COLUMN country TEXT; INSERT INTO settings VALUES('geo_mode','off')`); err != nil {
		t.Fatal(err)
	}
	var group sync.WaitGroup
	for range 4 {
		group.Go(func() {
			db, err := storage.Open(s.Dir)
			if err != nil {
				t.Error(err)
				return
			}
			defer db.Close()
			if err := db.PrepareAdminSetup(); err != nil || db.Setting("_admin_setup_pending", "") != "" {
				t.Error("empty users table reopened setup", err)
			}
		})
	}
	group.Wait()
	checkV4(t, s)
}
