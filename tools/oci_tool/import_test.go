package main

import (
	"os"
	"path/filepath"
	"testing"

	v1 "github.com/google/go-containerregistry/pkg/v1"
	"github.com/google/go-containerregistry/pkg/v1/empty"
	"github.com/google/go-containerregistry/pkg/v1/layout"
	"github.com/google/go-containerregistry/pkg/v1/mutate"
	"github.com/google/go-containerregistry/pkg/v1/random"
	"github.com/stretchr/testify/require"
)

// writtenLayout writes a two-layer linux/amd64 image as a layout in a new
// directory, and returns the directory and the image.
func writtenLayout(t *testing.T) (string, v1.Image) {
	t.Helper()
	img, err := random.Image(2048, 2)
	require.NoError(t, err)
	cfg, err := img.ConfigFile()
	require.NoError(t, err)
	cfg.OS, cfg.Architecture = "linux", "amd64"
	img, err = mutate.ConfigFile(img, cfg)
	require.NoError(t, err)
	dir := filepath.Join(t.TempDir(), "layout")
	path, err := layout.Write(dir, empty.Index)
	require.NoError(t, err)
	require.NoError(t, path.AppendImage(img))
	return dir, img
}

// requireBlobsAreTheLayouts fails unless every layer of img in blobs is the
// same file as the layout's own blob, and not a second copy of it.
func requireBlobsAreTheLayouts(t *testing.T, img v1.Image, layoutDir, blobs string) {
	t.Helper()
	layers, err := img.Layers()
	require.NoError(t, err)
	require.Len(t, layers, 2)
	for _, layer := range layers {
		digest, err := layer.Digest()
		require.NoError(t, err)
		inLayout, err := os.Stat(filepath.Join(layoutDir, "blobs", "sha256", digest.Hex))
		require.NoError(t, err)
		imported, err := os.Stat(filepath.Join(blobs, digest.Hex))
		require.NoError(t, err)
		require.True(t, os.SameFile(inLayout, imported), "blob %s was copied, not linked", digest.Hex)
	}
}

func TestImport_LinksEachBlobToTheLayouts(t *testing.T) {
	// GIVEN an image written as a layout
	layoutDir, img := writtenLayout(t)
	out := t.TempDir()
	blobs := filepath.Join(out, "blobs")

	// WHEN it is imported as a base
	err := runImport([]string{"--layout", layoutDir, "--platform", "linux/amd64", "--base", filepath.Join(out, "base.json"), "--blobs", blobs})

	// THEN each layer's blob is the layout's own file, on disk once
	require.NoError(t, err)
	requireBlobsAreTheLayouts(t, img, layoutDir, blobs)
	require.FileExists(t, filepath.Join(out, "base.json"))
}

func TestImport_LinksTheBlobBehindASymlinkedLayout(t *testing.T) {
	// GIVEN a layout reached through a symlink, as a build action reaches a
	// source another rule built
	layoutDir, img := writtenLayout(t)
	out := t.TempDir()
	linked := filepath.Join(out, "layout")
	require.NoError(t, os.Symlink(layoutDir, linked))
	blobs := filepath.Join(out, "blobs")

	// WHEN it is imported through the symlink
	err := runImport([]string{"--layout", linked, "--platform", "linux/amd64", "--base", filepath.Join(out, "base.json"), "--blobs", blobs})

	// THEN each blob is still the layout's own file, not a link to a symlink
	require.NoError(t, err)
	requireBlobsAreTheLayouts(t, img, layoutDir, blobs)
}
