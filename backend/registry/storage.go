package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const gcRequestFile = "gc-requested"

var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

type Storage struct {
	Root string
}

type Tag struct {
	Name   string
	Pushed time.Time
}

type Manifest struct {
	Repo     string
	Digest   string
	Tags     []Tag
	Pushed   time.Time
	Config   string
	Children []string
	Blobs    []string

	linkTime time.Time
}

type Contents struct {
	Manifests []Manifest
	BlobSizes map[string]int64
	LastWrite time.Time
}

func (s Storage) repositories() string {
	return filepath.Join(s.Root, "docker/registry/v2/repositories")
}

func (s Storage) blobs() string {
	return filepath.Join(s.Root, "docker/registry/v2/blobs/sha256")
}

func (s Storage) manifestDir(repo string) string {
	return filepath.Join(s.repositories(), repo, "_manifests")
}

func (s Storage) revisionDir(repo, digest string) string {
	return filepath.Join(s.manifestDir(repo), "revisions/sha256", strings.TrimPrefix(digest, "sha256:"))
}

func (s Storage) blobPath(digest string) string {
	hex := strings.TrimPrefix(digest, "sha256:")
	return filepath.Join(s.blobs(), hex[:2], hex, "data")
}

func (s Storage) Read() (Contents, error) {
	var contents Contents
	if _, err := os.Stat(s.Root); err != nil {
		return contents, err
	}
	var repos []string
	err := walkFiles(s.repositories(), func(path string, info fs.FileInfo) error {
		if info.IsDir() {
			if info.Name() == "_manifests" {
				repo, err := filepath.Rel(s.repositories(), filepath.Dir(path))
				if err != nil {
					return err
				}
				repos = append(repos, filepath.ToSlash(repo))
			}
			return nil
		}
		if info.ModTime().After(contents.LastWrite) {
			contents.LastWrite = info.ModTime()
		}
		return nil
	})
	if err != nil {
		return Contents{}, err
	}
	for _, repo := range repos {
		manifests, err := s.readRepo(repo)
		if err != nil {
			return Contents{}, fmt.Errorf("read repository %s: %w", repo, err)
		}
		contents.Manifests = append(contents.Manifests, manifests...)
	}

	contents.BlobSizes = map[string]int64{}
	err = walkFiles(s.blobs(), func(path string, info fs.FileInfo) error {
		if !info.IsDir() && info.Name() == "data" {
			contents.BlobSizes["sha256:"+filepath.Base(filepath.Dir(path))] = info.Size()
		}
		return nil
	})
	if err != nil {
		return Contents{}, err
	}
	return contents, nil
}

func walkFiles(root string, visit func(string, fs.FileInfo) error) error {
	if _, err := os.Stat(root); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		return visit(path, info)
	})
}

func (s Storage) readRepo(repo string) ([]Manifest, error) {
	tags, err := s.readTags(repo)
	if err != nil {
		return nil, err
	}
	entries, err := readDir(filepath.Join(s.manifestDir(repo), "revisions/sha256"))
	if err != nil {
		return nil, err
	}
	var manifests []Manifest
	for _, entry := range entries {
		digest, linkTime, err := readLink(filepath.Join(s.revisionDir(repo, entry.Name()), "link"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if digest != "sha256:"+entry.Name() {
			return nil, fmt.Errorf("revision %s links to %s", entry.Name(), digest)
		}
		m, err := s.readManifest(digest)
		if err != nil {
			return nil, fmt.Errorf("read manifest %s: %w", digest, err)
		}
		m.Repo, m.Digest, m.Pushed, m.linkTime = repo, digest, linkTime, linkTime
		m.Tags = tags[digest]
		for _, tag := range m.Tags {
			if tag.Pushed.After(m.Pushed) {
				m.Pushed = tag.Pushed
			}
		}
		manifests = append(manifests, m)
	}
	return manifests, nil
}

func (s Storage) readTags(repo string) (map[string][]Tag, error) {
	dir := filepath.Join(s.manifestDir(repo), "tags")
	entries, err := readDir(dir)
	if err != nil {
		return nil, err
	}
	tags := map[string][]Tag{}
	for _, entry := range entries {
		digest, pushed, err := readLink(filepath.Join(dir, entry.Name(), "current/link"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		tags[digest] = append(tags[digest], Tag{Name: entry.Name(), Pushed: pushed})
	}
	return tags, nil
}

func (s Storage) readManifest(digest string) (Manifest, error) {
	type descriptor struct {
		Digest string `json:"digest"`
	}
	var content struct {
		Config    *descriptor  `json:"config"`
		Layers    []descriptor `json:"layers"`
		Manifests []descriptor `json:"manifests"`
	}
	raw, err := os.ReadFile(s.blobPath(digest))
	if err != nil {
		return Manifest{}, err
	}
	if err := json.Unmarshal(raw, &content); err != nil {
		return Manifest{}, err
	}
	if content.Config == nil && content.Manifests == nil {
		return Manifest{}, errors.New("neither an image nor an index")
	}
	m := Manifest{Blobs: []string{digest}}
	if content.Config != nil {
		m.Config = content.Config.Digest
		m.Blobs = append(m.Blobs, m.Config)
	}
	for _, layer := range content.Layers {
		m.Blobs = append(m.Blobs, layer.Digest)
	}
	for _, child := range content.Manifests {
		m.Children = append(m.Children, child.Digest)
		m.Blobs = append(m.Blobs, child.Digest)
	}
	return m, nil
}

func readDir(dir string) ([]os.DirEntry, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return entries, err
}

func readLink(path string) (string, time.Time, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", time.Time{}, err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", time.Time{}, err
	}
	digest := strings.TrimSpace(string(raw))
	if !digestPattern.MatchString(digest) {
		return "", time.Time{}, fmt.Errorf("%s doesn't contain a digest", path)
	}
	return digest, info.ModTime(), nil
}

func (s Storage) Remove(m Manifest) (bool, error) {
	dir := s.revisionDir(m.Repo, m.Digest)
	_, linkTime, err := readLink(filepath.Join(dir, "link"))
	if err != nil {
		return false, err
	}
	if !linkTime.Equal(m.linkTime) {
		return false, nil
	}
	for _, tag := range m.Tags {
		tagDir := filepath.Join(s.manifestDir(m.Repo), "tags", tag.Name)
		current, _, err := readLink(filepath.Join(tagDir, "current/link"))
		if err != nil {
			return false, err
		}
		if current != m.Digest {
			continue
		}
		if err := os.RemoveAll(tagDir); err != nil {
			return false, err
		}
	}
	return true, os.RemoveAll(dir)
}

func (s Storage) RequestGC() error {
	return os.WriteFile(filepath.Join(s.Root, gcRequestFile), nil, 0o644)
}
