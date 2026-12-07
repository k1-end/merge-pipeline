package repocache

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/k1-end/merge-pipeline/internal/platform/database/dbsql"
)

const diffLimit = 32 << 20

var errGit = errors.New("Git repository cache operation failed.")

type cloneConfig interface {
	CloneConfig(context.Context, string, string) (string, [][2]string, error)
}

func (s *Service) refresh(ctx context.Context, project dbsql.GitProject, remote cloneConfig) error {
	url, config, err := remote.CloneConfig(ctx, project.CloneUrl, project.FullName)
	if err != nil {
		return err
	}
	return s.locked(ctx, project.ID, func(repo string) error {
		if isCache(ctx, repo, url) {
			_, err := git(ctx, 1024, config, "--git-dir="+repo, "fetch", "--prune", "--no-recurse-submodules", url, "+refs/heads/*:refs/heads/*")
			return err
		}
		scratch, err := os.MkdirTemp(s.root, ".clone-")
		if err != nil {
			return errGit
		}
		defer os.RemoveAll(scratch)
		candidate := filepath.Join(scratch, "repo")
		if _, err := git(ctx, 1024, config, "clone", "--bare", "--no-tags", "--", url, candidate); err != nil {
			return err
		}
		if !isCache(ctx, candidate, url) {
			return errGit
		}
		previous := filepath.Join(scratch, "old")
		if err := os.Rename(repo, previous); err != nil && !errors.Is(err, os.ErrNotExist) {
			return errGit
		}
		if err := os.Rename(candidate, repo); err != nil {
			_ = os.Rename(previous, repo)
			return errGit
		}
		return nil
	})
}

// Diff reads only the pinned commits from a bare cache, without a checkout.
func (s *Service) Diff(ctx context.Context, project dbsql.GitProject, revision dbsql.GitRevision) (string, error) {
	source, err := s.queries.GetGitSource(ctx, project.SourceID)
	if err != nil || !source.IsActive || !project.IsActive {
		return "", errors.New("The Git project or source is inactive or unavailable.")
	}
	remote, err := s.catalog.ClientForSource(source)
	if err != nil {
		return "", err
	}
	return s.pinnedDiff(ctx, project, revision, remote)
}

func (s *Service) pinnedDiff(ctx context.Context, project dbsql.GitProject, revision dbsql.GitRevision, remote cloneConfig) (string, error) {
	start := revision.BaseSha
	if revision.StartSha != "" {
		start = revision.StartSha
	}
	for _, sha := range []string{revision.BaseSha, start, revision.HeadSha} {
		if (len(sha) != 40 && len(sha) != 64) || strings.ToLower(sha) != sha {
			return "", errors.New("Review requires full pinned commit SHAs.")
		}
		if _, err := hex.DecodeString(sha); err != nil {
			return "", errors.New("Review requires full pinned commit SHAs.")
		}
	}
	url, config, err := remote.CloneConfig(ctx, project.CloneUrl, project.FullName)
	if err != nil {
		return "", err
	}
	var diff string
	err = s.locked(ctx, project.ID, func(repo string) error {
		if !isCache(ctx, repo, url) {
			return errors.New("Clone the repository cache for the configured origin before starting a review.")
		}
		arg := "--git-dir=" + repo
		for _, sha := range []string{start, revision.HeadSha} {
			if _, err := git(ctx, 1024, nil, arg, "cat-file", "-e", sha+"^{commit}"); err == nil {
				continue
			}
			if _, err := git(ctx, 1024, config, arg, "fetch", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", url, "+"+sha+":refs/merge-pipeline/commits/"+sha); err != nil {
				return err
			}
		}
		base, err := git(ctx, 1024, nil, arg, "merge-base", start, revision.HeadSha)
		if err != nil {
			return err
		}
		mergeBase := strings.TrimSpace(base)
		if revision.StartSha != "" && mergeBase != revision.BaseSha {
			return errors.New("Git merge base differs from the imported revision.")
		}
		diff, err = git(ctx, diffLimit, nil, arg, "diff", "--no-ext-diff", "--no-textconv", "--find-renames", "--unified=3", mergeBase, revision.HeadSha, "--")
		return err
	})
	return diff, err
}

func isCache(ctx context.Context, repo, origin string) bool {
	info, err := os.Lstat(repo)
	if err != nil || !info.IsDir() {
		return false
	}
	arg := "--git-dir=" + repo
	bare, err := git(ctx, 1024, nil, arg, "rev-parse", "--is-bare-repository")
	if err != nil || strings.TrimSpace(bare) != "true" {
		return false
	}
	configured, err := git(ctx, 4096, nil, arg, "remote", "get-url", "origin")
	return err == nil && strings.TrimSpace(configured) == origin
}

func (s *Service) locked(ctx context.Context, projectID int64, use func(string) error) error {
	if err := os.MkdirAll(s.root, 0700); err != nil {
		return errGit
	}
	info, err := os.Lstat(s.root)
	if err != nil || !info.IsDir() || info.Mode().Perm()&0077 != 0 {
		return errors.New("Repository cache directory must be private to the worker.")
	}
	repo := filepath.Join(s.root, fmt.Sprintf("project-%d.git", projectID))
	lock, err := os.OpenFile(repo+".lock", os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return errGit
	}
	defer lock.Close()
	retry := time.NewTicker(100 * time.Millisecond)
	defer retry.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if err == nil {
			return use(repo)
		}
		if !errors.Is(err, syscall.EWOULDBLOCK) && !errors.Is(err, syscall.EINTR) {
			return errGit
		}
		select {
		case <-retry.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func git(ctx context.Context, limit int, config [][2]string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	flags := []string{"-c", "core.hooksPath=/dev/null", "-c", "credential.helper=", "-c", "http.followRedirects=false", "-c", "http.sslVerify=true",
		"-c", "http.proxy=", "-c", "protocol.allow=never", "-c", "protocol.https.allow=always", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}
	cmd := exec.CommandContext(ctx, "git", append(flags, args...)...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "LC_ALL=C", "HOME=/nonexistent", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_COUNT=" + strconv.Itoa(len(config))}
	for i, option := range config {
		suffix := strconv.Itoa(i)
		cmd.Env = append(cmd.Env, "GIT_CONFIG_KEY_"+suffix+"="+option[0], "GIT_CONFIG_VALUE_"+suffix+"="+option[1])
	}
	for _, name := range []string{"SSL_CERT_FILE", "SSL_CERT_DIR"} {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	if cert, ok := os.LookupEnv("SSL_CERT_FILE"); ok && cert != "" {
		cmd.Env = append(cmd.Env, "GIT_SSL_CAINFO="+cert)
	}
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 3 * time.Second
	out := limitedOutput{limit: limit, cancel: cancel}
	cmd.Stdout = &out
	cmd.Stderr = io.Discard
	if err := cmd.Run(); err != nil {
		return "", errGit
	}
	return out.buffer.String(), nil
}

type limitedOutput struct {
	buffer bytes.Buffer
	limit  int
	cancel context.CancelFunc
}

func (out *limitedOutput) Write(data []byte) (int, error) {
	if len(data) > out.limit-out.buffer.Len() {
		out.cancel()
		return 0, errGit
	}
	return out.buffer.Write(data)
}
