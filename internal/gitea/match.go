package gitea

import (
	"fmt"
	"net"
	"net/url"
	"regexp"
	"strings"
)

// Repo is a repository on a configured server.
type Repo struct {
	Server Server
	Owner  string
	Name   string
}

// WebURL is the repository's page on the server.
func (r Repo) WebURL() string {
	return r.Server.URL + "/" + url.PathEscape(r.Owner) + "/" + url.PathEscape(r.Name)
}

// CommitURL is a commit's page on the server.
func (r Repo) CommitURL(sha string) string { return r.WebURL() + "/commit/" + url.PathEscape(sha) }

// scpLike is git's user@host:path form, which has no scheme.
var scpLike = regexp.MustCompile(`^[A-Za-z0-9._-]+@([^/:]+):(.+)$`)

// repoKeyPrefix reduces an address to host[:port]/path, so that the scheme
// an image happened to record (http in the cluster, https outside, ssh for a
// clone) does not decide whether it is the same server. Default ports drop.
func repoKeyPrefix(addr string) (string, error) {
	addr = strings.TrimSpace(addr)
	if m := scpLike.FindStringSubmatch(addr); m != nil && !strings.Contains(addr, "://") {
		return strings.ToLower(m[1]) + "/" + strings.Trim(m[2], "/"), nil
	}
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("%q is not an address with a host", addr)
	}
	defaults := map[string]string{"http": "80", "https": "443", "ssh": "22", "git": "9418"}
	if _, ok := defaults[u.Scheme]; !ok {
		return "", fmt.Errorf("%q is not an http, https or ssh address", addr)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q must not carry a query or fragment", addr)
	}
	host := strings.ToLower(u.Hostname())
	if port := u.Port(); port != "" && port != defaults[u.Scheme] {
		host = net.JoinHostPort(host, port)
	}
	if path := strings.Trim(u.Path, "/"); path != "" {
		return host + "/" + path, nil
	}
	return host, nil
}

// Match finds the configured server a source repository address belongs to,
// by the server's URL or one of its aliases, and the owner and name after it.
// The longest prefix wins, so a server at host/gitea is not taken for one at
// host.
func Match(s Settings, repository string) (Repo, bool) {
	key, err := repoKeyPrefix(repository)
	if err != nil {
		return Repo{}, false
	}
	key = strings.TrimSuffix(key, ".git")
	var best Repo
	bestLen := -1
	for _, sv := range s.Servers {
		for _, addr := range append([]string{sv.URL}, sv.Aliases...) {
			prefix, err := repoKeyPrefix(addr)
			if err != nil || len(prefix) <= bestLen || !strings.HasPrefix(key, prefix+"/") {
				continue
			}
			parts := strings.Split(strings.TrimPrefix(key, prefix+"/"), "/")
			if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
				continue
			}
			best, bestLen = Repo{Server: sv, Owner: parts[0], Name: parts[1]}, len(prefix)
		}
	}
	return best, bestLen >= 0
}
