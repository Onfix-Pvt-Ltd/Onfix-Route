package gateway

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"time"

	"github.com/google/uuid"
	"llmr.local/pkg/route"
)

// The catalog is a separate admin-only projection. Credentials, prompts and
// replies are never fields of the gateway configuration or the catalog JSON.
// All workspace fields are protected by store.mu. Never hold it during HTTP.
type workspace struct {
	Host          string
	Accounts      map[string]*account
	Registrations []registration
	Favorites     map[string]bool
	busy          map[string]bool
	// Single-use dashboard confirmations, never persisted across restarts.
	checks     map[string]string
	checking   map[string]bool
	pending    *signIn
	loginError string
}

type account struct {
	Provider       string
	Revision       string
	Profile        string
	Remember, Auto bool
	Updated        time.Time
	Catalog        []entry
	Sealed         []byte `json:",omitempty"`
	credential     credential
	problem        string
	ctx            context.Context
	cancel         context.CancelFunc
}

type credential struct {
	Key                                      string
	Client, Subject, Refresh, IDToken, Scope string
	Expires                                  time.Time
}

// Keep only the client mapping and a non-identifying label after disconnect.
// A new login still has to verify the subject and the exact client audience.
type registration struct {
	ID, Client, SubjectHash, Label string
	Welcomed                       bool
}

func subjectHash(host, subject string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(host+"\x00"+subject)))
}

type entry struct {
	Model, Label, Protocol string
	Fresh, Missing, Ready  bool
	Detail                 string         `json:",omitempty"`
	Unsupported            string         `json:",omitempty"`
	OutputLimit            int            `json:",omitempty"`
	Evidence               *replyEvidence `json:",omitempty"`
}

func (a *account) id(m entry) string {
	sum := sha256.Sum256([]byte(a.Revision + "\x00" + m.Protocol + "\x00" + m.Model))
	return fmt.Sprintf("ws_%x", sum[:16])
}

func (s *store) openWorkspace() error {
	if _, err := s.db.Exec("CREATE TABLE IF NOT EXISTS workspace (id INTEGER PRIMARY KEY, data BLOB NOT NULL)"); err != nil {
		return err
	}
	var data []byte
	ws := workspace{Accounts: map[string]*account{}, Favorites: map[string]bool{}, busy: map[string]bool{},
		checks: map[string]string{}, checking: map[string]bool{}}
	err := s.db.QueryRow("SELECT data FROM workspace WHERE id=1").Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		ws.Host = uuid.New().URN()
		return s.saveWorkspace(ws)
	}
	if err != nil || json.Unmarshal(data, &ws) != nil || ws.Host == "" || ws.Accounts == nil || ws.Favorites == nil {
		return errors.New("could not read workspace settings")
	}
	var history []Receipt
	loadedHistory := false
	for name, a := range ws.Accounts {
		if a == nil || name != a.Provider || providers[name].base == "" || a.Revision == "" {
			return errors.New("invalid provider settings")
		}
		a.ctx, a.cancel = context.WithCancel(context.Background())
		for i := range a.Catalog {
			e := &a.Catalog[i]
			e.preflight(name)
			// Phase 13.1 stored only a Ready bit. Recover its age from an
			// exact workspace receipt, never from a label or catalog sync.
			if e.Ready && e.Evidence == nil && !e.Missing && e.Unsupported == "" {
				if !loadedHistory {
					history, _ = s.receipts()
					loadedHistory = true
				}
				id := a.id(*e)
				for _, rec := range history {
					if rec.Scope == "workspace" && rec.ModelRevision == a.Revision && rec.ModelID == id && rec.Model == e.Model && rec.Protocol == e.Protocol {
						if rec.Status == "completed" {
							e.Evidence = &replyEvidence{CheckedAt: rec.At, LastSuccess: rec.At, LatencyMS: rec.TotalMS}
						}
						break
					}
				}
			}
		}
		if providers[name].local {
			continue
		}
		if a.Remember && len(a.Sealed) > 0 {
			raw, e := unprotectAccount(a.Sealed, []byte(ws.Host+name+a.Revision))
			if e != nil || json.Unmarshal(raw, &a.credential) != nil {
				a.credential = credential{}
			}
			clear(raw)
		}
		if a.credential.Key == "" {
			a.problem = "Reconnect this provider to restore access."
		}
	}
	s.space = ws
	return nil
}

func (s *store) saveWorkspace(ws workspace) error {
	raw, err := json.Marshal(ws)
	if err == nil {
		_, err = s.db.Exec("INSERT OR REPLACE INTO workspace (id,data) VALUES (1,?)", raw)
	}
	if err != nil {
		return errors.New("could not save workspace preferences")
	}
	s.space = ws
	return nil
}

// Replace an entire immutable account snapshot at once. Refreshes retain the
// revision. A later connection to the same provider must never inherit access.
func (s *store) saveAccount(name string, next *account) error {
	ws := s.space
	old := ws.Accounts[name]
	ws.Accounts = maps.Clone(ws.Accounts)
	changed := old == nil || next == nil || old.Revision != next.Revision
	if changed && old != nil {
		ws.Favorites = maps.Clone(ws.Favorites)
		for _, m := range old.Catalog {
			delete(ws.Favorites, old.id(m))
		}
	}
	if next == nil {
		delete(ws.Accounts, name)
	} else {
		if name == "chatgpt" && changed {
			cred := next.credential
			digest := subjectHash(ws.Host, cred.Subject)
			for _, reg := range ws.Registrations {
				if reg.Client == cred.Client {
					if !matches(reg.SubjectHash, digest) {
						return errLogin
					}
					next.Profile = reg.ID
					break
				}
			}
			if next.Profile == "" {
				next.Profile = token("profile_")[:22]
				label := fmt.Sprintf("ChatGPT account %d", len(ws.Registrations)+1)
				ws.Registrations = append(ws.Registrations, registration{ID: next.Profile, Client: cred.Client, SubjectHash: digest, Label: label})
			}
		}
		if next.Remember && !providers[name].local && len(next.Sealed) == 0 {
			if !vaultSupported || next.credential.Key == "" {
				return errors.New("Credential storage unavailable. Connect for this session instead.")
			}
			raw, err := json.Marshal(next.credential)
			if err != nil {
				return errors.New("Could not encode provider access.")
			}
			next.Sealed, err = protectAccount(raw, []byte(ws.Host+name+next.Revision))
			clear(raw)
			if err != nil {
				return errors.New("Windows could not protect this credential. Connect for this session instead.")
			}
		}
		if changed {
			next.ctx, next.cancel = context.WithCancel(context.Background())
		}
		ws.Accounts[name] = next
	}
	if err := s.saveWorkspace(ws); err != nil {
		if changed && next != nil {
			next.cancel()
		}
		return err
	}
	if changed && old != nil {
		for _, m := range old.Catalog {
			delete(s.space.checks, old.id(m))
		}
		old.cancel()
	}
	return nil
}

// Only API-key deployments which match the original fixed endpoint and
// connection revision may use a shared credential. Plan tokens never export.
func (s *store) linkedKey(m route.Model) string {
	a := s.space.Accounts[m.Kind]
	if a == nil || m.Kind == "chatgpt" || a.Revision != m.Connection || providers[m.Kind].base != m.BaseURL {
		return ""
	}
	for _, e := range a.Catalog {
		if e.Model == m.Model && e.Protocol == m.Protocol && !e.Missing && e.Unsupported == "" {
			return a.credential.Key
		}
	}
	return ""
}
