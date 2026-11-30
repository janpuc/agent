// Package view reads live aether data for the cockpit: projects, tasks, chat turns,
// attention files, schedules and usage. Every projection uses typed field allowlists.
// File reads walk from / by descriptor and refuse every symlink component, and credential
// sources are excluded. Output is redacted before serialisation.
package view

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Anchor is a root directory that all reads stay inside. Every read opens the root and then
// each component of the relative path with openat and O_NOFOLLOW, so no component of the root
// or the path can be a symlink and nothing checked is reopened by name.
type Anchor struct {
	root string
}

// NewAnchor checks that root is a clean absolute path that opens as a directory without a
// symlink component.
func NewAnchor(root string) (Anchor, error) {
	if !filepath.IsAbs(root) || filepath.Clean(root) != root {
		return Anchor{}, errors.New("anchor must be a clean absolute path")
	}
	dir, err := openPinned(root, "", true, false)
	if err != nil {
		return Anchor{}, err
	}
	dir.Close()
	return Anchor{root: root}, nil
}

// splitRelative validates a relative path: no leading separator, backslash or NUL, and no
// empty, ".", ".." or (unless allowHidden) dot-prefixed component.
func splitRelative(relative string, allowHidden bool) ([]string, error) {
	if relative == "" {
		return nil, nil
	}
	if strings.ContainsAny(relative, "\\\x00") {
		return nil, errors.New("path escape attempt")
	}
	parts := strings.Split(relative, "/")
	for _, part := range parts {
		switch {
		case part == "" || part == "." || part == "..":
			return nil, errors.New("path escape attempt")
		case strings.HasPrefix(part, ".") && !allowHidden:
			return nil, errors.New("hidden file excluded")
		}
	}
	return parts, nil
}

// openRegular opens a pinned regular file under the anchor and returns the handle and stat.
func (a Anchor) openRegular(relative string) (*os.File, fs.FileInfo, error) {
	if relative == "" {
		return nil, nil, errors.New("empty path")
	}
	file, err := a.open(relative, false)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, errors.New("not a regular file")
	}
	return file, info, nil
}

// openRegularFixed opens a fixed absolute regular file pinned from / and returns handle and stat.
func openRegularFixed(path string) (*os.File, fs.FileInfo, error) {
	file, err := openFixed(path)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, errors.New("not a regular file")
	}
	return file, info, nil
}

// pinnedDir holds an open directory handle pinned from / with O_NOFOLLOW so loops over many
// files in the same directory open each child with one openat(O_NOFOLLOW) instead of re-walking /.
type pinnedDir struct {
	file *os.File
	path string
}

func openPinnedDir(absPath string, allowHidden bool) (*pinnedDir, error) {
	if !filepath.IsAbs(absPath) || filepath.Clean(absPath) != absPath {
		return nil, errors.New("path must be clean and absolute")
	}
	dir, err := openPinned("/", strings.TrimPrefix(absPath, "/"), true, allowHidden)
	if err != nil {
		return nil, err
	}
	return &pinnedDir{file: dir, path: absPath}, nil
}

func (d *pinnedDir) Close() error {
	if d == nil || d.file == nil {
		return nil
	}
	return d.file.Close()
}

func (d *pinnedDir) openDir(relative string, allowHidden bool) (*pinnedDir, error) {
	sub, err := openPinnedAt(d.file, d.path, relative, true, allowHidden)
	if err != nil {
		return nil, err
	}
	return &pinnedDir{file: sub, path: filepath.Join(d.path, relative)}, nil
}

func (d *pinnedDir) openRegular(relative string, allowHidden bool) (*os.File, fs.FileInfo, error) {
	if relative == "" {
		return nil, nil, errors.New("empty path")
	}
	file, err := openPinnedAt(d.file, d.path, relative, false, allowHidden)
	if err != nil {
		return nil, nil, err
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		file.Close()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, errors.New("not a regular file")
	}
	return file, info, nil
}

func (d *pinnedDir) readDir(allowHidden bool) ([]fs.DirEntry, error) {
	entries, err := d.file.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	if allowHidden {
		return entries, nil
	}
	kept := make([]fs.DirEntry, 0, len(entries))
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		kept = append(kept, entry)
	}
	return kept, nil
}

func (d *pinnedDir) stat() (fs.FileInfo, error) {
	return d.file.Stat()
}

// ReadFile reads a regular text file under the anchor, capped at maxBytes. It refuses
// symlinks, hidden components, escapes, directories and non-regular files.
func (a Anchor) ReadFile(relative string, maxBytes int64) ([]byte, error) {
	if relative == "" {
		return nil, errors.New("empty path")
	}
	file, err := a.open(relative, false)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readRegular(file, maxBytes)
}

func (a Anchor) open(relative string, dir bool) (*os.File, error) {
	if a.root == "" {
		return nil, errors.New("anchor is not set")
	}
	return openPinned(a.root, relative, dir, false)
}

// ReadDir lists the non-hidden entries of a directory under the anchor.
func (a Anchor) ReadDir(relative string) ([]fs.DirEntry, error) {
	dir, err := a.open(relative, true)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return nil, err
	}
	kept := make([]fs.DirEntry, 0, len(entries))
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".") {
			continue
		}
		kept = append(kept, entry)
	}
	return kept, nil
}

// ReadDirFixed lists entries of a fixed absolute directory path, walking from / without
// following any symlink component. Hidden directory components are allowed for internal paths
// such as .agent/messages; caller validates filenames.
func ReadDirFixed(path string) ([]fs.DirEntry, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("path must be clean and absolute")
	}
	dir, err := openPinned("/", strings.TrimPrefix(path, "/"), true, true)
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	return dir.ReadDir(-1)
}

// OpenRegularFile reads a fixed absolute path, walking it from / without following any
// symlink component. Hidden components are allowed, since these are internal paths such as
// ~/.pi/agent/usage.json, never paths from a request.
func OpenRegularFile(path string, maxBytes int64) ([]byte, error) {
	file, err := openFixed(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return readRegular(file, maxBytes)
}

// openFixed opens a fixed absolute path for reading as a regular file, pinned like an Anchor.
func openFixed(path string) (*os.File, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return nil, errors.New("path must be clean and absolute")
	}
	return openPinned("/", strings.TrimPrefix(path, "/"), false, true)
}

// readRegular checks the open handle is a regular file under maxBytes and reads it.
func readRegular(file *os.File, maxBytes int64) ([]byte, error) {
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("not a regular file")
	}
	if info.Size() > maxBytes {
		return nil, errors.New("file too large")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > maxBytes {
		return nil, errors.New("file too large")
	}
	return data, nil
}

// IsMarkdown reports whether a filename has a .md extension.
func IsMarkdown(name string) bool {
	return strings.HasSuffix(name, ".md")
}

// ReadMarkdown reads a markdown file under the anchor, capped at 128 KiB.
func (a Anchor) ReadMarkdown(relative string) (string, error) {
	const maxMarkdown = 128 << 10
	data, err := a.ReadFile(relative, maxMarkdown)
	if err != nil {
		return "", err
	}
	return string(data), nil
}
