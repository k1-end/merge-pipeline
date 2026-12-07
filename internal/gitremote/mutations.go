package gitremote

import (
	"context"
	"net/http"
	"strconv"
)

type Anchor struct {
	OldPath, NewPath string
	OldLine, NewLine int
	Side             string
	Fallback         bool
}

func (a Anchor) Line() int {
	if a.Side == "old" {
		return a.OldLine
	}
	return a.NewLine
}

func (c *Client) PostInlineComment(ctx context.Context, guard WriteGuard, projectID int64, fullName string, iid int64, refs Refs, anchor Anchor, body string) (Discussion, error) {
	path, err := c.mergeRequestRoute(projectID, fullName, iid)
	if err != nil {
		return Discussion{}, err
	}
	missing := &Failure{Message: "Git host did not return an inline comment ID.", Retryable: true}
	if !validSHA(refs.Head) || !validSHA(refs.Base) || anchor.Line() <= 0 || anchor.NewPath == "" || anchor.OldPath == "" {
		return Discussion{}, &Failure{Message: "Inline comment position is invalid."}
	}
	if c.kind == "github" {
		side := "RIGHT"
		if anchor.Side == "old" {
			side = "LEFT"
		}
		payload := map[string]any{"body": body, "path": anchor.NewPath, "line": anchor.Line(), "side": side, "commit_id": refs.Head}
		var result struct {
			ID int64 `json:"id"`
		}
		if err := c.request(ctx, http.MethodPost, path+"/comments", nil, payload, &result, guard); err != nil {
			return Discussion{}, err
		}
		if result.ID <= 0 {
			return Discussion{}, missing
		}
		return Discussion{Kind: "github_review_comment", ExternalID: result.ID}, nil
	}
	if !validSHA(refs.Start) {
		return Discussion{}, &Failure{Message: "GitLab requires a pinned start SHA."}
	}
	position := map[string]any{"position_type": "text", "base_sha": refs.Base, "start_sha": refs.Start, "head_sha": refs.Head,
		"old_path": anchor.OldPath, "new_path": anchor.NewPath}
	if anchor.OldLine > 0 {
		position["old_line"] = anchor.OldLine
	}
	if anchor.NewLine > 0 {
		position["new_line"] = anchor.NewLine
	}
	var result struct {
		Notes []struct {
			ID int64 `json:"id"`
		} `json:"notes"`
	}
	if err := c.request(ctx, http.MethodPost, path+"/discussions", nil, map[string]any{"body": body, "position": position}, &result, guard); err != nil {
		return Discussion{}, err
	}
	if len(result.Notes) == 0 || result.Notes[0].ID <= 0 {
		return Discussion{}, missing
	}
	return Discussion{Kind: "gitlab_note", ExternalID: result.Notes[0].ID}, nil
}

func (c *Client) mergeRequestRoute(projectID int64, fullName string, iid int64) (string, error) {
	if projectID <= 0 || iid <= 0 {
		return "", &Failure{Message: "Invalid Git merge request identity."}
	}
	number := strconv.FormatInt(iid, 10)
	if c.kind == "gitlab" {
		return "projects/" + strconv.FormatInt(projectID, 10) + "/merge_requests/" + number, nil
	}
	repo, err := githubRepository(fullName)
	if err != nil {
		return "", err
	}
	return repo + "/pulls/" + number, nil
}

func (c *Client) RequestState(ctx context.Context, projectID int64, fullName string, iid, externalID int64) (state, head string, err error) {
	state, refs, err := c.RequestRevision(ctx, projectID, fullName, iid, externalID)
	return state, refs.Head, err
}

func (c *Client) RequestRevision(ctx context.Context, projectID int64, fullName string, iid, externalID int64) (state string, refs Refs, err error) {
	path, err := c.mergeRequestRoute(projectID, fullName, iid)
	if err != nil {
		return "", Refs{}, err
	}
	invalid := &Failure{Message: "Git host returned a different or invalid merge request."}
	if c.kind == "gitlab" {
		var row gitlabMergeRequest
		if err := c.get(ctx, path, nil, &row); err != nil {
			return "", Refs{}, err
		}
		if row.ID != externalID || !row.matches(projectID, iid) {
			return "", Refs{}, invalid
		}
		if row.SHA != "" && row.Refs.Head != row.SHA {
			return "", Refs{}, unstableDiff()
		}
		return row.State, row.Refs, nil
	}
	var row githubPull
	if err := c.get(ctx, path, nil, &row); err != nil {
		return "", Refs{}, err
	}
	if row.ID != externalID || row.Number != iid || row.Base.Repo.ID != projectID {
		return "", Refs{}, invalid
	}
	state = row.State
	if row.Merged != nil {
		state = "merged"
	} else if state == "open" {
		state = "opened"
	}
	return state, Refs{Base: row.Base.SHA, Head: row.Head.SHA}, nil
}

func (c *Client) UpdateState(ctx context.Context, guard WriteGuard, projectID int64, fullName string, iid int64, action, head string) error {
	path, err := c.mergeRequestRoute(projectID, fullName, iid)
	if err != nil {
		return err
	}
	switch action {
	case "merge":
		if !validSHA(head) {
			return &Failure{Message: "A merge requires a pinned head SHA."}
		}
		var result struct {
			Merged bool   `json:"merged"`
			State  string `json:"state"`
		}
		if err := c.request(ctx, http.MethodPut, path+"/merge", nil, map[string]string{"sha": head}, &result, guard); err != nil {
			return err
		}
		if !result.Merged && result.State != "merged" {
			return &Failure{Message: "Git host did not confirm the merge."}
		}
		return nil
	case "close", "reopen":
		if c.kind == "gitlab" {
			return c.request(ctx, http.MethodPut, path, nil, map[string]string{"state_event": action}, nil, guard)
		}
		state := "closed"
		if action == "reopen" {
			state = "open"
		}
		return c.request(ctx, http.MethodPatch, path, nil, map[string]string{"state": state}, nil, guard)
	default:
		return &Failure{Message: "Invalid Git state action."}
	}
}
