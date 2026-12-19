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

	"llmr.local/internal/githubpr"
	"llmr.local/internal/projects"
)

// No authentication material or user-supplied command is stored in a review.
type gitPlan struct {
	operation    projects.GitOperation
	origin, head string
	pull         githubpr.Pull
}
type gitPreview struct {
	ID, Version, Action, Branch, Message, Author, Email, Origin, Base, Title, Body string
	Draft                                                                          bool
}

var errGitChanged = errors.New("This repository changed. Refresh Source Control and review the current files before continuing.")

func gitText(s string, multi bool) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return reviewControl(r) || unicode.IsControl(r) && !(multi && (r == '\n' || r == '\t'))
	})
}

func planGit(in gitPreview, st projects.GitStatus) (*gitPlan, object, error) {
	if in.Version == "" || in.Version != st.Version {
		return nil, nil, errGitChanged
	}
	if st.Partial {
		return nil, nil, errors.New("This change list is incomplete. Narrow it down in Git and refresh.")
	}
	if st.Initialized == (in.Action == "init") {
		return nil, nil, errors.New("The repository state changed. Refresh Source Control.")
	}
	if !gitText(st.Branch, false) {
		return nil, nil, errors.New("Use a branch name without invisible characters.")
	}
	plan := &gitPlan{operation: projects.GitOperation{Action: in.Action, Version: in.Version}, origin: st.Origin, head: st.Head}
	op := &plan.operation
	var title, detail string
	items := []string{}
	switch in.Action {
	case "init", "branch", "switch":
		op.Branch = strings.TrimSpace(in.Branch)
		if in.Action == "init" && op.Branch == "" {
			op.Branch = "main"
		}
		if !githubpr.ValidBranch(op.Branch) {
			return nil, nil, errors.New("Choose a valid Git branch name.")
		}
		if in.Action == "init" {
			title = "Initialize repository"
			detail = "Create a local Git repository on " + op.Branch + ". Files stay unstaged."
		} else {
			if st.Head == "" {
				return nil, nil, errors.New("Make your first commit before creating another branch.")
			}
			if in.Action == "switch" && len(st.Files) > 0 {
				return nil, nil, errors.New("Commit or set aside existing changes before switching branches.")
			}
			exists := slices.Contains(st.Branches, op.Branch)
			if in.Action == "branch" {
				if exists {
					return nil, nil, errors.New("That branch already exists. Switch to it instead.")
				}
				title = "Create and switch branch"
				detail = "Start " + op.Branch + " at the current commit."
				if len(st.Files) > 0 {
					detail += " Your staged and unstaged changes will stay with you on the new branch."
				}
			} else {
				if !exists || op.Branch == st.Branch {
					return nil, nil, errors.New("Choose a different local branch.")
				}
				title = "Switch branch"
				detail = "Update the working files to match " + op.Branch + "."
			}
			items = append(items, "From "+st.Branch+" · "+st.Head, "To "+op.Branch)
		}
	case "commit":
		if st.Branch == "" {
			return nil, nil, errors.New("Switch to a local branch to commit.")
		}
		op.Message = strings.TrimSpace(in.Message)
		op.Author, op.Email = strings.TrimSpace(in.Author), strings.TrimSpace(in.Email)
		if op.Author == "" {
			op.Author = st.Author
		}
		if op.Email == "" {
			op.Email = st.Email
		}
		if op.Message == "" || !gitText(op.Message, true) || len(op.Message) > 8192 || utf8.RuneCountInString(op.Message) > 4000 {
			return nil, nil, errors.New("Enter a commit message of up to 4,000 characters without invisible controls.")
		}
		if op.Author == "" || !strings.Contains(op.Email, "@") || strings.ContainsAny(op.Author+op.Email, "<>") || !gitText(op.Author+op.Email, false) || len(op.Author) > 200 || len(op.Email) > 254 {
			return nil, nil, errors.New("Enter a Git author name and email for this commit.")
		}
		for _, f := range st.Files {
			if f.Staged {
				if f.Blocked != "" || f.Kind == "conflict" || !gitText(f.Path, false) {
					return nil, nil, errors.New("Some staged files require review in Git. Resolve them before committing here.")
				}
				items = append(items, f.Kind+"   "+f.Path)
			}
		}
		if len(items) == 0 {
			return nil, nil, errors.New("Stage a file to commit first.")
		}
		title = "Commit to " + st.Branch
		detail = op.Message
		items = append([]string{op.Author + " <" + op.Email + ">"}, items...)
	case "origin":
		if st.HasOrigin {
			return nil, nil, errors.New("This repository already has an origin. Check its URL in Git.")
		}
		canonical, err := projects.NormalizeGitHubRemote(strings.TrimSpace(in.Origin))
		if err != nil {
			return nil, nil, err
		}
		op.Origin = canonical
		title = "Connect GitHub origin"
		detail = "Save this URL in the local Git configuration. Code stays on this computer until you push."
		items = append(items, canonical)
	case "push", "pr":
		if st.Head == "" || st.Origin == "" || !githubpr.ValidBranch(st.Branch) {
			return nil, nil, errors.New("Use a named branch with a commit and a GitHub HTTPS origin.")
		}
		items = append(items, st.Origin, "Branch · "+st.Branch, "Commit · "+st.Head)
		if in.Action == "push" {
			title = "Push to GitHub"
			detail = "Publish committed history to " + st.Branch + " on origin and set the upstream. This can trigger GitHub Actions."
			if len(st.Files) > 0 {
				items = append(items, "Uncommitted changes stay local.")
			}
		} else {
			plan.pull = githubpr.Pull{Head: st.Branch, Base: strings.TrimSpace(in.Base), Title: strings.TrimSpace(in.Title), Body: in.Body, Draft: in.Draft}
			if err := plan.pull.Validate(st.Origin, st.Head); err != nil {
				return nil, nil, err
			}
			title = "Create pull request"
			if in.Draft {
				title = "Create draft pull request"
			}
			detail = plan.pull.Title
			items = append(items, "Into · "+plan.pull.Base)
			if in.Body != "" {
				items = append(items, in.Body)
			}
		}
	default:
		return nil, nil, errors.New("Choose a supported source control action.")
	}
	return plan, object{"title": title, "detail": detail, "items": items}, nil
}

