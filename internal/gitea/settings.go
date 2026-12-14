// Package gitea connects a private local Radar to Gitea servers, to show which
// Gitea Actions run built the commit a workload runs and to run it again.
package gitea

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/skyhook-io/radar/internal/config"
)

// MaxServers bounds Settings.Servers.
const MaxServers = 16

// MaxAliases bounds Server.Aliases.
const MaxAliases = 8

// Server is one Gitea server. It holds a path to the token, never the token.
type Server struct {
	// URL is where Radar reaches the server and where links in Radar point,
	// such as https://gitea.example.com or http://127.0.0.1:3000/gitea.
	URL string `json:"url"`
	// TokenFile is an absolute path to a file holding an access token. Radar
	// reads it on every call, so a rotated token is picked up without saving.
	TokenFile string `json:"tokenFile"`
	// Aliases are other addresses images record as their source repository
	// for this server: an in-cluster Service address the CI checked out from,
	// or an SSH host such as ssh://git@gitea.example.com:2222.
	Aliases []string `json:"aliases,omitempty"`
}

// Settings are the Gitea servers Radar knows. They are not per kube context:
// one Gitea server builds images for many clusters.
type Settings struct {
	Servers []Server `json:"servers"`
}

// ExpandHome expands a leading ~/ to the home directory of the user running
// Radar.
func ExpandHome(path string) string {
	if !strings.HasPrefix(path, "~/") && !strings.HasPrefix(path, `~\`) {
		return path
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return path
	}
	return filepath.Join(home, path[2:])
}

// Normalize trims what a person typing settings adds by accident: spaces,
// a trailing slash and a ~/ in a token path.
func (s Settings) Normalize() Settings {
	out := Settings{Servers: make([]Server, 0, len(s.Servers))}
	for _, sv := range s.Servers {
		n := Server{URL: strings.TrimRight(strings.TrimSpace(sv.URL), "/"), TokenFile: ExpandHome(strings.TrimSpace(sv.TokenFile))}
		for _, a := range sv.Aliases {
			if a = strings.TrimRight(strings.TrimSpace(a), "/"); a != "" {
				n.Aliases = append(n.Aliases, a)
			}
		}
		out.Servers = append(out.Servers, n)
	}
	return out
}

// Validate checks the settings, including that every token file is there.
func (s Settings) Validate() error { return s.validate(true) }

func (s Settings) validate(files bool) error {
	if len(s.Servers) > MaxServers {
		return fmt.Errorf("at most %d Gitea servers can be saved", MaxServers)
	}
	seen := map[string]string{}
	claim := func(addr, owner string) error {
		key, err := repoKeyPrefix(addr)
		if err != nil {
			return err
		}
		if other, ok := seen[key]; ok {
			return fmt.Errorf("%s is given for both %s and %s", addr, other, owner)
		}
		seen[key] = owner
		return nil
	}
	for _, sv := range s.Servers {
		if err := checkServerURL(sv.URL); err != nil {
			return err
		}
		if err := claim(sv.URL, sv.URL); err != nil {
			return err
		}
		if len(sv.Aliases) > MaxAliases {
			return fmt.Errorf("%s has more than %d aliases", sv.URL, MaxAliases)
		}
		for _, a := range sv.Aliases {
			if _, err := repoKeyPrefix(a); err != nil {
				return fmt.Errorf("alias %q of %s: %v", a, sv.URL, err)
			}
			if err := claim(a, sv.URL); err != nil {
				return err
			}
		}
		if files {
			if err := usableFile(sv.TokenFile); err != nil {
				return fmt.Errorf("%s: %v", sv.URL, err)
			}
		} else if !filepath.IsAbs(sv.TokenFile) {
			return fmt.Errorf("%s: the token file path must be absolute", sv.URL)
		}
	}
	return nil
}

func checkServerURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return fmt.Errorf("%q is not an http or https address", raw)
	}
	if u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return fmt.Errorf("%q must not carry a user, query or fragment", raw)
	}
	return nil
}

func usableFile(path string) error {
	if path == "" {
		return errors.New("a token file path is required")
	}
	if !filepath.IsAbs(path) {
		return errors.New("the token file path must be absolute")
	}
	info, err := os.Stat(path)
	switch {
	case err != nil:
		return fmt.Errorf("cannot read the token file %s", path)
	case info.IsDir():
		return fmt.Errorf("the token file %s is a directory", path)
	case info.Size() > maxTokenFileBytes:
		return fmt.Errorf("the token file %s is larger than 4 KiB", path)
	}
	return nil
}

const maxTokenFileBytes = 4 << 10

// ReadToken reads a server's token from its file.
func (sv Server) ReadToken() (string, error) {
	if err := usableFile(sv.TokenFile); err != nil {
		return "", err
	}
	data, err := os.ReadFile(sv.TokenFile)
	if err != nil {
		return "", fmt.Errorf("cannot read the token file %s", sv.TokenFile)
	}
	token := strings.TrimSpace(string(data))
	if token == "" {
		return "", fmt.Errorf("the token file %s is empty", sv.TokenFile)
	}
	if strings.ContainsAny(token, "\r\n\t ") {
		return "", fmt.Errorf("the token file %s holds more than one token", sv.TokenFile)
	}
	return token, nil
}

type storeFile struct {
	// The decoder accepts only v1 and rejects unknown fields. New formats need an explicit reader.
	Version int `json:"version"`
	Settings
}

// Store persists Gitea settings in gitea.json next to clusters.json. It is a
// sibling because older Radar binaries reject unknown integration types in
// clusters.json, which CLI and Desktop share.
type Store struct{ Path string }

func NewStore(radarConfigPath string) *Store {
	if radarConfigPath == "" {
		return &Store{}
	}
	return &Store{Path: filepath.Join(filepath.Dir(radarConfigPath), "gitea.json")}
}

var ErrConflict = errors.New("Gitea settings changed; reload them and try again")
var ErrBusy = errors.New("Gitea settings are busy; try again")

func (s *Store) file() config.RevisionFile {
	return config.RevisionFile{
		Path:        s.Path,
		MaxBytes:    1 << 20,
		Label:       "Gitea settings",
		TempPattern: ".gitea-*.json",
		Conflict:    ErrConflict,
		Busy:        ErrBusy,
		TooLarge: func(writing bool) string {
			if writing {
				return "Gitea settings exceed 1 MiB"
			}
			return fmt.Sprintf("%s exceeds 1 MiB. Rename the file to start over without saved Gitea servers", s.Path)
		},
	}
}

func (s *Store) decode(data []byte) (Settings, error) {
	if data == nil {
		return Settings{}, nil
	}
	var out storeFile
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&out); err != nil || out.Version != 1 {
		return Settings{}, fmt.Errorf("%s is invalid; fix it or rename it to start over", s.Path)
	}
	if err := out.Settings.validate(false); err != nil {
		return Settings{}, fmt.Errorf("%s has invalid Gitea settings: %v", s.Path, err)
	}
	return out.Settings, nil
}

// Get returns the saved settings and the file's revision, which Update takes
// to refuse a write over a change it did not see.
func (s *Store) Get() (Settings, string, error) {
	if s.Path == "" {
		return Settings{}, "", nil
	}
	data, revision, _, err := s.file().ReadSince("")
	if err != nil {
		return Settings{}, revision, err
	}
	out, err := s.decode(data)
	return out, revision, err
}

// Update replaces the saved settings if the file is still at revision.
func (s *Store) Update(ctx context.Context, revision string, settings Settings) (string, error) {
	if s.Path == "" {
		return "", errors.New("Radar has no settings directory to save Gitea servers in")
	}
	if err := settings.validate(false); err != nil {
		return "", err
	}
	return s.file().Update(ctx, revision, func(data []byte) ([]byte, error) {
		if _, err := s.decode(data); err != nil {
			return nil, err
		}
		out, err := json.MarshalIndent(storeFile{Version: 1, Settings: settings}, "", "  ")
		return append(out, '\n'), err
	})
}
