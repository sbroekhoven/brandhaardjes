package publish

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func run(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.nl"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v: %s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func write(t *testing.T, path, data string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(data), 0o644); err != nil {
		t.Fatal(err)
	}
}

// setup makes a remote with one commit on main and two clones of it: the collector's and a person's
func setup(t *testing.T) (remote, server, person string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	// Like the server: no git identity of its own, so Git must bring one
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", home)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	root := t.TempDir()
	remote, server, person = filepath.Join(root, "remote.git"), filepath.Join(root, "server"), filepath.Join(root, "person")
	run(t, root, "init", "--quiet", "--bare", "--initial-branch=main", remote)
	run(t, root, "clone", "--quiet", remote, person)
	write(t, filepath.Join(person, "hugo.toml"), "title = 'x'\n")
	run(t, person, "add", ".")
	run(t, person, "commit", "--quiet", "-m", "site")
	run(t, person, "push", "--quiet", "origin", "HEAD:main")
	run(t, root, "clone", "--quiet", remote, server)
	return remote, server, person
}

func TestPushRebasesOnConcurrentPush(t *testing.T) {
	remote, server, person := setup(t)
	ctx := context.Background()
	g := &Git{Dir: server, Remote: "origin", Branch: "main", Author: "brandhaardjes <noreply@example.nl>",
		Paths: []string{"content/events", "static/data/events.json"}}
	if err := g.Check(ctx); err != nil {
		t.Fatal(err)
	}
	if err := g.Pull(ctx); err != nil {
		t.Fatal(err)
	}

	// Someone pushes a layout change while the collector is exporting
	write(t, filepath.Join(person, "layouts", "home.html"), "home\n")
	run(t, person, "add", ".")
	run(t, person, "commit", "--quiet", "-m", "layout")
	run(t, person, "push", "--quiet", "origin", "HEAD:main")

	write(t, filepath.Join(server, "content", "events", "a.md"), "a\n")
	write(t, filepath.Join(server, "static", "data", "events.json"), "{}\n")
	write(t, filepath.Join(server, "stray.txt"), "not exported\n") // outside Paths: must not be committed
	pushed, err := g.Push(ctx, "Update: 1 events", time.Date(2026, 11, 29, 12, 0, 0, 0, time.UTC))
	if err != nil || !pushed {
		t.Fatalf("Push: %v, %v", pushed, err)
	}

	files := run(t, remote, "ls-tree", "-r", "--name-only", "main")
	for _, want := range []string{"content/events/a.md", "static/data/events.json", "layouts/home.html", "hugo.toml"} {
		if !strings.Contains(files, want) {
			t.Errorf("remote main misses %s:\n%s", want, files)
		}
	}
	if strings.Contains(files, "stray.txt") {
		t.Error("a file outside Paths was committed")
	}
	if log := run(t, remote, "log", "--format=%s", "main"); log != "Update: 1 events\nlayout\nsite" {
		t.Errorf("history is not linear:\n%s", log)
	}

	// Nothing changed: nothing to commit
	if pushed, err := g.Push(ctx, "Update", time.Now()); err != nil || pushed {
		t.Errorf("second Push: %v, %v", pushed, err)
	}
}

func TestPullReplaysUnpushedCommit(t *testing.T) {
	remote, server, person := setup(t)
	ctx := context.Background()
	g := &Git{Dir: server, Remote: "origin", Branch: "main", Author: "brandhaardjes <noreply@example.nl>",
		Paths: []string{"content/events"}}

	// A commit from an earlier run whose push failed, and a push by someone else in the meantime
	write(t, filepath.Join(server, "content", "events", "a.md"), "a\n")
	run(t, server, "add", ".")
	run(t, server, "commit", "--quiet", "-m", "unpushed")
	write(t, filepath.Join(person, "content", "over.md"), "over\n")
	run(t, person, "add", ".")
	run(t, person, "commit", "--quiet", "-m", "page")
	run(t, person, "push", "--quiet", "origin", "HEAD:main")

	if err := g.Pull(ctx); err != nil {
		t.Fatal(err)
	}
	if log := run(t, server, "log", "--format=%s"); log != "unpushed\npage\nsite" {
		t.Errorf("after Pull:\n%s", log)
	}
	run(t, server, "push", "--quiet", "origin", "HEAD:main")
	if got := run(t, remote, "rev-parse", "main"); got != run(t, server, "rev-parse", "HEAD") {
		t.Error("remote is not at the server's HEAD")
	}
}

func TestPullAbortsConflictingRebase(t *testing.T) {
	_, server, person := setup(t)
	ctx := context.Background()
	g := &Git{Dir: server, Remote: "origin", Branch: "main", Author: "brandhaardjes <noreply@example.nl>", Paths: []string{"content/events"}}

	// Both sides change the same file
	write(t, filepath.Join(server, "hugo.toml"), "title = 'server'\n")
	run(t, server, "commit", "--quiet", "-am", "server")
	write(t, filepath.Join(person, "hugo.toml"), "title = 'person'\n")
	run(t, person, "commit", "--quiet", "-am", "person")
	run(t, person, "push", "--quiet", "origin", "HEAD:main")

	if err := g.Pull(ctx); err == nil {
		t.Fatal("Pull with a conflict did not fail")
	}
	if _, err := g.git(ctx, "rev-parse", "--verify", "--quiet", "REBASE_HEAD"); err == nil {
		t.Error("the rebase was left halfway")
	}
	if err := g.Check(ctx); err != nil {
		t.Errorf("working copy is not back on main: %v", err)
	}
}
