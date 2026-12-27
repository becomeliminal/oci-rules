package main

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/becomeliminal/oci-rules/tools/oci_tool/layer"
)

// kindContents is a rule entry that is not a layer.Entry itself: everything
// inside its source, a directory, placed under its path.
const kindContents layer.Kind = "contents"

// excludes is a layer's exclude patterns, and which of them have matched
// something in one of its directories.
type excludes struct {
	patterns []string
	matched  map[string]bool
}

// newExcludes checks the patterns. One starting with / is an image path; any
// other is a glob for a base name, so it can hold no /.
func newExcludes(patterns []string) (*excludes, error) {
	for _, pattern := range patterns {
		if strings.HasPrefix(pattern, "/") {
			continue
		}
		if pattern == "" || strings.Contains(pattern, "/") {
			return nil, fmt.Errorf("exclude %q is neither an absolute image path nor a glob for a base name", pattern)
		}
		if _, err := path.Match(pattern, ""); err != nil {
			return nil, fmt.Errorf("exclude %q: %w", pattern, err)
		}
	}
	return &excludes{patterns: patterns, matched: map[string]bool{}}, nil
}

// match reports whether any pattern leaves out the image path p. It tries
// every pattern, so that each one matching something is known to.
func (x *excludes) match(p string) (bool, error) {
	out := false
	for _, pattern := range x.patterns {
		matches := p == pattern || strings.HasPrefix(p, pattern+"/")
		if !strings.HasPrefix(pattern, "/") {
			var err error
			if matches, err = path.Match(pattern, path.Base(p)); err != nil {
				return false, fmt.Errorf("exclude %q: %w", pattern, err)
			}
		}
		if matches {
			x.matched[pattern] = true
			out = true
		}
	}
	return out, nil
}

// unmatched is an error naming the first pattern that has matched nothing.
func (x *excludes) unmatched() error {
	for _, pattern := range x.patterns {
		if !x.matched[pattern] {
			return fmt.Errorf("exclude %q matches nothing in the layer's dirs; remove it", pattern)
		}
	}
	return nil
}

// contentsEntries is everything inside the directory source, under e's path
// and owned as e is, but for what exclude leaves out. A file is 0755 if any
// executable bit is set on it and 0644 otherwise, whatever the rest of its
// mode; a directory is 0755, an empty one included. A symlink is kept as one,
// its target as written. Anything else is refused, naming it.
func contentsEntries(e ruleEntry, source string, exclude *excludes) ([]layer.Entry, error) {
	info, err := os.Lstat(source)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("source %s is not a directory", source)
	}
	prefix := e.Path
	if prefix == "/" {
		prefix = ""
	}

	var entries []layer.Entry
	empty := true
	// The directory exclude last left out, with a trailing /: what is inside
	// it is left out too. A walk visits all of it before anything else.
	leftOut := ""
	err = filepath.WalkDir(source, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if name == source {
			return nil
		}
		empty = false
		rel, err := filepath.Rel(source, name)
		if err != nil {
			return err
		}
		p := prefix + "/" + filepath.ToSlash(rel)
		excluded, err := exclude.match(p)
		if err != nil {
			return err
		}
		if leftOut != "" && strings.HasPrefix(p, leftOut) {
			return nil
		}
		if excluded {
			if d.IsDir() {
				leftOut = p + "/"
			}
			return nil
		}
		entry := layer.Entry{Path: p, UID: e.UID, GID: e.GID}
		switch d.Type() {
		case fs.ModeDir:
			entry.Kind = layer.KindDir
		case fs.ModeSymlink:
			target, err := os.Readlink(name)
			if err != nil {
				return err
			}
			// As a tarball's: an absolute target resolves against the image's
			// own root, and a relative one must stay inside it.
			if !strings.HasPrefix(target, "/") && climbs(path.Dir(p), target) {
				return fmt.Errorf("%s links to %s, which climbs above the image root", p, target)
			}
			entry.Kind = layer.KindSymlink
			entry.Target = target
		case 0:
			info, err := d.Info()
			if err != nil {
				return err
			}
			mode := int64(0o644)
			if info.Mode().Perm()&0o111 != 0 {
				mode = 0o755
			}
			entry.Kind = layer.KindFile
			entry.Source = name
			entry.Mode = &mode
		default:
			return fmt.Errorf("%s is neither a file, a directory nor a symlink (%s); a layer holds nothing else", p, d.Type())
		}
		entries = append(entries, entry)
		return nil
	})
	if err != nil {
		return nil, err
	}
	if empty {
		return nil, fmt.Errorf("source %s is an empty directory", source)
	}
	if len(entries) == 0 {
		return nil, fmt.Errorf("exclude leaves out everything in source %s", source)
	}
	return entries, nil
}
