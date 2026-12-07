package gitremote

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
)

var ErrSizeRevisionMoved = errors.New("Waiting for synchronization of the current revision.")

func (c *Client) RequestSize(ctx context.Context, projectID int64, fullName string, iid, externalID int64, pinned Refs) (additions, deletions int64, err error) {
	if c.kind == "github" {
		path, err := c.mergeRequestRoute(projectID, fullName, iid)
		if err != nil {
			return 0, 0, err
		}
		var request struct {
			githubPull
			Additions *int64 `json:"additions"`
			Deletions *int64 `json:"deletions"`
		}
		if err := c.get(ctx, path, nil, &request); err != nil {
			return 0, 0, err
		}
		if request.ID != externalID || request.Number != iid || request.Base.Repo.ID != projectID || request.State != "open" || request.Merged != nil ||
			request.Head.SHA != pinned.Head || request.Base.SHA != pinned.Base {
			return 0, 0, ErrSizeRevisionMoved
		}
		if request.Additions != nil && request.Deletions != nil {
			if *request.Additions < 0 || *request.Deletions < 0 || *request.Additions > 1<<40 || *request.Deletions > 1<<40 {
				return 0, 0, &Failure{Message: "Git host returned invalid line counts."}
			}
			return *request.Additions, *request.Deletions, nil
		}
	}
	snapshot, err := c.MergeRequestSnapshot(ctx, projectID, fullName, iid)
	if err != nil {
		return 0, 0, err
	}
	if snapshot.Request.ID != externalID || snapshot.Refs != pinned || (snapshot.Request.State != "opened" && snapshot.Request.State != "draft") {
		return 0, 0, ErrSizeRevisionMoved
	}
	for _, change := range snapshot.Changes {
		inHunk := false
		for line := range strings.SplitSeq(change.Diff, "\n") {
			inHunk = strings.HasPrefix(line, "@@ ") || inHunk && line != "" && strings.ContainsRune(" +-\\", rune(line[0]))
			if !inHunk {
				continue
			}
			switch line[0] {
			case '+':
				additions++
			case '-':
				deletions++
			}
		}
	}
	return additions, deletions, nil
}

func (c *Client) ReplaceSizeLabel(ctx context.Context, guard WriteGuard, projectID int64, fullName string, iid, externalID int64, pinned Refs, label string) error {
	if !slices.Contains([]string{"size/XS", "size/S", "size/M", "size/L", "size/XL"}, label) {
		return &Failure{Message: "Invalid size label."}
	}
	path, err := c.mergeRequestRoute(projectID, fullName, iid)
	if err != nil {
		return err
	}
	if c.kind == "gitlab" {
		var request struct {
			gitlabMergeRequest
			Labels []string `json:"labels"`
		}
		if err := c.get(ctx, path, nil, &request); err != nil {
			return err
		}
		if !request.matches(projectID, iid) || request.ID != externalID || request.Refs != pinned || request.State != "opened" {
			return ErrSizeRevisionMoved
		}
		payload := map[string]string{}
		if !slices.Contains(request.Labels, label) {
			payload["add_labels"] = label
		}
		var remove []string
		for _, existing := range request.Labels {
			if strings.HasPrefix(existing, "size/") && existing != label {
				if strings.Contains(existing, ",") {
					return &Failure{Message: "GitLab returned a size label that cannot be safely removed."}
				}
				remove = append(remove, existing)
			}
		}
		if len(remove) > 0 {
			payload["remove_labels"] = strings.Join(remove, ",")
		}
		if len(payload) == 0 {
			return nil
		}
		return c.request(ctx, http.MethodPut, path, nil, payload, nil, guard)
	}
	repo, err := githubRepository(fullName)
	if err != nil {
		return err
	}
	issueLabels := repo + "/issues/" + strconv.FormatInt(iid, 10) + "/labels"
	var names []string
	for row, err := range pages[struct {
		Name string `json:"name"`
	}](ctx, c, issueLabels, nil) {
		if err != nil {
			return err
		}
		names = append(names, row.Name)
	}
	state, refs, err := c.RequestRevision(ctx, projectID, fullName, iid, externalID)
	if err != nil {
		return err
	}
	if state != "opened" || refs != pinned {
		return ErrSizeRevisionMoved
	}
	if !slices.Contains(names, label) {
		repoLabels := repo + "/labels"
		if err := c.requestSegment(ctx, http.MethodGet, repoLabels, label, nil, nil, nil, nil); err != nil {
			if !hasStatus(err, http.StatusNotFound) {
				return err
			}
			payload := map[string]string{"name": label, "color": "428BCA", "description": "Merge request size"}
			err := c.request(ctx, http.MethodPost, repoLabels, nil, payload, nil, guard)
			if hasStatus(err, http.StatusUnprocessableEntity) {
				err = c.requestSegment(ctx, http.MethodGet, repoLabels, label, nil, nil, nil, nil)
			}
			if err != nil {
				return err
			}
		}
		if err := c.request(ctx, http.MethodPost, issueLabels, nil, map[string][]string{"labels": {label}}, nil, guard); err != nil {
			return err
		}
	}
	for _, old := range names {
		if old == label || !strings.HasPrefix(old, "size/") {
			continue
		}
		if err := c.requestSegment(ctx, http.MethodDelete, issueLabels, old, nil, nil, nil, guard); err != nil && !hasStatus(err, http.StatusNotFound) {
			return err
		}
	}
	return nil
}

func hasStatus(err error, status int) bool {
	var failure *Failure
	return errors.As(err, &failure) && failure.StatusCode == status
}
