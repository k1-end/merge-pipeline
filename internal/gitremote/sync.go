package gitremote

import (
	"context"
	"iter"
	"net/url"
	"strconv"
	"strings"
	"time"
)

type RequestSummary struct {
	IID       int64
	UpdatedAt time.Time
	OpenedAt  time.Time
	ClosedAt  *time.Time
	MergedAt  *time.Time
}

// Requests sorts newest updates first. There is deliberately no upper filter:
// updates during pagination can move towards the front, but cannot disappear
// from the result set by passing an updated-before cutoff.
func (c *Client) Requests(ctx context.Context, projectID int64, fullName string, since time.Time) iter.Seq2[RequestSummary, error] {
	return func(yield func(RequestSummary, error) bool) {
		path := "projects/" + strconv.FormatInt(projectID, 10) + "/merge_requests"
		query := url.Values{"state": {"opened"}, "order_by": {"updated_at"}, "sort": {"desc"}}
		if !since.IsZero() {
			query.Set("state", "all")
			query.Set("updated_after", since.UTC().Format(time.RFC3339Nano))
		}
		if c.kind == "github" {
			repo, err := githubRepository(fullName)
			if err != nil {
				yield(RequestSummary{}, err)
				return
			}
			path = repo + "/pulls"
			query = url.Values{"state": {"open"}, "sort": {"updated"}, "direction": {"desc"}}
			if !since.IsZero() {
				query.Set("state", "all")
			}
		}
		for row, err := range pages[struct {
			IID     int64      `json:"iid"`
			Number  int64      `json:"number"`
			Updated time.Time  `json:"updated_at"`
			Opened  time.Time  `json:"created_at"`
			Closed  *time.Time `json:"closed_at"`
			Merged  *time.Time `json:"merged_at"`
		}](ctx, c, path, query) {
			if err != nil {
				yield(RequestSummary{}, err)
				return
			}
			iid := row.IID
			if c.kind == "github" {
				iid = row.Number
			}
			if iid <= 0 || row.Updated.IsZero() {
				yield(RequestSummary{}, &Failure{Message: "Git host returned an invalid merge request listing."})
				return
			}
			if !since.IsZero() && row.Updated.Before(since) {
				return
			}
			if !yield(RequestSummary{IID: iid, UpdatedAt: row.Updated, OpenedAt: row.Opened, ClosedAt: row.Closed, MergedAt: row.Merged}, nil) {
				return
			}
		}
	}
}

type Discussion struct {
	Kind       string     `json:"provider_kind"`
	ExternalID int64      `json:"external_id,string"`
	ThreadID   string     `json:"thread_id"`
	Author     string     `json:"author_username"`
	AuthorID   int64      `json:"author_external_id,string"`
	Body       string     `json:"body"`
	WebURL     string     `json:"web_url"`
	CreatedAt  *time.Time `json:"created_at"`
	UpdatedAt  *time.Time `json:"updated_at"`
	State      string     `json:"state"`
	Path       string     `json:"file_path"`
	Line       *int       `json:"line"`
	StartLine  *int       `json:"start_line"`
	Side       string     `json:"side"`
	Commit     string     `json:"commit_sha"`
	Resolvable bool       `json:"is_resolvable"`
	Resolved   bool       `json:"is_resolved"`
}

type discussionAuthor struct {
	ID       int64  `json:"id"`
	Login    string `json:"login"`
	Username string `json:"username"`
	Name     string `json:"name"`
}

