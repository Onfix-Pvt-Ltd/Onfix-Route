package gateway

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"time"

	"llmr.local/internal/codex"
	"llmr.local/pkg/route"
	_ "modernc.org/sqlite"
)

type settings struct {
	route.Profile
	ClaudeID       string         `json:"claude_id,omitempty"`
	ClaudeRevision string         `json:"claude_revision,omitempty"`
	Experiment     *PilotProfile  `json:"profile"`
	Models         []route.Model  `json:"models"`
	Previous       *route.Profile `json:"-"`
}

type Receipt struct {
	TaggedTask     bool          `json:"tagged_task,omitempty"`
	Rating         *OutcomeEvent `json:"rating,omitempty"`
	Grade          *OutcomeEvent `json:"grade,omitempty"`
	PilotPercent   int           `json:"pilot_percent,omitempty"`
	PilotCandidate bool          `json:"pilot_candidate,omitempty"`
	ToolNames      []string      `json:"tool_names,omitempty"`
	Reviewed       *bool         `json:"reviewed_correct,omitempty"`
	Experiment     string        `json:"experiment,omitempty"`
	Workload       string        `json:"workload,omitempty"`
	Shadow         string        `json:"shadow,omitempty"`
	Protocol       string        `json:"protocol"`
	Session        string        `json:"session,omitempty"`
	Scope          string        `json:"scope,omitempty"`
	Reserved       float64       `json:"reserved_usd"`
	Tools          []string      `json:"tool_ids,omitempty"`
	ID             string        `json:"id"`
	At             time.Time     `json:"at"`
	Label          string        `json:"label"`
	Model          string        `json:"model"`
	ModelID        string        `json:"model_id,omitempty"`
	ModelRevision  string        `json:"model_revision,omitempty"`
	Destination    string        `json:"destination"`
	Local          bool          `json:"local"`
	Demo           bool          `json:"demo"`
	Reason         string        `json:"reason"`
	Status         string        `json:"status"`
	FirstMS        float64       `json:"first_ms"`
	TotalMS        float64       `json:"total_ms"`
	Input          int           `json:"input_tokens"`
	Output         int           `json:"output_tokens"`
	Known          bool          `json:"usage_known"`
	Cost           *float64      `json:"cost_usd"`
	Stream         bool          `json:"stream"`
	Attempts       int           `json:"attempts"`
	Detail         string        `json:"detail,omitempty"`
}

type State struct {
	Claude   ClaudeStatus `json:"claude"`
	Quotas   []Quota      `json:"quotas"`
	Codex    codex.Status `json:"codex"`
	Sessions []Session    `json:"sessions"`
	settings
	Base       string      `json:"base_url"`
	Undo       bool        `json:"undo_available"`
	UndoTarget *undoTarget `json:"undo_target,omitempty"`
	Receipts   []Receipt   `json:"receipts"`
}

type undoTarget struct {
	Label     string `json:"label"`
	LocalOnly bool   `json:"local_only"`
	BaseURL   string `json:"base_url"`
}

func (cfg settings) previousTarget() *undoTarget {
	if cfg.Previous != nil {
		for _, m := range cfg.Models {
			if m.ID == cfg.Previous.Pinned {
				return &undoTarget{m.Label, cfg.Previous.LocalOnly, m.BaseURL}
			}
		}
	}
	return nil
}

// A single connection owns the local writer lock. Configuration, the inference token,
// session metadata and the last 200 receipts are durable.
type store struct {
	space          workspace
	receiptsWriter receiptWriterQueue
	progress       rolloutJournal
	db             *sql.DB
	mu             sync.RWMutex
	cfg            settings
	key            string
	temporary      map[string]string
}

type diskConfig struct {
	Progress rolloutJournal `json:"rollout"`
	Current  settings       `json:"current"`
	Previous *route.Profile `json:"previous,omitempty"`
	Key      string         `json:"inference_key"`
}

func openStore(dir string) (*store, error) {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	file := filepath.Join(dir, "gateway.sqlite")
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", file)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	s := &store{db: db, temporary: map[string]string{}}
	if err = s.load(); err != nil {
		db.Close()
		return nil, err
	}
	return s, nil
}

func (s *store) load() error {
	_, err := s.db.Exec(`
        PRAGMA locking_mode=EXCLUSIVE;
        PRAGMA secure_delete=ON;
        CREATE TABLE IF NOT EXISTS config (id INTEGER PRIMARY KEY, snapshot BLOB NOT NULL);
        CREATE TABLE IF NOT EXISTS receipts (seq INTEGER PRIMARY KEY, item BLOB NOT NULL);
        CREATE TABLE IF NOT EXISTS sample_outcomes (
            id TEXT PRIMARY KEY, activation TEXT NOT NULL, task_digest TEXT NOT NULL,
            percent INTEGER NOT NULL, verdict BLOB
        );
        CREATE TRIGGER IF NOT EXISTS cap AFTER INSERT ON receipts
        BEGIN DELETE FROM receipts WHERE seq <= NEW.seq - 200; END;
        BEGIN EXCLUSIVE; COMMIT;`)
	if err != nil {
		return errors.New("cannot open local state, check permissions or close another gateway using this directory")
	}
	var raw []byte
	err = s.db.QueryRow("SELECT snapshot FROM config WHERE id=1").Scan(&raw)
	if err == sql.ErrNoRows {
		zero := 0.0
		s.key = token("llmr_")
		return s.save(settings{Profile: route.Profile{Pinned: "demo", LocalOnly: true}, Models: []route.Model{{ID: "demo", Kind: "demo", Label: "Demo model", Model: "demo", Verified: true, Local: true, InputRate: &zero, OutputRate: &zero}}})
	}
	if err != nil {
		return err
	}
	var disk diskConfig
	if json.Unmarshal(raw, &disk) != nil || disk.Key == "" || len(disk.Current.Models) == 0 {
		return errors.New("invalid local state")
	}
	s.cfg, s.key = disk.Current, disk.Key
	s.cfg.Previous = disk.Previous
	s.progress = disk.Progress
	return nil
}

func (s *store) save(cfg settings) error {
	return s.commit(cfg, s.progress.clone(), nil)
}

func (s *store) secret(m route.Model) string {
	if m.Connection != "" {
		return s.linkedKey(m)
	}
	if m.KeyEnv != "" {
		return os.Getenv(m.KeyEnv)
	}
	return s.temporary[m.ID]
}

// snapshot is called with at least a read lock. Do not expose key material
// through a model description, a receipt, or a route decision.
func (s *store) snapshot() settings {
	cfg := s.cfg
	cfg.Models = append([]route.Model(nil), cfg.Models...)
	for i, m := range cfg.Models {
		if m.Protocol == "" {
			cfg.Models[i].Protocol = "chat"
		}
		cfg.Models[i].HasKey = s.secret(m) != ""
		cfg.Models[i].NeedsKey = (m.Connection != "" || m.KeyEnv != "" || m.Temporary || m.Kind == "openai" || m.Kind == "anthropic" || m.Kind == "gemini") && !cfg.Models[i].HasKey
	}
	cfg.checkProfile()
	return cfg
}

func (s *store) receipts() ([]Receipt, error) {
	rows, err := s.db.Query("SELECT item FROM receipts ORDER BY seq DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Receipt{}
	for rows.Next() {
		var raw []byte
		var rec Receipt
		if err = rows.Scan(&raw); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, &rec); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (s *store) record(r Receipt) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	return s.receiptsWriter.insert(s.db, b)
}
