package gitremote

import (
	"context"
	"net/http"
	"strconv"
)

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
	path, err := c.mergeRequestRoute(projectID, fullName, iid)
	if err != nil {
		return "", "", err
	}
	invalid := &Failure{Message: "Git host returned a different or invalid merge request."}
	if c.kind == "gitlab" {
		var row gitlabMergeRequest
		if err := c.get(ctx, path, nil, &row); err != nil {
			return "", "", err
		}
		if row.ID != externalID || !row.matches(projectID, iid) {
			return "", "", invalid
		}
		return row.State, row.SHA, nil
	}
	var row githubPull
	if err := c.get(ctx, path, nil, &row); err != nil {
		return "", "", err
	}
	if row.ID != externalID || row.Number != iid || row.Base.Repo.ID != projectID {
		return "", "", invalid
	}
	state = row.State
	if row.Merged != nil {
		state = "merged"
	} else if state == "open" {
		state = "opened"
	}
	return state, row.Head.SHA, nil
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
