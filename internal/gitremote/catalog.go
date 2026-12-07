package gitremote

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	pageSize    = 100
	maxPages    = 1000
	maxResponse = 4 << 20
)

// Failure messages are suitable for logs and job metadata. They never include
// a response body, request URL, or a lower-level HTTP error.
type Failure struct {
	Message    string
	Retryable  bool
	StatusCode int
}

func (e *Failure) Error() string { return e.Message }

type Client struct {
	kind      string
	base      *url.URL
	token     string
	http      *http.Client
	transport *Transport
}

type Project struct {
	ID                                              int64
	Name, FullName, WebURL, CloneURL, DefaultBranch string
}

func (t *Transport) Client(kind, base, token string) (*Client, error) {
	endpoint, err := Endpoint(base)
	if err != nil || (kind != "github" && kind != "gitlab") {
		return nil, &Failure{Message: "Invalid Git source endpoint."}
	}
	if token == "" {
		return nil, &Failure{Message: "Git source has no access token."}
	}
	return &Client{kind: kind, base: endpoint, token: token, http: t.httpClient(endpoint), transport: t}, nil
}

func (c *Client) Test(ctx context.Context) error {
	var user struct{ ID int64 }
	if err := c.get(ctx, "user", nil, &user); err != nil {
		return err
	}
	if user.ID <= 0 {
		return &Failure{Message: "Git host did not return an authenticated user."}
	}
	return nil
}

func (c *Client) Projects(ctx context.Context) iter.Seq2[Project, error] {
	return func(yield func(Project, error) bool) {
		path, params := "user/repos", url.Values{"sort": {"updated"}}
		if c.kind == "gitlab" {
			path, params = "projects", url.Values{"membership": {"true"}}
		}
		for row, err := range pages[struct {
			ID            int64  `json:"id"`
			Name          string `json:"name"`
			FullName      string `json:"full_name"`
			Namespace     string `json:"path_with_namespace"`
			HTMLURL       string `json:"html_url"`
			WebURL        string `json:"web_url"`
			CloneURL      string `json:"clone_url"`
			RepoURL       string `json:"http_url_to_repo"`
			DefaultBranch string `json:"default_branch"`
		}](ctx, c, path, params) {
			if err != nil {
				yield(Project{}, err)
				return
			}
			fullName, webURL, cloneURL := row.FullName, row.HTMLURL, row.CloneURL
			if c.kind == "gitlab" {
				fullName, webURL, cloneURL = row.Namespace, row.WebURL, row.RepoURL
			}
			if row.ID <= 0 || !ValidText(row.Name, 255) || !ValidText(fullName, 1024) {
				yield(Project{}, &Failure{Message: "Git host returned an invalid project."})
				return
			}
			branch := row.DefaultBranch
			if !ValidText(branch, 255) {
				branch = "main"
			}
			project := Project{row.ID, row.Name, fullName, SafeLink(webURL), SafeLink(cloneURL), branch}
			if !yield(project, nil) {
				return
			}
		}
	}
}

func pages[T any](ctx context.Context, c *Client, path string, params url.Values) iter.Seq2[T, error] {
	return func(yield func(T, error) bool) {
		var zero T
		query := make(url.Values, len(params)+2)
		for key, values := range params {
			query[key] = values
		}
		query.Set("per_page", strconv.Itoa(pageSize))
		for page := 1; page <= maxPages; page++ {
			query.Set("page", strconv.Itoa(page))
			var batch []T
			if err := c.get(ctx, path, query, &batch); err != nil {
				yield(zero, err)
				return
			}
			if batch == nil || len(batch) > pageSize {
				yield(zero, &Failure{Message: "Git host returned an invalid page."})
				return
			}
			for _, row := range batch {
				if !yield(row, nil) {
					return
				}
			}
			if len(batch) < pageSize {
				return
			}
		}
		yield(zero, &Failure{Message: "Git host pagination safety limit reached."})
	}
}

func (c *Client) get(ctx context.Context, relativePath string, query url.Values, out any) error {
	return c.request(ctx, http.MethodGet, relativePath, query, nil, out, nil)
}

type WriteGuard func(context.Context, func() error) error

func (c *Client) request(ctx context.Context, method, relativePath string, query url.Values, payload, out any, guard WriteGuard) error {
	return c.requestSegment(ctx, method, relativePath, "", query, payload, out, guard)
}

func (c *Client) requestSegment(ctx context.Context, method, relativePath, segment string, query url.Values, payload, out any, guard WriteGuard) error {
	// Only internal, relative provider routes are accepted. Pagination never
	// follows a provider-controlled link or changes the authorized destination.
	if !basePath.MatchString("/"+relativePath) || relativePath == "" ||
		strings.Contains("/"+relativePath+"/", "/../") || strings.Contains("/"+relativePath+"/", "/./") {
		return &Failure{Message: "Invalid Git API route."}
	}
	destination := *c.base
	destination.Path += "/" + relativePath
	if segment != "" {
		if segment == "." || segment == ".." || !ValidText(segment, 255) {
			return &Failure{Message: "Invalid Git API path segment."}
		}
		destination.RawPath = destination.EscapedPath() + "/" + url.PathEscape(segment)
		destination.Path += "/" + segment
	}
	destination.RawQuery = query.Encode()
	var input io.Reader
	if payload != nil {
		encoded, err := json.Marshal(payload)
		if err != nil {
			return &Failure{Message: "Invalid Git API payload."}
		}
		input = bytes.NewReader(encoded)
	}
	req, err := http.NewRequestWithContext(ctx, method, destination.String(), input)
	if err != nil {
		return &Failure{Message: "Invalid Git API request."}
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.token)
	if input != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if method == http.MethodGet {
		return c.send(req, out)
	}
	if guard == nil {
		return &Failure{Message: "Git mutation requires the installation write fence."}
	}
	return guard(ctx, func() error { return c.send(req, out) })
}

func (c *Client) send(req *http.Request, out any) error {
	resp, err := c.http.Do(req)
	if errors.Is(err, errUnapproved) {
		return &Failure{Message: "Git host resolved to an unapproved address."}
	}
	if err != nil {
		return &Failure{Message: "Git host connection failed.", Retryable: true}
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return &Failure{
			Message:    fmt.Sprintf("Git host returned HTTP %d.", resp.StatusCode),
			StatusCode: resp.StatusCode,
			Retryable: resp.StatusCode == 408 || resp.StatusCode == 429 || resp.StatusCode >= 500 ||
				(resp.StatusCode == 403 && resp.Header.Get("X-RateLimit-Remaining") == "0"),
		}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return &Failure{Message: "Git host response was interrupted.", Retryable: true}
	}
	if len(body) > maxResponse || (out != nil && json.Unmarshal(body, out) != nil) {
		return &Failure{Message: "Git host returned an oversized or invalid response."}
	}
	return nil
}

func ValidText(value string, max int) bool {
	return strings.TrimSpace(value) != "" && len(value) <= max && !strings.ContainsAny(value, "\x00\r\n")
}

// SafeLink validates display metadata only. It does not authorize sending Git
// credentials to the URL; clone/fetch must enforce their own origin binding.
func SafeLink(value string) string {
	u, err := url.Parse(value)
	if err != nil || len(value) > 2048 || u.User != nil || u.Hostname() == "" ||
		(u.Scheme != "http" && u.Scheme != "https") || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return ""
	}
	return u.String()
}
