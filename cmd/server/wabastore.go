package main

import (
	"context"
	"database/sql"
)

// wabaConfig is one official WhatsApp Cloud API (WABA) connection.
type wabaConfig struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	PhoneNumberID string `json:"phone_number_id"`
	WabaID        string `json:"waba_id"`
	AccessToken   string `json:"access_token"`
	AppSecret     string `json:"app_secret"`
	VerifyToken   string `json:"verify_token"`
	GraphVersion  string `json:"graph_version"`
	ForwardURL    string `json:"forward_url"`
	DisplayPhone  string `json:"display_phone"`
	// AppMode is "own" (the client's own Meta app: its app secret is set here)
	// or "provider" (the Tech Provider app configured once in wabaApp).
	AppMode string `json:"app_mode"`
}

const (
	appModeOwn      = "own"
	appModeProvider = "provider"
)

// wabaApp is the Tech Provider app shared by every "provider" session: one
// app secret, one webhook URL and the Embedded Signup configuration.
type wabaApp struct {
	AppID        string `json:"app_id"`
	AppSecret    string `json:"app_secret"`
	ConfigID     string `json:"config_id"` // Embedded Signup configuration ID
	VerifyToken  string `json:"verify_token"`
	GraphVersion string `json:"graph_version"`
	ForwardURL   string `json:"forward_url"`
	PublicURL    string `json:"public_url"` // public HTTPS base URL of WaCalls (tunnel/proxy)
}

type wabaStore struct{ db *sql.DB }

func newWabaStore(ctx context.Context, db *sql.DB) (*wabaStore, error) {
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS waba_sessions (
		id              TEXT PRIMARY KEY,
		name            TEXT NOT NULL,
		phone_number_id TEXT NOT NULL,
		waba_id         TEXT NOT NULL DEFAULT '',
		access_token    TEXT NOT NULL,
		app_secret      TEXT NOT NULL DEFAULT '',
		verify_token    TEXT NOT NULL DEFAULT '',
		graph_version   TEXT NOT NULL DEFAULT '',
		forward_url     TEXT NOT NULL DEFAULT '',
		display_phone   TEXT NOT NULL DEFAULT ''
	)`)
	if err != nil {
		return nil, err
	}
	// Columns added after the first release: ignore "duplicate column" errors.
	_, _ = db.ExecContext(ctx, `ALTER TABLE waba_sessions ADD COLUMN app_mode TEXT NOT NULL DEFAULT 'own'`)
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS waba_app (
		id            INTEGER PRIMARY KEY CHECK (id = 1),
		app_id        TEXT NOT NULL DEFAULT '',
		app_secret    TEXT NOT NULL DEFAULT '',
		config_id     TEXT NOT NULL DEFAULT '',
		verify_token  TEXT NOT NULL DEFAULT '',
		graph_version TEXT NOT NULL DEFAULT '',
		forward_url   TEXT NOT NULL DEFAULT '',
		public_url    TEXT NOT NULL DEFAULT ''
	)`); err != nil {
		return nil, err
	}
	return &wabaStore{db: db}, nil
}

func (s *wabaStore) getApp(ctx context.Context) (wabaApp, error) {
	var a wabaApp
	err := s.db.QueryRowContext(ctx, `SELECT app_id, app_secret, config_id, verify_token, graph_version,
		forward_url, public_url FROM waba_app WHERE id = 1`).
		Scan(&a.AppID, &a.AppSecret, &a.ConfigID, &a.VerifyToken, &a.GraphVersion, &a.ForwardURL, &a.PublicURL)
	if err == sql.ErrNoRows {
		return wabaApp{}, nil
	}
	return a, err
}

func (s *wabaStore) setApp(ctx context.Context, a wabaApp) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO waba_app (id, app_id, app_secret, config_id, verify_token,
		graph_version, forward_url, public_url) VALUES (1, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET app_id=excluded.app_id, app_secret=excluded.app_secret,
		config_id=excluded.config_id, verify_token=excluded.verify_token, graph_version=excluded.graph_version,
		forward_url=excluded.forward_url, public_url=excluded.public_url`,
		a.AppID, a.AppSecret, a.ConfigID, a.VerifyToken, a.GraphVersion, a.ForwardURL, a.PublicURL)
	return err
}

func (s *wabaStore) list(ctx context.Context) ([]wabaConfig, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id, name, phone_number_id, waba_id, access_token, app_secret,
		verify_token, graph_version, forward_url, display_phone, app_mode FROM waba_sessions ORDER BY rowid`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []wabaConfig
	for rows.Next() {
		var c wabaConfig
		if err := rows.Scan(&c.ID, &c.Name, &c.PhoneNumberID, &c.WabaID, &c.AccessToken, &c.AppSecret,
			&c.VerifyToken, &c.GraphVersion, &c.ForwardURL, &c.DisplayPhone, &c.AppMode); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

func (s *wabaStore) upsert(ctx context.Context, c wabaConfig) error {
	_, err := s.db.ExecContext(ctx, `INSERT INTO waba_sessions (id, name, phone_number_id, waba_id, access_token,
		app_secret, verify_token, graph_version, forward_url, display_phone, app_mode)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET name=excluded.name, phone_number_id=excluded.phone_number_id,
		waba_id=excluded.waba_id, access_token=excluded.access_token, app_secret=excluded.app_secret,
		verify_token=excluded.verify_token, graph_version=excluded.graph_version,
		forward_url=excluded.forward_url, display_phone=excluded.display_phone, app_mode=excluded.app_mode`,
		c.ID, c.Name, c.PhoneNumberID, c.WabaID, c.AccessToken, c.AppSecret, c.VerifyToken,
		c.GraphVersion, c.ForwardURL, c.DisplayPhone, c.AppMode)
	return err
}

func (s *wabaStore) delete(ctx context.Context, id string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM waba_sessions WHERE id = ?`, id)
	return err
}
