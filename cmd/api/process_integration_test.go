//go:build postgres_process_integration && unix

package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestPostgresProcessRestart exercises the built API over a real listening socket.
// Run only against a migrated, disposable database with unused synthetic IDs.
func TestPostgresProcessRestart(t *testing.T) {
	dsn := os.Getenv("POSTGRES_TEST_DATABASE_URL")
	binary := os.Getenv("POSTGRES_TEST_API_BINARY")
	if dsn == "" || binary == "" {
		t.Fatal("POSTGRES_TEST_DATABASE_URL and POSTGRES_TEST_API_BINARY are required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Second)
	defer cancel()
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal("open test database failed")
	}
	defer db.Close()
	const item = "go-process-test-item"
	const eventID = "00000000-0000-4000-8000-000000000401"
	if _, err := db.ExecContext(ctx, `INSERT INTO public.catalog_items (id, title, tags, popularity, freshness)
VALUES ($1, 'Synthetic process test item', ARRAY['process-test'], 1, 1)`, item); err != nil {
		t.Fatal("insert synthetic process test item failed")
	}
	client := &http.Client{Timeout: 2 * time.Second}
	defer client.CloseIdleConnections()
	post := func(base, body string, want int, response string) {
		t.Helper()
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/v1/events", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		res, err := client.Do(req)
		if err != nil {
			t.Fatal("event request failed")
		}
		defer res.Body.Close()
		data, err := io.ReadAll(io.LimitReader(res.Body, 4096))
		if err != nil || res.StatusCode != want || strings.TrimSpace(string(data)) != response {
			t.Fatalf("event response: got status %d, want %d and expected body", res.StatusCode, want)
		}
	}
	event, err := json.Marshal(map[string]string{"event_id": eventID, "item_id": item, "event_type": "click"})
	if err != nil {
		t.Fatal(err)
	}
	first := startAPIProcess(t, ctx, binary, dsn, client)
	post(first.base, string(event), http.StatusCreated, `{"status":"created"}`)
	var original time.Time
	if err := db.QueryRowContext(ctx, `SELECT received_at FROM public.behavior_events WHERE event_id = $1`, eventID).Scan(&original); err != nil {
		t.Fatal("read original event failed")
	}
	first.stop(t)

	second := startAPIProcess(t, ctx, binary, dsn, client)
	post(second.base, string(event), http.StatusOK, `{"status":"duplicate"}`)
	post(second.base, strings.Replace(string(event), "click", "impression", 1), http.StatusConflict, `{"error":"event_id_conflict"}`)
	second.stop(t)
	var count int
	var received time.Time
	var eventType string
	if err := db.QueryRowContext(ctx, `SELECT count(*) FROM public.behavior_events WHERE item_id = $1`, item).Scan(&count); err != nil || count != 1 {
		t.Fatal("expected exactly one persisted event after restart")
	}
	if err := db.QueryRowContext(ctx, `SELECT received_at, event_type FROM public.behavior_events WHERE event_id = $1`, eventID).Scan(&received, &eventType); err != nil || !received.Equal(original) || eventType != "click" {
		t.Fatal("restart or retry changed the persisted event")
	}
}

type apiProcess struct {
	cmd     *exec.Cmd
	done    chan struct{}
	waitErr error
	base    string
}

func startAPIProcess(t *testing.T, ctx context.Context, binary, dsn string, client *http.Client) *apiProcess {
	t.Helper()
	logPath := filepath.Join(t.TempDir(), "api.log")
	logFile, err := os.Create(logPath)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, binary)
	cmd.Env = append(os.Environ(), "STORAGE_MODE=postgres", "REDIS_ADDR=", "DATABASE_URL="+dsn, "SYNTHETIC_EVENTS=1", "HTTP_ADDR=127.0.0.1:0")
	cmd.Stderr = logFile
	if err := cmd.Start(); err != nil {
		_ = logFile.Close()
		t.Fatal("start API process failed")
	}
	_ = logFile.Close()
	p := &apiProcess{cmd: cmd, done: make(chan struct{})}
	go func() {
		p.waitErr = cmd.Wait()
		close(p.done)
	}()
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		<-p.done
	})

	// The OS assigns the port; never reserve and release a guessed free port.
	address := regexp.MustCompile(`(?m)\baddr=(127\.0\.0\.1:[0-9]+)\s*$`)
	deadline := time.NewTimer(10 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-p.done:
			t.Fatal("API process exited before becoming reachable")
		case <-ctx.Done():
			t.Fatal("API process test canceled")
		case <-deadline.C:
			t.Fatal("API process did not become reachable in time")
		case <-ticker.C:
			data, err := os.ReadFile(logPath)
			if err != nil {
				t.Fatal("read API startup log failed")
			}
			if match := address.FindSubmatch(data); match != nil {
				base := "http://" + string(match[1])
				req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/healthz", nil)
				if err != nil {
					t.Fatal(err)
				}
				res, err := client.Do(req)
				if err == nil {
					_ = res.Body.Close()
					if res.StatusCode == http.StatusOK {
						p.base = base
						return p
					}
				}
			}
		}
	}
}

func (p *apiProcess) stop(t *testing.T) {
	t.Helper()
	if err := p.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal("signal API process failed")
	}
	select {
	case <-p.done:
		if p.waitErr != nil {
			t.Fatalf("API process did not exit successfully after SIGTERM: %v", p.waitErr)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("API process did not exit within the shutdown budget")
	}
}
