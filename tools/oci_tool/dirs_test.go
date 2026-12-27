package main

import (
	"archive/tar"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/becomeliminal/oci-rules/tools/oci_tool/layer"
)

// writeFile writes a file under dir, and its parents, with exactly the mode
// given, whatever the umask.
func writeFile(t *testing.T, dir, name string, mode os.FileMode) {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o755))
	require.NoError(t, os.WriteFile(p, []byte(name), 0o600))
	require.NoError(t, os.Chmod(p, mode))
}

func noExcludes(t *testing.T) *excludes {
	t.Helper()
	exclude, err := newExcludes(nil)
	require.NoError(t, err)
	return exclude
}

// paths is each entry's path.
func paths(entries []layer.Entry) []string {
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		out = append(out, e.Path)
	}
	return out
}

func TestContentsEntries_PlacesEverythingInTheDirectoryWithFixedModesAndOneOwner(t *testing.T) {
	// GIVEN a directory of files with modes a umask, a read-only output and a
	// setuid bit leave, symlinks of every kind a layer keeps, an empty
	// directory, and a directory only its owner may read
	src := filepath.Join(t.TempDir(), "toolkit")
	writeFile(t, src, "bin/cc", 0o555)
	writeFile(t, src, "bin/group", 0o410)
	writeFile(t, src, "bin/ld", 0o700)
	writeFile(t, src, "bin/su", 0o755|os.ModeSetuid)
	writeFile(t, src, "lib/a b.txt", 0o664)
	require.NoError(t, os.Mkdir(filepath.Join(src, "empty"), 0o700))
	require.NoError(t, os.Symlink("cc", filepath.Join(src, "bin/gcc")))
	require.NoError(t, os.Symlink("nowhere", filepath.Join(src, "dangling")))
	require.NoError(t, os.Symlink("/etc/toolkit", filepath.Join(src, "etc")))
	require.NoError(t, os.Symlink("lib", filepath.Join(src, "lib64")))

	// WHEN its entries are read
	entries, err := contentsEntries(ruleEntry{Path: "/opt/toolkit", UID: 7, GID: 8}, src, noExcludes(t))

	// THEN its contents, not its own name, are under the path: files 0755 or
	// 0644, directories with the layer's default, symlinks as written and not
	// followed, and all of it with the one owner
	require.NoError(t, err)
	require.Equal(t, []layer.Entry{
		{Path: "/opt/toolkit/bin", Kind: layer.KindDir, UID: 7, GID: 8},
		{Path: "/opt/toolkit/bin/cc", Kind: layer.KindFile, Source: filepath.Join(src, "bin/cc"), Mode: modeOf(0o755), UID: 7, GID: 8},
		{Path: "/opt/toolkit/bin/gcc", Kind: layer.KindSymlink, Target: "cc", UID: 7, GID: 8},
		{Path: "/opt/toolkit/bin/group", Kind: layer.KindFile, Source: filepath.Join(src, "bin/group"), Mode: modeOf(0o755), UID: 7, GID: 8},
		{Path: "/opt/toolkit/bin/ld", Kind: layer.KindFile, Source: filepath.Join(src, "bin/ld"), Mode: modeOf(0o755), UID: 7, GID: 8},
		{Path: "/opt/toolkit/bin/su", Kind: layer.KindFile, Source: filepath.Join(src, "bin/su"), Mode: modeOf(0o755), UID: 7, GID: 8},
		{Path: "/opt/toolkit/dangling", Kind: layer.KindSymlink, Target: "nowhere", UID: 7, GID: 8},
		{Path: "/opt/toolkit/empty", Kind: layer.KindDir, UID: 7, GID: 8},
		{Path: "/opt/toolkit/etc", Kind: layer.KindSymlink, Target: "/etc/toolkit", UID: 7, GID: 8},
		{Path: "/opt/toolkit/lib", Kind: layer.KindDir, UID: 7, GID: 8},
		{Path: "/opt/toolkit/lib/a b.txt", Kind: layer.KindFile, Source: filepath.Join(src, "lib/a b.txt"), Mode: modeOf(0o644), UID: 7, GID: 8},
		{Path: "/opt/toolkit/lib64", Kind: layer.KindSymlink, Target: "lib", UID: 7, GID: 8},
	}, entries)
}

func TestContentsEntries_TakesAWholeFilesystemAtTheRoot(t *testing.T) {
	// GIVEN a directory laid out as a filesystem
	src := t.TempDir()
	writeFile(t, src, "etc/motd", 0o644)

	// WHEN it is placed at /
	entries, err := contentsEntries(ruleEntry{Path: "/"}, src, noExcludes(t))

	// THEN each path is the image's own
	require.NoError(t, err)
	require.Equal(t, []string{"/etc", "/etc/motd"}, paths(entries))
}

