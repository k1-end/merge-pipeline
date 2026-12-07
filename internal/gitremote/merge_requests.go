package gitremote

import (
	"context"
	"encoding/hex"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// Refs identifies the immutable comparison behind a diff. GitHub does not
// expose a separate start SHA; GitLab requires all three for position anchors.
type Refs struct {
	Base  string `json:"base_sha"`
	Start string `json:"start_sha"`
	Head  string `json:"head_sha"`
}

type MergeRequest struct {
	ID, IID                            int64
	Title, Description, State          string
	Author, SourceBranch, TargetBranch string
	WebURL                             string
	OpenedAt, UpdatedAt                time.Time
	ClosedAt, MergedAt                 *time.Time
}

type Change struct {
	Path, OldPath, Kind, Diff string
}

type Snapshot struct {
	Request MergeRequest
	Refs    Refs
	Changes []Change
}

type githubBranch struct {
	SHA  string `json:"sha"`
	Ref  string `json:"ref"`
	Repo struct {
		ID int64 `json:"id"`
	} `json:"repo"`
}

type githubPull struct {
	ID      int64      `json:"id"`
	Number  int64      `json:"number"`
	Title   string     `json:"title"`
	Body    string     `json:"body"`
	State   string     `json:"state"`
	Draft   bool       `json:"draft"`
	Created time.Time  `json:"created_at"`
	Updated time.Time  `json:"updated_at"`
	Closed  *time.Time `json:"closed_at"`
	Merged  *time.Time `json:"merged_at"`
	URL     string     `json:"html_url"`
	User    struct {
		Login string `json:"login"`
	} `json:"user"`
	Head      githubBranch `json:"head"`
	Base      githubBranch `json:"base"`
	FileCount *int         `json:"changed_files"`
}

type gitlabMergeRequest struct {
	ID              int64      `json:"id"`
	IID             int64      `json:"iid"`
	ProjectID       int64      `json:"project_id"`
	TargetProjectID int64      `json:"target_project_id"`
	Title           string     `json:"title"`
	Description     string     `json:"description"`
	State           string     `json:"state"`
	Draft           bool       `json:"draft"`
	WorkInProgress  bool       `json:"work_in_progress"`
	SourceBranch    string     `json:"source_branch"`
	TargetBranch    string     `json:"target_branch"`
	SHA             string     `json:"sha"`
	Created         time.Time  `json:"created_at"`
	Updated         time.Time  `json:"updated_at"`
	Closed          *time.Time `json:"closed_at"`
	Merged          *time.Time `json:"merged_at"`
	URL             string     `json:"web_url"`
	Refs            Refs       `json:"diff_refs"`
	Author          struct {
		Username string `json:"username"`
	} `json:"author"`
}

func (c *Client) MergeRequestSnapshot(ctx context.Context, projectID int64, fullName string, iid int64) (Snapshot, error) {
	if projectID <= 0 || iid <= 0 {
		return Snapshot{}, &Failure{Message: "Invalid merge request identity."}
	}
	if c.kind == "gitlab" {
		return c.gitlabSnapshot(ctx, projectID, iid)
	}
	return c.githubSnapshot(ctx, projectID, fullName, iid)
}

func (c *Client) githubSnapshot(ctx context.Context, projectID int64, fullName string, iid int64) (Snapshot, error) {
	repo, err := githubRepository(fullName)
	if err != nil {
		return Snapshot{}, err
	}
	path := repo + "/pulls/" + strconv.FormatInt(iid, 10)
	var before githubPull
	if err := c.get(ctx, path, nil, &before); err != nil {
		return Snapshot{}, err
	}
	if before.Base.Repo.ID != projectID || before.Number != iid || before.ID <= 0 {
		return Snapshot{}, &Failure{Message: "GitHub returned a pull request for a different repository or number."}
	}
	refs := Refs{Base: before.Base.SHA, Head: before.Head.SHA}
	if !validSHA(refs.Base) || !validSHA(refs.Head) || before.FileCount == nil {
		return Snapshot{}, unstableDiff()
	}
	if *before.FileCount < 0 || *before.FileCount > 3000 {
		return Snapshot{}, &Failure{Message: "GitHub pull request exceeds the available file list."}
	}
	var changes []Change
	var totalBytes int
	for file, err := range pages[struct {
		Name     string `json:"filename"`
		Previous string `json:"previous_filename"`
		Status   string `json:"status"`
		Patch    string `json:"patch"`
		Adds     *int   `json:"additions"`
		Deletes  *int   `json:"deletions"`
	}](ctx, c, path+"/files", nil) {
		if err != nil {
			return Snapshot{}, err
		}
		if !matchesPatchCounts(file.Patch, file.Adds, file.Deletes) {
			return Snapshot{}, &Failure{Message: "GitHub omitted content from a changed file."}
		}
		kind := "modified"
		switch file.Status {
		case "added":
			kind = "added"
		case "removed":
			kind = "deleted"
		case "renamed":
			kind = "renamed"
		}
		changes = append(changes, change(file.Name, file.Previous, kind, file.Patch))
		totalBytes += len(file.Name) + len(file.Previous) + len(file.Patch)
		if len(changes) > *before.FileCount {
			return Snapshot{}, unstableDiff()
		}
		if totalBytes > 32<<20 {
			return Snapshot{}, &Failure{Message: "GitHub returned an oversized diff."}
		}
	}
	var after githubPull
	if err := c.get(ctx, path, nil, &after); err != nil {
		return Snapshot{}, err
	}
	if after.ID != before.ID || after.Number != iid || after.Base.Repo.ID != projectID ||
		after.Base.SHA != refs.Base || after.Head.SHA != refs.Head ||
		!after.Updated.Equal(before.Updated) ||
		after.FileCount == nil || len(changes) != *before.FileCount || len(changes) != *after.FileCount {
		return Snapshot{}, unstableDiff()
	}
	state := after.State
	if state == "open" {
		state = "opened"
	}
	mr := MergeRequest{
		ID: after.ID, IID: after.Number, Title: after.Title, Description: after.Body,
		State: state, Author: after.User.Login, SourceBranch: after.Head.Ref, TargetBranch: after.Base.Ref,
		WebURL: after.URL, OpenedAt: after.Created, UpdatedAt: after.Updated, ClosedAt: after.Closed, MergedAt: after.Merged,
	}
	return normalizeSnapshot(mr, after.Draft, refs, changes)
}

func (c *Client) gitlabSnapshot(ctx context.Context, projectID, iid int64) (Snapshot, error) {
	path := "projects/" + strconv.FormatInt(projectID, 10) + "/merge_requests/" + strconv.FormatInt(iid, 10)
	var before gitlabMergeRequest
	if err := c.get(ctx, path, nil, &before); err != nil {
		return Snapshot{}, err
	}
	if !before.matches(projectID, iid) {
		return Snapshot{}, &Failure{Message: "GitLab returned a merge request for a different project or number."}
	}
	refs := before.Refs
	if !validSHA(refs.Base) || !validSHA(refs.Start) || !validSHA(refs.Head) || (before.SHA != "" && before.SHA != refs.Head) {
		return Snapshot{}, unstableDiff()
	}
	var diff struct {
		Refs     Refs `json:"diff_refs"`
		Overflow bool `json:"overflow"`
		Changes  []struct {
			Path      string `json:"new_path"`
			OldPath   string `json:"old_path"`
			Diff      string `json:"diff"`
			Added     bool   `json:"new_file"`
			Deleted   bool   `json:"deleted_file"`
			Renamed   bool   `json:"renamed_file"`
			Collapsed bool   `json:"collapsed"`
			TooLarge  bool   `json:"too_large"`
		} `json:"changes"`
	}
	if err := c.get(ctx, path+"/changes", url.Values{"access_raw_diffs": {"true"}}, &diff); err != nil {
		return Snapshot{}, err
	}
	if diff.Overflow || diff.Changes == nil || diff.Refs != refs {
		return Snapshot{}, unstableDiff()
	}
	var after gitlabMergeRequest
	if err := c.get(ctx, path, nil, &after); err != nil {
		return Snapshot{}, err
	}
	if !after.matches(projectID, iid) || after.ID != before.ID || after.Refs != refs ||
		(after.SHA != "" && after.SHA != refs.Head) || !after.Updated.Equal(before.Updated) {
		return Snapshot{}, unstableDiff()
	}
	changes := make([]Change, 0, len(diff.Changes))
	for _, file := range diff.Changes {
		if file.Collapsed || file.TooLarge {
			return Snapshot{}, &Failure{Message: "GitLab omitted content from a changed file."}
		}
		kind := "modified"
		switch {
		case file.Deleted:
			kind = "deleted"
		case file.Renamed:
			kind = "renamed"
		case file.Added:
			kind = "added"
		}
		changes = append(changes, change(file.Path, file.OldPath, kind, file.Diff))
	}
	mr := MergeRequest{
		ID: after.ID, IID: after.IID, Title: after.Title, Description: after.Description,
		State: after.State, Author: after.Author.Username, SourceBranch: after.SourceBranch, TargetBranch: after.TargetBranch,
		WebURL: after.URL, OpenedAt: after.Created, UpdatedAt: after.Updated, ClosedAt: after.Closed, MergedAt: after.Merged,
	}
	return normalizeSnapshot(mr, after.Draft || after.WorkInProgress, refs, changes)
}

func (m gitlabMergeRequest) matches(projectID, iid int64) bool {
	return m.ID > 0 && m.IID == iid && (m.TargetProjectID == projectID || (m.TargetProjectID == 0 && m.ProjectID == projectID))
}

func validRepositoryPart(part string) bool {
	return part != "" && part != "." && part != ".." && !strings.ContainsAny(part, "/~") && basePath.MatchString("/"+part)
}

func githubRepository(fullName string) (string, error) {
	owner, repo, ok := strings.Cut(fullName, "/")
	if !ok || !validRepositoryPart(owner) || !validRepositoryPart(repo) {
		return "", &Failure{Message: "GitHub repository must use owner/repository format."}
	}
	return "repos/" + fullName, nil
}

func validSHA(sha string) bool {
	if len(sha) != 40 && len(sha) != 64 {
		return false
	}
	_, err := hex.DecodeString(sha)
	return err == nil
}

func unstableDiff() error {
	return &Failure{Message: "Git host returned an incomplete or changing merge request diff.", Retryable: true}
}

// GitHub can omit or truncate inline patches. Its per-file line counts let
// us detect missing changed lines while still accepting binary changes.
func matchesPatchCounts(patch string, additions, deletions *int) bool {
	var added, deleted int
	for line := range strings.SplitSeq(patch, "\n") {
		if strings.HasPrefix(line, "+") {
			added++
		}
		if strings.HasPrefix(line, "-") {
			deleted++
		}
	}
	return (additions == nil || added == *additions) && (deletions == nil || deleted == *deletions)
}

func change(path, oldPath, kind, diff string) Change {
	if oldPath == "" {
		oldPath = path
	}
	return Change{Path: path, OldPath: oldPath, Kind: kind, Diff: diff}
}

func normalizeSnapshot(mr MergeRequest, draft bool, refs Refs, changes []Change) (Snapshot, error) {
	if mr.MergedAt != nil {
		mr.State = "merged"
	}
	if mr.State == "opened" && draft {
		mr.State = "draft"
	}
	switch mr.State {
	case "opened", "draft", "closed", "merged":
	default:
		return Snapshot{}, &Failure{Message: "Git host returned an unsupported merge request state."}
	}
	if mr.OpenedAt.IsZero() || mr.UpdatedAt.IsZero() || !ValidText(mr.Title, 4096) ||
		!ValidText(mr.SourceBranch, 1024) || !ValidText(mr.TargetBranch, 1024) {
		return Snapshot{}, &Failure{Message: "Git host returned invalid merge request metadata."}
	}
	if !ValidText(mr.Author, 1024) {
		mr.Author = "unknown"
	}
	mr.WebURL = SafeLink(mr.WebURL)
	mr.Description = strings.ReplaceAll(mr.Description, "\x00", "\uFFFD")
	seen := make(map[string]struct{}, len(changes))
	for _, file := range changes {
		if file.Path == "" || file.OldPath == "" || strings.ContainsRune(file.Path, 0) || strings.ContainsRune(file.OldPath, 0) || strings.ContainsRune(file.Diff, 0) {
			return Snapshot{}, &Failure{Message: "Git host returned invalid file changes."}
		}
		if _, exists := seen[file.Path]; exists {
			return Snapshot{}, unstableDiff()
		}
		seen[file.Path] = struct{}{}
	}
	return Snapshot{Request: mr, Refs: refs, Changes: changes}, nil
}
