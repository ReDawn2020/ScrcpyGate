package notification

import (
	"context"
	"encoding/json"
	"github.com/Ange-Katrina/ScrcpyGate/server/internal/storage"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestDelivery uses a real one-shot Python process with a loopback recipient.
func TestDelivery(t *testing.T) {
	if os.Getenv("SG_PYTHON_INTEROP") != "1" {
		t.Skip("set SG_PYTHON_INTEROP=1 to use OnePush")
	}
	s, e := storage.Open(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	defer s.Close()
	if _, e = s.InitAdmin("example-admin-password", false); e != nil {
		t.Fatal(e)
	}
	if e = s.Provision(); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Exec("UPDATE users SET qq='123456',expires_at=unixepoch()+1000"); e != nil {
		t.Fatal(e)
	}
	messages := make(chan string, 5)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/send_msg" {
			messages <- r.URL.Query().Get("message")
		} else {
			var m map[string]any
			if e := json.NewDecoder(r.Body).Decode(&m); e != nil {
				t.Error(e)
			}
			messages <- m["title"].(string)
		}
		w.Write([]byte(`{"retcode":0}`))
	}))
	defer server.Close()
	q := Queue{DB: s, Root: filepath.Join("..", "..", "..")}
	conf := Config{Enabled: true, URL: server.URL, Events: []string{"account_expiring", "device_offline"}, Provider: "custom"}
	if e = q.Save(conf); e != nil {
		t.Fatal(e)
	}
	if strings.Contains(s.Setting("push_onepush_config", ""), server.URL) {
		t.Fatal("plaintext configuration")
	}
	now := time.Now().Unix()
	t.Setenv("NOTIFICATION_ALLOWED_HOSTS", "")
	if e = q.Tick(context.Background(), now); e != nil {
		t.Fatal(e)
	}
	var attempts int
	if e = s.QueryRow("SELECT attempts FROM push_deliveries WHERE state='pending'").Scan(&attempts); e != nil || attempts != 1 || len(messages) != 0 {
		t.Fatal("target should be denied", e)
	}
	t.Setenv("NOTIFICATION_ALLOWED_HOSTS", "127.0.0.1")
	if e = q.Tick(context.Background(), now+65); e != nil || len(messages) != 1 {
		t.Fatal("retry", e, len(messages))
	}
	if <-messages != "账户即将到期" {
		t.Fatal("template")
	}
	if e = q.Tick(context.Background(), now+130); e != nil || len(messages) != 0 {
		t.Fatal("duplicate")
	}
	conf.Provider = "gocqhttp"
	if e = q.Save(conf); e != nil {
		t.Fatal(e)
	}
	if e = q.Offline("dev", "10.2.3.4:5555", now); e != nil {
		t.Fatal(e)
	}
	if e = q.Tick(context.Background(), now+131); e != nil || len(messages) != 1 {
		t.Fatal("offline", e)
	}
	if text := <-messages; !strings.Contains(text, "Device") || strings.Contains(text, "5555") {
		t.Fatal("private endpoint")
	}
	conf.Events = append(conf.Events, "alas_error")
	if e = q.Save(conf); e != nil {
		t.Fatal(e)
	}
	tx, e := s.Begin()
	if e != nil {
		t.Fatal(e)
	}
	defer tx.Rollback()
	if e = q.QueueALASError(tx, "relay-test", "Phone", "Phone · Demo · ScriptError", now+132); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	if e = q.Tick(context.Background(), now+132); e != nil || len(messages) != 1 {
		t.Fatal("ALAS delivery", e)
	}
	if text := <-messages; !strings.Contains(text, "Phone · Demo · ScriptError") {
		t.Fatal("missing instance or cause", text)
	}
	if e = q.Offline("dev", "Demo", now+1); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Exec("UPDATE users SET enabled=0"); e != nil {
		t.Fatal(e)
	}
	if e = q.Tick(context.Background(), now+132); e != nil || len(messages) != 0 {
		t.Fatal("stale recipient")
	}
}

func TestRelayRecipientRevoked(t *testing.T) {
	s, err := storage.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err = s.InitAdmin("example-admin-password", false); err != nil {
		t.Fatal(err)
	}
	if err = s.Provision(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exec("UPDATE users SET qq='123456',must_change_password=0"); err != nil {
		t.Fatal(err)
	}
	q := Queue{DB: s}
	if err = q.Save(Config{Provider: "custom", URL: "https://example.org/hook", Enabled: true, Events: []string{"alas_error"}}); err != nil {
		t.Fatal(err)
	}
	tx, err := s.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	now := time.Now().Unix()
	if err = q.QueueALASError(tx, "demo", "Phone", "failure", now); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Exec("UPDATE users SET role='user'"); err != nil {
		t.Fatal(err)
	}
	if err = q.Tick(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	var state string
	if err = s.QueryRow("SELECT state FROM push_deliveries").Scan(&state); err != nil || state != "skipped" {
		t.Fatal(state, err)
	}
}
