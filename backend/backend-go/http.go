package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
)

type server struct {
	store store
	flow  pipeline
}

type chatRequest struct {
	SessionID string    `json:"session_id"`
	HotelID   string    `json:"hotel_id"`
	Message   string    `json:"message"`
	RequestID string    `json:"request_id"`
	History   []message `json:"history"`
}

var operationIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}$`)

func (s server) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		if err := s.store.db.Ping(r.Context()); err != nil {
			problem(w, 503, "Database unavailable")
			return
		}
		reply(w, 200, object{"status": "ok", "service": "backend-go"})
	})
	mux.HandleFunc("POST /api/session/init", s.login)
	mux.HandleFunc("POST /api/session/logout", s.logout)
	mux.HandleFunc("DELETE /api/session", s.logout)
	mux.HandleFunc("POST /api/chat/stream", s.chat)
	mux.HandleFunc("POST /api/chat/approve", s.approve)
	mux.HandleFunc("GET /api/session/pending/{id}", s.status)
	mux.HandleFunc("GET /api/session/{id}", s.status)
	mux.HandleFunc("GET /api/session/{id}/operations/{op}", s.operation)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		w.Header().Set("Access-Control-Expose-Headers", "X-Operation-ID")
		if r.Method == http.MethodOptions {
			w.WriteHeader(204)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

func decode(w http.ResponseWriter, r *http.Request, dest any) bool {
	parser := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	if err := parser.Decode(dest); err != nil || parser.Decode(new(any)) != io.EOF {
		problem(w, 422, "Invalid JSON request")
		return false
	}
	return true
}

func reply(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(v); err != nil {
		slog.Debug("response write failed", "error", err)
	}
}
func problem(w http.ResponseWriter, status int, detail string) {
	reply(w, status, object{"detail": detail})
}
func internal(w http.ResponseWriter, err error) {
	slog.Error("request failed", "error", err)
	problem(w, 500, "Internal server error")
}

func (s server) login(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Code  string `json:"hotel_code"`
		Room  string `json:"room_number"`
		Guest string `json:"guest_name"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.Code == "" || req.Room == "" {
		problem(w, 422, "Hotel code and room number are required")
		return
	}
	id, hotel, err := s.store.login(r.Context(), strings.ToUpper(strings.TrimSpace(req.Code)), strings.TrimSpace(req.Room), strings.TrimSpace(req.Guest))
	if isMissing(err) {
		problem(w, 404, "Hotel code or room not found")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	reply(w, 200, object{"session_id": id, "hotel": hotel})
}

func (s server) logout(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"session_id"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.ID == "" {
		problem(w, 400, "session_id required")
		return
	}
	if err := s.store.logout(r.Context(), req.ID); err != nil {
		internal(w, err)
		return
	}
	if r.Method == http.MethodDelete {
		reply(w, 200, object{"status": "ok"})
		return
	}
	reply(w, 200, object{"ok": true})
}

func (s server) chat(w http.ResponseWriter, r *http.Request) {
	var req chatRequest
	if !decode(w, r, &req) {
		return
	}
	if req.SessionID == "" || req.HotelID == "" || strings.TrimSpace(req.Message) == "" {
		problem(w, 422, "session_id, hotel_id and message are required")
		return
	}
	if req.RequestID != "" && !operationIDPattern.MatchString(req.RequestID) {
		problem(w, 422, "Invalid request_id")
		return
	}
	for _, m := range req.History {
		if m.Role != "user" && m.Role != "assistant" {
			problem(w, 422, "Invalid history role")
			return
		}
	}
	f, ok := w.(http.Flusher)
	if !ok {
		problem(w, 500, "Streaming unavailable")
		return
	}
	ctx := r.Context()
	tx, g, err := beginGuest(ctx, s.store.db, req.SessionID)
	if isMissing(err) {
		problem(w, 401, "Session expired or not found")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	defer tx.Rollback(context.Background())
	if g.Hotel != req.HotelID {
		problem(w, 401, "Session does not belong to this hotel")
		return
	}
	if req.RequestID != "" {
		saved, err := readOperation(ctx, tx, req.SessionID, req.RequestID)
		switch {
		case err == nil:
			if saved.UserMessage != req.Message {
				problem(w, 409, "request_id already used for a different message")
				return
			}
			if err := tx.Commit(ctx); err != nil {
				internal(w, err)
				return
			}
			emitTurn(saved, eventStream(w, f, saved.OperationID))
			return
		case !isMissing(err):
			internal(w, err)
			return
		}
	}
	previous, err := readState(ctx, tx, req.SessionID)
	if err != nil && !isMissing(err) {
		internal(w, err)
		return
	}
	if previous.Pending {
		problem(w, 409, "This session has a pending approval")
		return
	}
	history := previous.History
	if len(req.History) > 0 {
		history = req.History[max(0, len(req.History)-20):]
	}
	x := state{SessionID: req.SessionID, OperationID: fallback(req.RequestID, rand.Text()), HotelID: g.Hotel, HotelName: g.HotelName, HotelLocation: g.Location, HotelLocale: g.Locale,
		HotelChips: g.Chips, GuestName: g.Name, Room: g.Room, UserMessage: req.Message, History: history}
	send := eventStream(w, f, x.OperationID)
	run, err := s.flow.Invoke(ctx, &execution{State: x, Guest: g, Tx: tx, Trace: func(label, status string) {
		switch label {
		case "classify", "execute_tools", "generate":
			send(object{"type": "meta", "meta": metadata{Trace: []traceStep{{label, status}}}})
		}
	}})
	if err == nil {
		err = writeState(ctx, tx, run.State)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			slog.Error("chat turn failed", "operation_id", x.OperationID, "error", err)
		}
		send(object{"type": "error", "error": "Chat turn did not complete. Please check its status."})
		return
	}
	emitTurn(run.State, send)
}

