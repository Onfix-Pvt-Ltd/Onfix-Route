package gateway

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"llmr.local/internal/codingtools"
	"llmr.local/internal/discussion"
)

// Group chat has no route selector, model key or project handle. Only the
// installed tools can speak. Room IDs and revisions are issued by this server.
type groupDesk struct {
	sessions map[string]*groupSession
	check    func(context.Context) (codingtools.PairStatus, error)
	reply    func(context.Context, string, string, func() bool) (string, error)
	probes   chan struct{}
}

func (d *groupDesk) init() {
	d.sessions = make(map[string]*groupSession)
	d.check = codingtools.CheckGroup
	d.reply = codingtools.GroupReply
	d.probes = make(chan struct{}, 2)
}

const maxRooms = 10
const maxRoomMessages = 60

type groupSettings struct {
	Name       string `json:"name"`
	Mode       string `json:"mode"`
	Lead       string `json:"lead"`
	CodexRole  string `json:"codex_role"`
	ClaudeRole string `json:"claude_role"`
}
type groupRef struct {
	ID      string `json:"id"`
	Version int    `json:"version"`
}
type groupRoom struct {
	groupSettings
	groupRef
	Messages []discussion.Message `json:"messages"`
	Running  bool                 `json:"running"`
	Notice   string               `json:"notice,omitempty"`
}
type groupSession struct {
	rooms  []*groupRoom
	stop   context.CancelFunc
	expiry *time.Timer
}

func (s *groupSession) find(ref groupRef) *groupRoom {
	for _, r := range s.rooms {
		if r.groupRef == ref {
			return r
		}
	}
	return nil
}

func (r *groupRoom) snapshot() groupRoom {
	out := *r
	out.Messages = slices.Clone(r.Messages)
	return out
}

// Room state is protected by sessionsMu together with the cookie session.
// No CLI command or response write happens with the lock held.
func (g *Gateway) dropGroupsLocked(owner string) {
	if s := g.groups.sessions[owner]; s != nil {
		delete(g.groups.sessions, owner)
		s.expiry.Stop()
		if s.stop != nil {
			s.stop()
		}
	}
}

func (g *Gateway) newGroupSessionLocked(owner string) *groupSession {
	s := &groupSession{}
	g.groups.sessions[owner] = s
	s.expiry = time.AfterFunc(time.Until(g.sessions[owner]), func() {
		g.sessionsMu.Lock()
		defer g.sessionsMu.Unlock()
		if g.groups.sessions[owner] == s {
			g.dropGroupsLocked(owner)
		}
	})
	return s
}

func (x *groupSettings) validate() error {
	x.Name = strings.TrimSpace(x.Name)
	x.CodexRole = strings.TrimSpace(x.CodexRole)
	x.ClaudeRole = strings.TrimSpace(x.ClaudeRole)
	if x.Name == "" {
		return errors.New("Name this group to continue.")
	}
	for _, s := range []string{x.Name, x.CodexRole, x.ClaudeRole} {
		if s != "" && (!discussion.SafeReply(s) || utf8.RuneCountInString(s) > 60 || strings.ContainsFunc(s, unicode.IsControl)) {
			return errors.New("Use one line of up to 60 characters for each name or role. Leave out credentials.")
		}
	}
	_, err := discussion.Plan(x.Mode, x.Lead, "Check")
	return err
}

func (g *Gateway) groupHandlers() {
	for _, path := range []string{"GET /admin/groups", "GET /admin/groups/status", "POST /admin/groups/{action}"} {
		g.mux.HandleFunc(path, g.groupRequest)
	}
}