func (c *Client) Discussions(ctx context.Context, projectID int64, fullName string, iid int64) ([]Discussion, error) {
	if c.kind == "gitlab" {
		return c.gitlabDiscussions(ctx, projectID, iid)
	}
	repo, err := githubRepository(fullName)
	if err != nil {
		return nil, err
	}
	number := strconv.FormatInt(iid, 10)
	pulls := repo + "/pulls/" + number
	var results discussionBatch
	for _, endpoint := range []struct{ kind, path string }{
		{"github_issue_comment", repo + "/issues/" + number + "/comments"},
		{"github_review_comment", pulls + "/comments"},
		{"github_review", pulls + "/reviews"},
	} {
		for row, err := range pages[struct {
			ID            int64            `json:"id"`
			User          discussionAuthor `json:"user"`
			Body          string           `json:"body"`
			URL           string           `json:"html_url"`
			Created       *time.Time       `json:"created_at"`
			Updated       *time.Time       `json:"updated_at"`
			Submitted     *time.Time       `json:"submitted_at"`
			State         string           `json:"state"`
			Path          string           `json:"path"`
			Line          *int             `json:"line"`
			OriginalLine  *int             `json:"original_line"`
			StartLine     *int             `json:"start_line"`
			OriginalStart *int             `json:"original_start_line"`
			Side          string           `json:"side"`
			Reply         int64            `json:"in_reply_to_id"`
			Commit        string           `json:"commit_id"`
		}](ctx, c, endpoint.path, nil) {
			if err != nil {
				return nil, err
			}
			item := Discussion{Kind: endpoint.kind, ExternalID: row.ID, Author: row.User.Login, AuthorID: row.User.ID,
				Body: row.Body, WebURL: row.URL, CreatedAt: firstValue(row.Created, row.Submitted), UpdatedAt: firstValue(row.Updated, row.Submitted),
				State: strings.ToLower(row.State), Path: row.Path, Line: firstValue(row.Line, row.OriginalLine), StartLine: firstValue(row.StartLine, row.OriginalStart), Side: strings.ToLower(row.Side), Commit: row.Commit}
			if row.Reply > 0 {
				item.ThreadID = strconv.FormatInt(row.Reply, 10)
			}
			if err := results.add(item); err != nil {
				return nil, err
			}
		}
	}
	return results.items, nil
}

func (c *Client) gitlabDiscussions(ctx context.Context, projectID, iid int64) ([]Discussion, error) {
	path := "projects/" + strconv.FormatInt(projectID, 10) + "/merge_requests/" + strconv.FormatInt(iid, 10) + "/discussions"
	var results discussionBatch
	for row, err := range pages[struct {
		ID    string `json:"id"`
		Notes []struct {
			ID         int64            `json:"id"`
			Author     discussionAuthor `json:"author"`
			System     bool             `json:"system"`
			Body       string           `json:"body"`
			URL        string           `json:"url"`
			Created    *time.Time       `json:"created_at"`
			Updated    *time.Time       `json:"updated_at"`
			Resolvable bool             `json:"resolvable"`
			Resolved   bool             `json:"resolved"`
			Position   struct {
				NewPath string `json:"new_path"`
				OldPath string `json:"old_path"`
				NewLine *int   `json:"new_line"`
				OldLine *int   `json:"old_line"`
				Head    string `json:"head_sha"`
			} `json:"position"`
		} `json:"notes"`
	}](ctx, c, path, nil) {
		if err != nil {
			return nil, err
		}
		if row.ID == "" || row.Notes == nil {
			return nil, &Failure{Message: "GitLab returned an incomplete discussion."}
		}
		for _, note := range row.Notes {
			if note.System {
				continue
			}
			item := Discussion{Kind: "gitlab_note", ExternalID: note.ID, ThreadID: row.ID, Author: note.Author.Username, AuthorID: note.Author.ID,
				Body: note.Body, WebURL: note.URL, CreatedAt: note.Created, UpdatedAt: note.Updated, Commit: note.Position.Head,
				Resolvable: note.Resolvable, Resolved: note.Resolved}
			item.Path, item.Line, item.Side = note.Position.NewPath, note.Position.NewLine, "new"
			if item.Line == nil {
				item.Path, item.Line, item.Side = note.Position.OldPath, note.Position.OldLine, "old"
			}
			if item.Line == nil {
				item.Side = ""
			}
			if item.Author == "" {
				item.Author = note.Author.Name
			}
			if err := results.add(item); err != nil {
				return nil, err
			}
		}
	}
	return results.items, nil
}

type discussionBatch struct {
	items []Discussion
	bytes int
}

func (batch *discussionBatch) add(item Discussion) error {
	batch.bytes += len(item.Body) + len(item.WebURL) + len(item.Author) + len(item.ThreadID) + len(item.Path) + len(item.State) + len(item.Side) + len(item.Commit)
	if item.ExternalID <= 0 || len(batch.items) >= 10000 || batch.bytes > 16<<20 {
		return &Failure{Message: "Git host returned an invalid or oversized discussion."}
	}
	item.WebURL = SafeLink(item.WebURL)
	item.Body = strings.ReplaceAll(item.Body, "\x00", "\uFFFD")
	if !ValidText(item.Author, 1024) {
		item.Author = "unknown"
	}
	batch.items = append(batch.items, item)
	return nil
}

func firstValue[T any](first, second *T) *T {
	if first != nil {
		return first
	}
	return second
}