func TestContentsEntries_RefusesWhatALayerCannotHold(t *testing.T) {
	for _, tc := range []struct {
		name string
		lay  func(t *testing.T, src string)
		want string
	}{
		{"a FIFO", func(t *testing.T, src string) {
			require.NoError(t, os.Mkdir(src, 0o755))
			require.NoError(t, syscall.Mkfifo(filepath.Join(src, "pipe"), 0o644))
		}, "/opt/pipe is neither a file, a directory nor a symlink"},
		{"a relative symlink that climbs above the image root", func(t *testing.T, src string) {
			require.NoError(t, os.Mkdir(src, 0o755))
			require.NoError(t, os.Symlink("../../etc/shadow", filepath.Join(src, "link")))
		}, "/opt/link links to ../../etc/shadow, which climbs above the image root"},
		{"an empty directory", func(t *testing.T, src string) {
			require.NoError(t, os.Mkdir(src, 0o755))
		}, "is an empty directory"},
		{"a file", func(t *testing.T, src string) {
			require.NoError(t, os.WriteFile(src, []byte("x"), 0o644))
		}, "is not a directory"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// GIVEN a source holding it
			src := filepath.Join(t.TempDir(), "src")
			tc.lay(t, src)

			// WHEN its entries are read for a layer
			_, err := contentsEntries(ruleEntry{Path: "/opt"}, src, noExcludes(t))

			// THEN it is refused, naming why
			require.Error(t, err)
			require.Contains(t, err.Error(), tc.want)
		})
	}
}

func TestContentsEntries_ExcludeLeavesOutPathsAndNames(t *testing.T) {
	// GIVEN a directory, and patterns for a path in it, whose name begins
	// another's, for a file name and for a directory name
	src := t.TempDir()
	for _, name := range []string{"lib/a.so", "lib/a_static.a", "lib64/b_static.a", "lib64/c.so", "pkg/__pycache__/m.pyc", "pkg/m.py"} {
		writeFile(t, src, name, 0o644)
	}
	require.NoError(t, os.Symlink("../../out", filepath.Join(src, "lib64/climbs")))
	exclude, err := newExcludes([]string{"/t/lib64", "*_static.a", "__pycache__"})
	require.NoError(t, err)

	// WHEN its entries are read
	entries, err := contentsEntries(ruleEntry{Path: "/t"}, src, exclude)

	// THEN each match is left out, with everything under it, and nothing is
	// asked of what is left out
	require.NoError(t, err)
	require.Equal(t, []string{"/t/lib", "/t/lib/a.so", "/t/pkg", "/t/pkg/m.py"}, paths(entries))
	require.NoError(t, exclude.unmatched())
}

func TestContentsEntries_APathExcludeIsNotAPrefixOfANameNorAGlob(t *testing.T) {
	// GIVEN two directories, one's name beginning the other's
	src := t.TempDir()
	writeFile(t, src, "lib/a", 0o644)
	writeFile(t, src, "lib64/b", 0o644)
	exclude, err := newExcludes([]string{"/t/lib", "/t/lib*"})
	require.NoError(t, err)

	// WHEN the shorter is left out by path
	entries, err := contentsEntries(ruleEntry{Path: "/t"}, src, exclude)

	// THEN the other stays, and a path with a * matches nothing
	require.NoError(t, err)
	require.Equal(t, []string{"/t/lib64", "/t/lib64/b"}, paths(entries))
	require.ErrorContains(t, exclude.unmatched(), `exclude "/t/lib*" matches nothing`)
}

func TestContentsEntries_AnExcludeMatchingOnlyInsideAnotherIsNotStale(t *testing.T) {
	// GIVEN a pattern whose only match is inside a path left out
	src := t.TempDir()
	writeFile(t, src, "lib/a.a", 0o644)
	writeFile(t, src, "run", 0o755)
	exclude, err := newExcludes([]string{"/t/lib", "*.a"})
	require.NoError(t, err)

	// WHEN the entries are read
	_, err = contentsEntries(ruleEntry{Path: "/t"}, src, exclude)

	// THEN both patterns count as matching, in whichever order
	require.NoError(t, err)
	require.NoError(t, exclude.unmatched())
}

func TestContentsEntries_RefusesToExcludeEverything(t *testing.T) {
	// GIVEN a pattern matching all a directory holds
	src := t.TempDir()
	writeFile(t, src, "a", 0o644)
	exclude, err := newExcludes([]string{"/t"})
	require.NoError(t, err)

	// WHEN its entries are read
	_, err = contentsEntries(ruleEntry{Path: "/t"}, src, exclude)

	// THEN it is refused, as an empty source is
	require.ErrorContains(t, err, "exclude leaves out everything")
}

func TestNewExcludes_RefusesAPatternThatCouldNeverMatch(t *testing.T) {
	for _, pattern := range []string{"", "lib/a.so", "[a"} {
		// WHEN the pattern is read
		_, err := newExcludes([]string{pattern})

		// THEN it is refused, naming it
		require.ErrorContains(t, err, `exclude "`+pattern+`"`)
	}
}