func gitProblem(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, projects.ErrRevision), errors.Is(err, errGitChanged):
		problem(w, 409, "git_stale", errGitChanged.Error())
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		problem(w, 408, "git_timeout", "Git stopped responding. Check your branch and refresh before retrying.")
	default:
		problem(w, 409, "source_control", err.Error())
	}
}

func (g *Gateway) gitRequest(w http.ResponseWriter, r *http.Request, owner, op string) {
	store := g.projects.folders
	ctx, cancel := context.WithTimeout(r.Context(), 90*time.Second)
	defer cancel()
	switch op {
	case "git-status":
		var in struct{ ID string }
		if !projectFields(w, r, &in) {
			return
		}
		st, err := store.GitStatus(ctx, in.ID)
		if err != nil {
			gitProblem(w, err)
			return
		}
		respond(w, st)
	case "git-diff":
		var in struct {
			ID, Version, Path string
			Staged            bool
		}
		if !projectFields(w, r, &in) {
			return
		}
		if in.Version == "" {
			gitProblem(w, errGitChanged)
			return
		}
		before, after, err := store.GitDiff(ctx, in.ID, in.Path, in.Staged, in.Version)
		if err != nil {
			gitProblem(w, err)
			return
		}
		diff, err := reviewDiff(before, after)
		if err != nil {
			gitProblem(w, err)
			return
		}
		respond(w, diff)
	case "git-index":
		var in struct{ ID, Version, Action, Path string }
		if !projectFields(w, r, &in) {
			return
		}
		if in.Action != "stage" && in.Action != "unstage" {
			problem(w, 400, "git_action", "Choose Stage or Unstage.")
			return
		}
		g.studio.mu.Lock()
		err := g.studio.reserveLocked(owner, in.ID, cancel)
		g.studio.mu.Unlock()
		if err != nil {
			studioFail(w, err)
			return
		}
		defer g.studio.release(in.ID)
		if !g.sessionActive(owner) {
			studioFail(w, errReview)
			return
		}
		err = store.GitApply(ctx, in.ID, projects.GitOperation{Action: in.Action, Path: in.Path, Version: in.Version})
		if err != nil {
			gitProblem(w, err)
			return
		}
		message := "File staged."
		if in.Action == "unstage" {
			message = "File unstaged."
		}
		respond(w, object{"message": message})
	case "git-preview":
		var in gitPreview
		if !projectFields(w, r, &in) {
			return
		}
		st, err := store.GitStatus(ctx, in.ID)
		if err != nil {
			gitProblem(w, err)
			return
		}
		plan, preview, err := planGit(in, st)
		if err != nil {
			gitProblem(w, err)
			return
		}
		g.sendReview(w, &studioReview{owner: owner, project: in.ID, action: "git-apply", git: plan}, preview)
	case "git-apply":
		var in struct {
			ID, Token   string
			GitHubToken string `json:"github_token"`
		}
		if !projectFields(w, r, &in) {
			return
		}
		job, stop := context.WithTimeout(r.Context(), 5*time.Minute)
		defer stop()
		review, err := g.studio.take(owner, in.ID, op, in.Token, stop)
		if err != nil {
			studioFail(w, err)
			return
		}
		defer g.studio.release(in.ID)
		if review.git == nil || !g.sessionActive(owner) {
			studioFail(w, errReview)
			return
		}
		plan := review.git
		action := plan.operation.Action
		if action == "pr" {
			st, err := store.GitStatus(job, in.ID)
			if err != nil {
				gitProblem(w, err)
				return
			}
			if st.Version != plan.operation.Version || st.Branch != plan.pull.Head || st.Origin != plan.origin || st.Head != plan.head {
				gitProblem(w, errGitChanged)
				return
			}
			credential := strings.TrimSpace(in.GitHubToken)
			if credential == "" {
				credential, err = projects.GitHubCredential(job)
				if err != nil {
					gitProblem(w, err)
					return
				}
			}
			link, err := g.github.Create(job, plan.origin, plan.head, plan.pull, credential)
			if err != nil && link == "" {
				gitProblem(w, err)
				return
			}
			message := "Pull request created."
			if err != nil {
				message = err.Error()
			}
			respond(w, object{"message": message, "url": link})
			return
		}
		if in.GitHubToken != "" {
			problem(w, 400, "git_action", "A token is accepted only for a pull request.")
			return
		}
		if err = store.GitApply(job, in.ID, plan.operation); err != nil {
			gitProblem(w, err)
			return
		}
		message := map[string]string{"init": "Repository initialized.", "switch": "Branch switched.", "branch": "Branch created and checked out.", "commit": "Staged changes committed.", "origin": "GitHub origin connected.", "push": "Branch pushed to GitHub."}[action]
		respond(w, object{"message": message})
	}
}
