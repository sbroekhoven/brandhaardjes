// Package publish commits the export to the site repository and pushes it, so the site is rebuilt
package publish

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strings"
	"time"
)

// Git publishes a working copy of the site repository. The branch is shared with people who edit the
// site, so a pull rebases the collector's own commits and only the exported paths are committed.
type Git struct {
	Dir    string
	Remote string
	Branch string
	Author string   // "Name <email>"
	Paths  []string // what Push commits, relative to Dir; empty means everything
}

func (g *Git) git(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", g.Dir}, args...)...)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	err := cmd.Run()
	if err != nil {
		return out.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(out.String()))
	}
	return out.String(), nil
}

// Check verifies that Dir is a git working copy on Branch
func (g *Git) Check(ctx context.Context) error {
	out, err := g.git(ctx, "symbolic-ref", "--short", "HEAD") // also works on a branch without commits
	if err != nil {
		return err
	}
	if b := strings.TrimSpace(out); b != g.Branch {
		return fmt.Errorf("%s has branch %q checked out, expected %q", g.Dir, b, g.Branch)
	}
	return nil
}

// Pull brings the working copy up to date. Commits that were not pushed yet, for example because
// someone pushed to the branch in the meantime, are replayed on top. When that fails, the rebase is
// undone, so the working copy is never left halfway.
func (g *Git) Pull(ctx context.Context) error {
	// A rebase writes commits, so it needs the identity too (also for the autostash)
	_, err := g.git(ctx, append(g.identity(), "pull", "--rebase", "--autostash", "--quiet", g.Remote, g.Branch)...)
	if err != nil {
		if _, rerr := g.git(ctx, "rev-parse", "--verify", "--quiet", "REBASE_HEAD"); rerr == nil {
			_, _ = g.git(ctx, "rebase", "--abort") // the pull error is what gets reported
		}
	}
	return err
}

// Push commits the changes in Paths, if any, and pushes them; it returns false when there was nothing
// to commit. A push that is rejected because the branch moved on is retried once after a Pull.
func (g *Git) Push(ctx context.Context, message string, now time.Time) (bool, error) {
	add := []string{"add", "--all", "--"}
	if len(g.Paths) == 0 {
		add = append(add, ".")
	} else {
		add = append(add, g.Paths...)
	}
	if _, err := g.git(ctx, add...); err != nil {
		return false, err
	}
	if _, err := g.git(ctx, "diff", "--cached", "--quiet"); err == nil {
		return false, nil
	}
	args := append(g.identity(), "commit", "--quiet", "-m", message, "--date", now.Format(time.RFC3339))
	if _, err := g.git(ctx, args...); err != nil {
		return false, err
	}
	if _, err := g.git(ctx, "push", "--quiet", g.Remote, "HEAD:"+g.Branch); err == nil {
		return true, nil
	}
	if err := g.Pull(ctx); err != nil {
		return true, err
	}
	if _, err := g.git(ctx, "push", "--quiet", g.Remote, "HEAD:"+g.Branch); err != nil {
		return true, err
	}
	return true, nil
}

// identity makes Author also the committer, so the server needs no git identity of its own
func (g *Git) identity() []string {
	if name, email, ok := splitAuthor(g.Author); ok {
		return []string{"-c", "user.name=" + name, "-c", "user.email=" + email}
	}
	return nil
}

// splitAuthor splits "Name <email>"
func splitAuthor(s string) (name, email string, ok bool) {
	i, j := strings.Index(s, "<"), strings.LastIndex(s, ">")
	if i < 1 || j < i {
		return "", "", false
	}
	return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+1 : j]), true
}

// GitHubAPI is the GitHub REST API base address
var GitHubAPI = "https://api.github.com"

// Dispatch starts a workflow_dispatch run of workflow on ref in repo
func Dispatch(ctx context.Context, client *http.Client, repo, workflow, ref, token string) error {
	body, _ := json.Marshal(map[string]string{"ref": ref})
	url := fmt.Sprintf("%s/repos/%s/actions/workflows/%s/dispatches", GitHubAPI, repo, workflow)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		msg, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		return fmt.Errorf("workflow dispatch: %s: %s", resp.Status, strings.TrimSpace(string(msg)))
	}
	return nil
}
