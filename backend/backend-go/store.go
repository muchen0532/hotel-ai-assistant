package main

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type object = map[string]any

type guest struct {
	Hotel     string
	Name      string
	Room      string
	HotelName string
	Location  string
	Locale    string
	Chips     []string
}

type store struct{ db *pgxpool.Pool }

const schema = `
CREATE TABLE IF NOT EXISTS go_chat_state (
 session_id uuid PRIMARY KEY REFERENCES guest_sessions(id) ON DELETE CASCADE,
 state jsonb NOT NULL
);
CREATE TABLE IF NOT EXISTS go_operations (
 session_id uuid NOT NULL REFERENCES guest_sessions(id) ON DELETE CASCADE,
 operation_id text NOT NULL,
 state jsonb NOT NULL,
 PRIMARY KEY (session_id,operation_id)
);
CREATE TABLE IF NOT EXISTS go_action_records (
 session_id uuid NOT NULL,
 operation_id text NOT NULL,
 kind text NOT NULL,
 payload jsonb NOT NULL,
 recorded_at timestamptz NOT NULL DEFAULT now(),
 PRIMARY KEY (session_id,operation_id),
 FOREIGN KEY (session_id,operation_id) REFERENCES go_operations ON DELETE CASCADE
);
`

func (s store) login(ctx context.Context, code, room, name string) (string, json.RawMessage, error) {
	var id string
	var hotel json.RawMessage
	err := s.db.QueryRow(ctx, `
 INSERT INTO guest_sessions(hotel_id,room_id,guest_name)
 SELECT h.id,r.id,$3 FROM hotels h JOIN rooms r ON r.hotel_id=h.id
 WHERE h.code=$1 AND r.room_number=$2 AND h.is_active AND r.is_active
 RETURNING id::text, (SELECT jsonb_build_object('hotel_id',h.id,'name',h.name,'tagline',h.tagline,
 'location',h.location,'locale',h.locale,'theme',h.theme,'quick_actions',h.quick_actions,
 'welcome_chips',h.welcome_chips) FROM hotels h WHERE h.id=hotel_id)`, code, room, name).Scan(&id, &hotel)
	return id, hotel, err
}

func (s store) logout(ctx context.Context, id string) error {
	_, err := s.db.Exec(ctx, "UPDATE guest_sessions SET is_active=false WHERE id::text=$1", id)
	return err
}

func beginGuest(ctx context.Context, db *pgxpool.Pool, id string) (pgx.Tx, guest, error) {
	var g guest
	tx, err := db.Begin(ctx)
	if err != nil {
		return nil, g, err
	}
	var chips []any
	err = tx.QueryRow(ctx, `
 SELECT h.id,gs.guest_name,r.room_number,h.name,h.location,h.locale,h.welcome_chips
 FROM guest_sessions gs JOIN rooms r ON r.id=gs.room_id JOIN hotels h ON h.id=gs.hotel_id
 WHERE gs.id::text=$1 AND gs.is_active AND gs.expires_at>now() FOR UPDATE OF gs`, id).
		Scan(&g.Hotel, &g.Name, &g.Room, &g.HotelName, &g.Location, &g.Locale, &chips)
	if err != nil {
		_ = tx.Rollback(context.Background())
		return nil, g, err
	}
	for _, chip := range chips {
		switch v := chip.(type) {
		case string:
			g.Chips = append(g.Chips, v)
		case map[string]any:
			if q := str(v, "query"); q != "" {
				g.Chips = append(g.Chips, q)
			}
		}
	}
	return tx, g, nil
}

type querier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

func readState(ctx context.Context, q querier, id string) (state, error) {
	var x state
	err := q.QueryRow(ctx, "SELECT state FROM go_chat_state WHERE session_id::text=$1", id).Scan(&x)
	return x, err
}

func readActiveState(ctx context.Context, q querier, id string) (state, error) {
	var x state
	err := q.QueryRow(ctx, `SELECT s.state FROM go_chat_state s JOIN guest_sessions g ON g.id=s.session_id
 WHERE s.session_id::text=$1 AND g.is_active AND g.expires_at>now()`, id).Scan(&x)
	return x, err
}

func writeState(ctx context.Context, tx pgx.Tx, x state) error {
	_, err := tx.Exec(ctx, `INSERT INTO go_chat_state(session_id,state) VALUES($1::uuid,$2)
 ON CONFLICT(session_id) DO UPDATE SET state=excluded.state`, x.SessionID, x)
	if err != nil || x.OperationID == "" {
		return err
	}
	x.History = nil
	_, err = tx.Exec(ctx, `INSERT INTO go_operations(session_id,operation_id,state) VALUES($1::uuid,$2,$3)
 ON CONFLICT(session_id,operation_id) DO UPDATE SET state=excluded.state`, x.SessionID, x.OperationID, x)
	return err
}

func readOperation(ctx context.Context, q querier, id, op string) (state, error) {
	var x state
	err := q.QueryRow(ctx, `SELECT o.state FROM go_operations o JOIN guest_sessions g ON g.id=o.session_id
 WHERE o.session_id::text=$1 AND o.operation_id=$2 AND g.is_active AND g.expires_at>now()`, id, op).Scan(&x)
	return x, err
}

func recordAction(ctx context.Context, tx pgx.Tx, x state) error {
	if x.OperationID == "" || x.Approved == nil || !*x.Approved || !x.NeedsApproval || len(x.Results) != 1 {
		return nil
	}
	_, err := tx.Exec(ctx, `INSERT INTO go_action_records(session_id,operation_id,kind,payload)
 VALUES($1::uuid,$2,$3,$4)`, x.SessionID, x.OperationID, x.Intent, x.Results[0])
	return err
}

func queryRows(ctx context.Context, tx pgx.Tx, sql string, args ...any) ([]object, error) {
	var rows []object
	err := tx.QueryRow(ctx, "SELECT coalesce(jsonb_agg(to_jsonb(t)),'[]'::jsonb) FROM ("+sql+") t", args...).Scan(&rows)
	return rows, err
}

func isMissing(err error) bool { return errors.Is(err, pgx.ErrNoRows) }
