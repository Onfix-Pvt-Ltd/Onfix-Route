// Package projects records folders explicitly selected in a local profile.
package projects

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

type Project struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Path      string `json:"path"`
	Branch    string `json:"branch"`
	Repo      string `json:"repo"`
	Available bool   `json:"available"`
}

type Entry struct {
	Name string `json:"name"`
	Dir  bool   `json:"dir"`
}

type Store struct{ dataDir string }

func New(dataDir string) *Store { return &Store{dataDir: dataDir} }

var (
	errStorage = errors.New("could not access the local project registry")
	errFolder  = errors.New("choose an accessible local folder using its absolute path")
	errMissing = errors.New("project is no longer registered")
	errChanged = errors.New("project folder is unavailable or has been replaced")
	errCreate  = errors.New("could not create the folder; choose a new name under a writable folder")
)

func (s *Store) database() (*sql.DB, error) {
	if s.dataDir == "" || os.MkdirAll(s.dataDir, 0700) != nil {
		return nil, errStorage
	}
	path := filepath.Join(s.dataDir, "projects.sqlite")
	f, e := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if e != nil {
		return nil, errStorage
	}
	if f.Close() != nil {
		return nil, errStorage
	}
	db, e := sql.Open("sqlite", path)
	if e != nil {
		return nil, errStorage
	}
	db.SetMaxOpenConns(1)
	_, e = db.Exec(`PRAGMA busy_timeout=5000;
	CREATE TABLE IF NOT EXISTS projects (
		id TEXT PRIMARY KEY, path_key TEXT UNIQUE NOT NULL, path TEXT NOT NULL,
		identity TEXT NOT NULL, repo TEXT NOT NULL, recent INTEGER NOT NULL)`)
	if e != nil {
		db.Close()
		return nil, errStorage
	}
	return db, nil
}

type record struct {
	Project
	identity string
}

func (r record) open() (*os.File, error) {
	f, id, e := folder(r.Path)
	if e != nil {
		return nil, errChanged
	}
	if id != r.identity {
		f.Close()
		return nil, errChanged
	}
	return f, nil
}

func (r record) status() Project {
	r.Name = filepath.Base(r.Path)
	f, e := r.open()
	if e == nil {
		r.Available = true
		r.Branch = branch(r.Path, f)
		f.Close()
	}
	return r.Project
}

func (s *Store) List() ([]Project, error) {
	db, e := s.database()
	if e != nil {
		return nil, e
	}
	defer db.Close()
	rows, e := db.Query("SELECT id,path,identity,repo FROM projects ORDER BY recent DESC, id")
	if e != nil {
		return nil, errStorage
	}
	defer rows.Close()
	out := []Project{}
	for rows.Next() {
		var r record
		if rows.Scan(&r.ID, &r.Path, &r.identity, &r.Repo) != nil {
			return nil, errStorage
		}
		out = append(out, r.status())
	}
	if rows.Err() != nil {
		return nil, errStorage
	}
	return out, nil
}

func (s *Store) lookup(id string) (record, error) {
	db, e := s.database()
	if e != nil {
		return record{}, e
	}
	defer db.Close()
	var r record
	e = db.QueryRow("SELECT id,path,identity,repo FROM projects WHERE id=?", id).Scan(&r.ID, &r.Path, &r.identity, &r.Repo)
	if e == sql.ErrNoRows {
		return r, errMissing
	}
	if e != nil {
		return r, errStorage
	}
	return r, nil
}

func (s *Store) Get(id string) (Project, error) {
	r, e := s.lookup(id)
	if e != nil {
		return Project{}, e
	}
	p := r.status()
	if !p.Available {
		return Project{}, errChanged
	}
	return p, nil
}

func (s *Store) Open(path string) (Project, error) {
	f, identity, e := folder(path)
	if e != nil {
		return Project{}, e
	}
	defer f.Close()
	return s.register(filepath.Clean(path), identity, "", f)
}

func (s *Store) register(path, identity, repo string, f *os.File) (Project, error) {
	key := path
	if runtime.GOOS == "windows" {
		key = strings.ToLower(key)
	}
	db, e := s.database()
	if e != nil {
		return Project{}, e
	}
	defer db.Close()
	p := Project{Path: path, Name: filepath.Base(path), Available: true, Branch: branch(path, f)}
	e = db.QueryRow(`INSERT INTO projects (id,path_key,path,identity,repo,recent) VALUES (?,?,?,?,?,?)
	ON CONFLICT(path_key) DO UPDATE SET
	id=CASE WHEN identity=excluded.identity THEN id ELSE excluded.id END,
	repo=CASE WHEN identity=excluded.identity AND excluded.repo='' THEN repo ELSE excluded.repo END,
	path=excluded.path, identity=excluded.identity, recent=excluded.recent
	RETURNING id,repo`, uuid.NewString(), key, path, identity, repo, time.Now().UnixNano()).Scan(&p.ID, &p.Repo)
	if e != nil {
		return Project{}, errStorage
	}
	return p, nil
}

func (s *Store) Forget(id string) error {
	db, e := s.database()
	if e != nil {
		return e
	}
	defer db.Close()
	res, e := db.Exec("DELETE FROM projects WHERE id=?", id)
	if e != nil {
		return errStorage
	}
	n, e := res.RowsAffected()
	if e != nil {
		return errStorage
	}
	if n == 0 {
		return errMissing
	}
	return nil
}