func eventStream(w http.ResponseWriter, f http.Flusher, op string) func(object) {
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	if op != "" {
		w.Header().Set("X-Operation-ID", op)
	}
	return func(payload object) {
		data, err := json.Marshal(payload)
		if err != nil {
			return
		}
		if _, err = fmt.Fprintf(w, "data: %s\n\n", data); err == nil {
			f.Flush()
		}
	}
}

func emitTurn(x state, send func(object)) {
	if x.Pending {
		send(object{"type": "interrupt", "data": object{
			"intent": x.Intent, "room_number": x.Room, "action": fallback(x.RoomAction, fallback(x.Item, x.Service)),
			"detail": fallback(x.RoomValue, x.Detail), "message": "请确认是否执行该操作", "operation_id": x.OperationID,
		}})
		return
	}
	send(object{"type": "meta", "meta": x.Meta})
	words := strings.Split(x.Response, " ")
	for i := 0; i < len(words); i += 3 {
		end := min(i+3, len(words))
		delta := strings.Join(words[i:end], " ")
		if end < len(words) {
			delta += " "
		}
		send(object{"type": "text_delta", "delta": delta})
	}
	send(object{"type": "done"})
}

func (s server) approve(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID          string `json:"thread_id"`
		Approved    *bool  `json:"approved"`
		OperationID string `json:"operation_id"`
	}
	if !decode(w, r, &req) {
		return
	}
	if req.ID == "" || req.Approved == nil {
		problem(w, 422, "thread_id and approved are required")
		return
	}
	ctx := r.Context()
	tx, g, err := beginGuest(ctx, s.store.db, req.ID)
	if isMissing(err) {
		problem(w, 400, "No pending approval for this session")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	defer tx.Rollback(context.Background())
	x, err := readState(ctx, tx, req.ID)
	if err != nil && !isMissing(err) {
		internal(w, err)
		return
	}
	if req.OperationID != "" {
		saved, err := readOperation(ctx, tx, req.ID, req.OperationID)
		if isMissing(err) {
			problem(w, 404, "Operation not found")
			return
		}
		if err != nil {
			internal(w, err)
			return
		}
		if !saved.Pending && saved.Approved != nil && *saved.Approved == *req.Approved {
			if err := tx.Commit(ctx); err != nil {
				internal(w, err)
				return
			}
			sendApproval(w, saved)
			return
		}
		if !saved.Pending || x.OperationID != req.OperationID {
			problem(w, 409, "Operation does not match pending approval")
			return
		}
	}
	if !x.Pending {
		problem(w, 400, "No pending approval for this session")
		return
	}
	run, err := s.flow.Invoke(ctx, &execution{State: x, Guest: g, Tx: tx, Decision: req.Approved})
	if err == nil {
		err = writeState(ctx, tx, run.State)
	}
	if err == nil {
		err = recordAction(ctx, tx, run.State)
	}
	if err == nil {
		err = tx.Commit(ctx)
	}
	if err != nil {
		internal(w, err)
		return
	}
	sendApproval(w, run.State)
}

func sendApproval(w http.ResponseWriter, x state) {
	reply(w, 200, object{"session_id": x.SessionID, "operation_id": x.OperationID, "approved": x.Approved,
		"response_text": x.Response, "response_meta": x.Meta})
}

func (s server) operation(w http.ResponseWriter, r *http.Request) {
	x, err := readOperation(r.Context(), s.store.db, r.PathValue("id"), r.PathValue("op"))
	if isMissing(err) {
		problem(w, 404, "Operation not found")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	status := "completed"
	if x.Pending {
		status = "pending"
	}
	reply(w, 200, object{"operation_id": x.OperationID, "status": status, "approved": x.Approved,
		"response_text": x.Response, "response_meta": x.Meta})
}

func (s server) status(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	ctx := r.Context()
	x, err := readActiveState(ctx, s.store.db, id)
	if isMissing(err) {
		problem(w, 404, "Session not found")
		return
	}
	if err != nil {
		internal(w, err)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/session/pending/") {
		if x.Pending || x.Response == "" {
			reply(w, 200, object{"status": "pending"})
			return
		}
		reply(w, 200, object{"status": "completed", "response_text": x.Response, "response_meta": x.Meta})
		return
	}
	next := []string{}
	if x.Pending {
		next = append(next, "human_review")
	}
	reply(w, 200, object{"session_id": id, "state": x, "next": next})
}