// layerNames builds a layer with runLayer, from a spec whose source groups are
// the paths in sources, and returns its tar entry names.
func layerNames(t *testing.T, spec ruleSpec, sources map[string]string) ([]string, error) {
	t.Helper()
	for group, source := range sources {
		t.Setenv("SRCS_"+strings.ToUpper(group), source)
	}
	out := t.TempDir()
	encoded, err := json.Marshal(spec)
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filepath.Join(out, "spec.json"), encoded, 0o644))
	blob := filepath.Join(out, "blob")
	if err := runLayer([]string{"--spec", filepath.Join(out, "spec.json"), "--blob", blob, "--meta", filepath.Join(out, "meta")}); err != nil {
		return nil, err
	}
	f, err := os.Open(blob)
	require.NoError(t, err)
	defer f.Close()
	zr, err := gzip.NewReader(f)
	require.NoError(t, err)
	var names []string
	tr := tar.NewReader(zr)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return names, nil
		}
		require.NoError(t, err)
		names = append(names, hdr.Name)
	}
}

func TestRunLayer_TwoDirectoriesShareADirectoryButNotAFile(t *testing.T) {
	// GIVEN two directories that both hold lib/, with a file each
	a, b := t.TempDir(), t.TempDir()
	writeFile(t, a, "lib/a", 0o644)
	writeFile(t, b, "lib/b", 0o644)
	spec := ruleSpec{Entries: []ruleEntry{
		{Path: "/", Kind: kindContents, Source: "d0"},
		{Path: "/", Kind: kindContents, Source: "d1"},
	}}
	sources := map[string]string{"d0": a, "d1": b}

	// WHEN a layer is built from both
	names, err := layerNames(t, spec, sources)

	// THEN lib/ is in it once
	require.NoError(t, err)
	require.Equal(t, []string{"lib/", "lib/a", "lib/b"}, names)

	// AND WHEN both hold one file
	writeFile(t, b, "lib/a", 0o644)
	_, err = layerNames(t, spec, sources)

	// THEN it is refused as declared twice
	require.ErrorContains(t, err, "/lib/a is declared twice")
}

func TestRunLayer_RefusesAFileThatADirectoryAlsoHolds(t *testing.T) {
	// GIVEN a directory and a declared file with one path
	src := t.TempDir()
	writeFile(t, src, "motd", 0o644)

	// WHEN a layer is built from both
	_, err := layerNames(t, ruleSpec{Entries: []ruleEntry{
		{Path: "/etc/motd", Kind: layer.KindFile, Source: "f0"},
		{Path: "/etc", Kind: kindContents, Source: "d0"},
	}}, map[string]string{"f0": filepath.Join(src, "motd"), "d0": src})

	// THEN it is refused
	require.ErrorContains(t, err, "/etc/motd is declared twice")
}

func TestRunLayer_AnExcludeMayMatchInAnyDirectoryButMustMatchInOne(t *testing.T) {
	// GIVEN two directories, only the second holding a .a file
	a, b := t.TempDir(), t.TempDir()
	writeFile(t, a, "a.so", 0o644)
	writeFile(t, b, "b.a", 0o644)
	writeFile(t, b, "b.so", 0o644)
	entries := []ruleEntry{
		{Path: "/a", Kind: kindContents, Source: "d0"},
		{Path: "/b", Kind: kindContents, Source: "d1"},
	}
	sources := map[string]string{"d0": a, "d1": b}

	// WHEN .a files are left out
	names, err := layerNames(t, ruleSpec{Entries: entries, Exclude: []string{"*.a"}}, sources)

	// THEN the layer is built without them
	require.NoError(t, err)
	require.Equal(t, []string{"a/", "a/a.so", "b/", "b/b.so"}, names)

	// AND WHEN a pattern matches in neither
	_, err = layerNames(t, ruleSpec{Entries: entries, Exclude: []string{"*.a", "*.la"}}, sources)

	// THEN the build fails, naming it
	require.ErrorContains(t, err, `exclude "*.la" matches nothing`)
}

func TestRunLayer_RefusesABinaryInADirectoryBuiltForAnotherPlatform(t *testing.T) {
	// GIVEN a directory holding a linux/arm64 executable
	src := t.TempDir()
	elf := make([]byte, 64)
	copy(elf, "\x7fELF\x02\x01\x01")
	elf[16], elf[18] = 2, 0xb7 // ET_EXEC, EM_AARCH64
	require.NoError(t, os.WriteFile(filepath.Join(src, "tool"), elf, 0o755))

	// WHEN a linux/amd64 layer is built from it
	_, err := layerNames(t, ruleSpec{
		Entries:  []ruleEntry{{Path: "/opt", Kind: kindContents, Source: "d0"}},
		Platform: "linux/amd64",
	}, map[string]string{"d0": src})

	// THEN it is refused, naming the executable
	require.ErrorContains(t, err, "/opt/tool is built for linux/arm64")
}