func (g *Gateway) groupRequest(w http.ResponseWriter, r *http.Request) {
	c, err := r.Cookie(g.cookieName())
	if err != nil || !g.sessionActive(c.Value) || (r.Method == http.MethodPost && r.Header.Get("Origin") != g.base) {
		problem(w, 403, "dashboard_required", "Open Group chat in your signed-in LLMR dashboard.")
		return
	}
	owner := c.Value
	if r.Method == http.MethodGet {
		if r.URL.Path == "/admin/groups/status" {
			g.groupStatus(w, r)
			return
		}
		rooms := []groupRoom{}
		g.sessionsMu.Lock()
		if s := g.groups.sessions[owner]; s != nil {
			for _, room := range s.rooms {
				rooms = append(rooms, room.snapshot())
			}
		}
		g.sessionsMu.Unlock()
		respond(w, object{"rooms": rooms})
		return
	}
	action := r.PathValue("action")
	var input struct {
		groupSettings
		groupRef
	}
	switch action {
	case "send":
		g.groupSend(w, r, owner)
		return
	case "create":
		if !projectFields(w, r, &input.groupSettings) {
			return
		}
	case "edit":
		if !projectFields(w, r, &input) {
			return
		}
	case "delete", "stop":
		if !projectFields(w, r, &input.groupRef) {
			return
		}
	default:
		problem(w, 404, "group_action", "Unknown group action.")
		return
	}
	if action == "create" || action == "edit" {
		if err := input.validate(); err != nil {
			problem(w, 400, "group_settings", err.Error())
			return
		}
	}
	result, err := g.updateGroup(owner, action, input.groupSettings, input.groupRef)
	if errors.Is(err, errGroupName) {
		problem(w, 400, "group_settings", err.Error())
		return
	}
	if err != nil {
		problem(w, 409, "group_conflict", err.Error())
		return
	}
	respond(w, result)
}

func (g *Gateway) groupStatus(w http.ResponseWriter, r *http.Request) {
	select {
	case g.groups.probes <- struct{}{}:
		defer func() { <-g.groups.probes }()
	default:
		problem(w, 429, "group_busy", "A sign-in check is running. Refresh in a moment.")
		return
	}
	status, err := g.groups.check(r.Context())
	if err != nil {
		problem(w, 409, "group_check", "Couldn’t check the installed tools. Check your sign-ins in Projects and refresh.")
		return
	}
	if !status.CanLaunch {
		status.Ready = false
		status.Reason = "Subscription group chat requires the Windows desktop gateway."
	}
	g.store.mu.RLock()
	local := g.store.cfg.LocalOnly
	g.store.mu.RUnlock()
	respond(w, object{"tools": status.Tools, "ready": status.Ready, "can_launch": status.CanLaunch, "reason": status.Reason, "local_only": local})
}

var errGroupChanged = errors.New("This group changed or is no longer available. Refresh the conversation before trying again.")
var errGroupName = errors.New("That group name is already in use. Choose another name.")

func (g *Gateway) updateGroup(owner, action string, cfg groupSettings, ref groupRef) (any, error) {
	g.sessionsMu.Lock()
	defer g.sessionsMu.Unlock()
	if !time.Now().Before(g.sessions[owner]) {
		return nil, errGroupChanged
	}
	s := g.groups.sessions[owner]
	if s == nil {
		if action != "create" {
			return nil, errGroupChanged
		}
		s = g.newGroupSessionLocked(owner)
	}
	if action == "create" || action == "edit" {
		for _, r := range s.rooms {
			if r.ID != ref.ID && strings.EqualFold(r.Name, cfg.Name) {
				return nil, errGroupName
			}
		}
	}
	if action == "create" {
		if len(s.rooms) >= maxRooms {
			return nil, errors.New("You can keep 10 groups in this session. Delete one to create another.")
		}
		room := &groupRoom{groupSettings: cfg, groupRef: groupRef{ID: token("room_"), Version: 1}, Messages: []discussion.Message{}}
		s.rooms = append([]*groupRoom{room}, s.rooms...)
		return room.snapshot(), nil
	}
	room := s.find(ref)
	if room == nil {
		return nil, errGroupChanged
	}
	if action == "stop" {
		if !room.Running || s.stop == nil {
			return nil, errGroupChanged
		}
		s.stop()
		return object{"ok": true}, nil
	}
	if room.Running {
		return nil, errors.New("Stop the discussion before changing this group.")
	}
	if action == "delete" {
		i := slices.Index(s.rooms, room)
		s.rooms = slices.Delete(s.rooms, i, i+1)
		return object{"ok": true}, nil
	}
	room.groupSettings = cfg
	room.Version++
	return room.snapshot(), nil
}
