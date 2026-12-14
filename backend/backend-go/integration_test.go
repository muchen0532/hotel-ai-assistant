package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"
)

type lostReply struct{ *httptest.ResponseRecorder }

func (lostReply) Write([]byte) (int, error) { return 0, io.ErrClosedPipe }

// Run against a disposable database initialized with db/postgres_schema.sql and postgres_data.sql.
func TestPostgresHTTPContract(t *testing.T) {
	url := os.Getenv("HOTEL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("set HOTEL_TEST_DATABASE_URL to a disposable seeded PostgreSQL database")
	}
	ctx := context.Background()
	db, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	if _, err = db.Exec(ctx, schema); err != nil {
		t.Fatal(err)
	}
	llm := fakeModel(func(_ context.Context, m []message) (string, error) {
		if len(m) == 1 {
			return `{"intent":"general"}`, nil
		}
		return "测试回复", nil
	})
	var searches []string
	search := fakeSearch(func(_ context.Context, h, q, k string) ([]string, error) {
		searches = append(searches, h+"/"+k)
		return nil, nil
	})
	restart := func() http.Handler {
		t.Helper()
		f, err := buildFlow(ctx, llm, search)
		if err != nil {
			t.Fatal(err)
		}
		return server{store{db}, f}.handler()
	}
	h := restart()
	req := func(method, path string, body object, status int) string {
		t.Helper()
		b, _ := json.Marshal(body)
		r := httptest.NewRequest(method, path, strings.NewReader(string(b)))
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r)
		if out.Code != status {
			t.Fatalf("%s %s: status %d want %d: %s", method, path, out.Code, status, out.Body.String())
		}
		return out.Body.String()
	}
	login := func() string {
		t.Helper()
		body := req("POST", "/api/session/init", object{"hotel_code": "NEXSTAY", "room_number": "1204", "guest_name": "Test guest"}, 200)
		var m struct {
			SessionID string `json:"session_id"`
			Hotel     struct {
				ID string `json:"hotel_id"`
			} `json:"hotel"`
		}
		if err := json.Unmarshal([]byte(body), &m); err != nil || m.SessionID == "" || m.Hotel.ID != "nexstay" {
			t.Fatalf("unexpected login %s %v", body, err)
		}
		t.Cleanup(func() {
			_, _ = db.Exec(context.Background(), "DELETE FROM guest_sessions WHERE id::text=$1", m.SessionID)
		})
		return m.SessionID
	}
	session := login()
	other := login()
	chat := func(id, msg string, code int) string {
		return req("POST", "/api/chat/stream", object{"session_id": id, "hotel_id": "nexstay", "message": msg}, code)
	}
	for _, c := range []struct{ prompt, want string }{
		{"WiFi密码是多少？", `"info_grid":[{`}, {"游泳池", `"info_grid":[{`},
		{"推荐一家浪漫的餐厅", `"cards":[{`}, {"附近有什么文化景点", `"cards":[{`},
		{"你好", `测试回复`},
	} {
		if out := chat(session, c.prompt, 200); !strings.Contains(out, c.want) || !strings.Contains(out, `"type":"done"`) {
			t.Fatalf("unexpected SSE for %q: %s", c.prompt, out)
		}
	}
	if strings.Join(searches, ",") != "nexstay/restaurant,nexstay/attraction" {
		t.Fatalf("RAG not routed: %v", searches)
	}
	req("POST", "/api/chat/stream", object{"session_id": session, "hotel_id": "nexstay", "message": "继续",
		"history": []message{{Role: "user", Content: "Prior Java client message"}}}, 200)
	if out := req("GET", "/api/session/"+session, nil, 200); !strings.Contains(out, "Prior Java client message") {
		t.Fatal(out)
	}
	for i, action := range []string{"送条毛巾", "关窗帘", "寄存行李"} {
		paused := chat(session, action, 200)
		if !strings.Contains(paused, `"type":"interrupt"`) || strings.Contains(paused, `"type":"done"`) {
			t.Fatalf("incorrect pause: %s", paused)
		}
		chat(session, "另一条请求", 409)
		h = restart()
		if got := req("GET", "/api/session/pending/"+session, nil, 200); !strings.Contains(got, `"status":"pending"`) {
			t.Fatal(got)
		}
		if got := req("GET", "/api/session/"+session, nil, 200); !strings.Contains(got, `"next":["human_review"]`) {
			t.Fatal(got)
		}
		req("GET", "/api/session/"+other, nil, 404)
		approved := i != 1
		out := req("POST", "/api/chat/approve", object{"thread_id": session, "approved": approved}, 200)
		if strings.Contains(out, "暂不安排") == approved {
			t.Fatal(out)
		}
		out = req("GET", "/api/session/pending/"+session, nil, 200)
		if !strings.Contains(out, `"status":"completed"`) {
			t.Fatal(out)
		}
		req("POST", "/api/chat/approve", object{"thread_id": session, "approved": approved}, 400)
	}
	// Discard the first approval response, reconnect to a new backend, and replay.
	for _, op := range []string{"guest-press-a", "guest-press-b"} {
		body := object{"session_id": other, "hotel_id": "nexstay", "message": "送条毛巾", "request_id": op}
		for range 2 {
			out := req("POST", "/api/chat/stream", body, 200)
			if !strings.Contains(out, `"type":"interrupt"`) {
				t.Fatal(out)
			}
		}
		approval := object{"thread_id": other, "approved": true, "operation_id": op}
		b, _ := json.Marshal(approval)
		discard := lostReply{httptest.NewRecorder()}
		h.ServeHTTP(discard, httptest.NewRequest("POST", "/api/chat/approve", strings.NewReader(string(b))))
		if discard.Code != 200 || discard.Body.Len() != 0 {
			t.Fatalf("response-loss setup failed: %+v", discard)
		}
		h = restart()
		req("POST", "/api/chat/approve", approval, 200)
		if out := req("POST", "/api/chat/stream", body, 200); !strings.Contains(out, `"type":"done"`) {
			t.Fatal(out)
		}
		if out := req("GET", "/api/session/"+other+"/operations/"+op, nil, 200); !strings.Contains(out, `"status":"completed"`) {
			t.Fatal(out)
		}
		body["message"] = "送瓶水"
		req("POST", "/api/chat/stream", body, 409)
	}
	var count int
	if err := db.QueryRow(ctx, "SELECT count(*) FROM go_action_records WHERE session_id::text=$1", other).Scan(&count); err != nil || count != 2 {
		t.Fatalf("work-order records: got %d, want 2, error %v", count, err)
	}
	req("GET", "/api/session/"+session+"/operations/guest-press-a", nil, 404)
	req("POST", "/api/session/logout", object{"session_id": session}, 200)
	chat(session, "你好", 401)
}
