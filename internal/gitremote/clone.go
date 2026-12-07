package gitremote

import (
	"context"
	"encoding/base64"
	"net/netip"
	"strings"
)

// CloneConfig validates the repository path as well as the credential origin.
// Resolve entries pin libcurl to approved addresses without changing TLS SNI.
func (c *Client) CloneConfig(ctx context.Context, raw, fullName string) (string, [][2]string, error) {
	invalid := &Failure{Message: "Clone URL must match the configured Git host and repository."}
	url, err := Endpoint(raw)
	if err != nil {
		return "", nil, invalid
	}
	for part := range strings.SplitSeq(fullName, "/") {
		if !validRepositoryPart(part) {
			return "", nil, invalid
		}
	}
	prefix := strings.TrimSuffix(c.base.Path, "/api/v4")
	publicGitHub := c.kind == "github" && c.base.Host == "api.github.com" && c.base.Path == "" && url.Host == "github.com"
	if c.kind == "github" {
		if _, err := githubRepository(fullName); err != nil {
			return "", nil, err
		}
		prefix = strings.TrimSuffix(c.base.Path, "/api/v3")
	}
	expected := prefix + "/" + fullName
	if (!publicGitHub && url.Host != c.base.Host) || (url.Path != expected && url.Path != expected+".git") {
		return "", nil, invalid
	}
	ips, err := c.transport.resolve(ctx, url)
	if err != nil {
		return "", nil, &Failure{Message: "Git clone host did not resolve to an approved address."}
	}
	username := "oauth2"
	if c.kind == "github" {
		username = "x-access-token"
	}
	header := "Authorization: Basic " + base64.StdEncoding.EncodeToString([]byte(username+":"+c.token))
	config := [][2]string{{"http." + url.String() + ".extraHeader", header}}
	if _, err := netip.ParseAddr(url.Hostname()); err != nil {
		locations := make([]string, 0, len(ips))
		for _, ip := range ips {
			address := ip.String()
			if ip.Is6() {
				address = "[" + address + "]"
			}
			locations = append(locations, address)
		}
		config = append(config, [2]string{"http.curloptResolve", url.Hostname() + ":" + originPort(url) + ":" + strings.Join(locations, ",")})
	}
	return url.String(), config, nil
}
