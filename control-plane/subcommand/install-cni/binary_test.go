// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package installcni

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/stretchr/testify/require"

	"github.com/hashicorp/consul-k8s/control-plane/cni/nftlock"
)

func TestCopyFile(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name        string
		srcFile     func() string // use any file
		dir         func() string
		expectedErr func(string, string) error
	}{
		{
			name: "source file does not exist",
			srcFile: func() string {
				return "doesnotexist"
			},
			dir: func() string {
				return ""
			},
			expectedErr: func(srcFile, _ string) error {
				return &os.PathError{Op: "stat", Path: srcFile, Err: syscall.ENOENT}
			},
		},
		{
			name: "destination directory does not exist",
			srcFile: func() string {
				return "testdata/10-kindnet.conflist" // any file will do
			},
			dir: func() string {
				return ""
			},
			expectedErr: func(_, destDir string) error {
				return &os.PathError{Op: "stat", Path: destDir, Err: syscall.ENOENT}
			},
		},
		{
			name: "destination is not a directory",
			srcFile: func() string {
				return "testdata/10-kindnet.conflist" // any file wil do
			},
			dir: func() string {
				return "testdata/10-kindnet.conflist"
			},

			expectedErr: func(_, destDir string) error {
				return fmt.Errorf("destination directory %s is not a directory", destDir)
			},
		},
		{
			name: "destination directory does not have write permissions",
			srcFile: func() string {
				return "testdata/10-kindnet.conflist"
			}, // any file wil do
			dir: func() string {
				tempDir := t.TempDir()
				os.Chmod(tempDir, 0555)
				return tempDir
			},
			expectedErr: func(_, destDir string) error {
				return fmt.Errorf("cannot write to destination directory %s", destDir)
			},
		},
		{
			name: "cannot read source file",
			srcFile: func() string {
				tempDir := t.TempDir()
				err := copyFile("testdata/10-kindnet.conflist", tempDir)
				require.NoError(t, err)
				filepath := filepath.Join(tempDir, "10-kindnet.conflist")
				os.Chmod(filepath, 0111)
				return filepath
			},
			dir: func() string {
				tempDir := t.TempDir()
				return tempDir
			},
			expectedErr: func(srcFile, _ string) error {
				return fmt.Errorf("could not read %s file", srcFile)
			},
		},
		{
			name: "copy file to dest directory",
			srcFile: func() string {
				return "testdata/10-kindnet.conflist"
			},
			dir: func() string {
				tempDir := t.TempDir()
				return tempDir
			},
			expectedErr: func(_, _ string) error {
				return nil
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			destDir := c.dir()
			srcFile := c.srcFile()
			actualErr := copyFile(srcFile, destDir)

			expErr := c.expectedErr(srcFile, destDir)

			require.Equal(t, expErr, actualErr)
		})
	}
}

func TestRemoveFile(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		srcFile func() string // use any file
	}{
		{
			name: "source file does not exist, nothing to remove, no error",
			srcFile: func() string {
				return "doesnotexist"
			},
		},
		{
			name: "can remove file",
			srcFile: func() string {
				tempDir := t.TempDir()
				err := copyFile("testdata/10-kindnet.conflist", tempDir)
				require.NoError(t, err)
				filepath := filepath.Join(tempDir, "10-kindnet.conflist")
				return filepath
			},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := removeFile(c.srcFile())
			require.NoError(t, err)
		})
	}
}

// writeTestNftBundle creates a bundle laid out like the one produced by bundle-nft.sh.
func writeTestNftBundle(t *testing.T, dir, nftContent string) {
	t.Helper()
	require.NoError(t, os.MkdirAll(filepath.Join(dir, "lib"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "ld.so"), []byte("loader"), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "nft"), []byte(nftContent), 0o755))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "lib", "libnftables.so.1"), []byte("lib"), 0o644))
}

func bundleVersions(t *testing.T, dir string) []string {
	t.Helper()
	versions, err := filepath.Glob(filepath.Join(dir, nftBundleVersionPrefix+"*"))
	require.NoError(t, err)
	for i := range versions {
		versions[i] = filepath.Base(versions[i])
	}
	return versions
}

func TestInstallNftBundle(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	writeTestNftBundle(t, src, "v1")

	require.NoError(t, installNftBundle(src, dest))

	link := filepath.Join(dest, consulNftName)
	target, err := os.Readlink(link)
	require.NoError(t, err)
	require.Equal(t, []string{target}, bundleVersions(t, dest))
	require.False(t, filepath.IsAbs(target), "symlink target should be relative")

	for name, perm := range map[string]os.FileMode{"ld.so": 0o755, "nft": 0o755, "lib/libnftables.so.1": 0o644} {
		info, err := os.Stat(filepath.Join(link, name))
		require.NoError(t, err, name)
		require.Equal(t, perm, info.Mode().Perm(), name)
	}
	content, err := os.ReadFile(filepath.Join(link, "nft"))
	require.NoError(t, err)
	require.Equal(t, "v1", string(content))

	// No temporary files are left behind.
	leftovers, err := filepath.Glob(filepath.Join(dest, nftBundleTempPrefix+"*"))
	require.NoError(t, err)
	require.Empty(t, leftovers)
}

func TestInstallNftBundle_Idempotent(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	writeTestNftBundle(t, src, "v1")

	require.NoError(t, installNftBundle(src, dest))
	first, err := os.Readlink(filepath.Join(dest, consulNftName))
	require.NoError(t, err)
	require.NoError(t, installNftBundle(src, dest))
	second, err := os.Readlink(filepath.Join(dest, consulNftName))
	require.NoError(t, err)

	require.Equal(t, first, second)
	require.Equal(t, []string{first}, bundleVersions(t, dest))
}

func TestInstallNftBundle_UpgradeKeepsPreviousVersion(t *testing.T) {
	dest := t.TempDir()
	link := filepath.Join(dest, consulNftName)
	var targets []string
	for _, v := range []string{"v1", "v2", "v3"} {
		src := t.TempDir()
		writeTestNftBundle(t, src, v)
		require.NoError(t, installNftBundle(src, dest))
		target, err := os.Readlink(link)
		require.NoError(t, err)
		targets = append(targets, target)

		content, err := os.ReadFile(filepath.Join(link, "nft"))
		require.NoError(t, err)
		require.Equal(t, v, string(content))
	}

	// v1 is pruned, v2 is kept as the previous version for in-flight plugin invocations.
	require.ElementsMatch(t, []string{targets[1], targets[2]}, bundleVersions(t, dest))
}

func TestInstallNftBundle_ReinstallKeepsPreviousVersion(t *testing.T) {
	dest := t.TempDir()
	v1, v2 := t.TempDir(), t.TempDir()
	writeTestNftBundle(t, v1, "v1")
	writeTestNftBundle(t, v2, "v2")

	require.NoError(t, installNftBundle(v1, dest))
	require.NoError(t, installNftBundle(v2, dest))
	before := bundleVersions(t, dest)
	require.Len(t, before, 2)

	// Installing the current version again must not prune the previous one (v1 -> v2 -> v2).
	require.NoError(t, installNftBundle(v2, dest))
	require.ElementsMatch(t, before, bundleVersions(t, dest))
	content, err := os.ReadFile(filepath.Join(dest, consulNftName, "nft"))
	require.NoError(t, err)
	require.Equal(t, "v2", string(content))
}

func TestInstallNftBundle_WaitsForPlugin(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	writeTestNftBundle(t, src, "v1")
	require.NoError(t, installNftBundle(src, dest))

	// A plugin invocation holds the shared lock while it runs nft.
	release, err := nftlock.Shared(dest, time.Second)
	require.NoError(t, err)
	done := make(chan error, 1)
	go func() { done <- removeNftBundle(dest) }()
	select {
	case <-done:
		t.Fatal("bundle removed while a plugin invocation was using it")
	case <-time.After(100 * time.Millisecond):
	}
	_, err = os.Stat(filepath.Join(dest, consulNftName, "nft"))
	require.NoError(t, err)

	release()
	require.NoError(t, <-done)
	_, err = os.Lstat(filepath.Join(dest, consulNftName))
	require.True(t, os.IsNotExist(err))
}

func TestInstallNftBundle_ReplacesNonSymlink(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	writeTestNftBundle(t, src, "v1")
	require.NoError(t, os.WriteFile(filepath.Join(dest, consulNftName), []byte("stale file"), 0o755))

	require.NoError(t, installNftBundle(src, dest))
	info, err := os.Lstat(filepath.Join(dest, consulNftName))
	require.NoError(t, err)
	require.NotZero(t, info.Mode()&os.ModeSymlink)
}

func TestInstallNftBundle_RejectsUnsupportedFiles(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	writeTestNftBundle(t, src, "v1")
	require.NoError(t, os.Symlink("nft", filepath.Join(src, "link")))

	require.ErrorContains(t, installNftBundle(src, dest), "unsupported file type")
	_, err := os.Lstat(filepath.Join(dest, consulNftName))
	require.True(t, os.IsNotExist(err))
}

func TestRemoveNftBundle(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	writeTestNftBundle(t, src, "v1")
	require.NoError(t, installNftBundle(src, dest))
	other := filepath.Join(dest, "other-plugin")
	require.NoError(t, os.WriteFile(other, []byte("x"), 0o755))

	require.NoError(t, removeNftBundle(dest))

	_, err := os.Lstat(filepath.Join(dest, consulNftName))
	require.True(t, os.IsNotExist(err))
	require.Empty(t, bundleVersions(t, dest))
	_, err = os.Stat(other)
	require.NoError(t, err, "unrelated files must not be removed")
	_, err = os.Stat(filepath.Join(dest, nftlock.FileName))
	require.True(t, os.IsNotExist(err), "lock file must be removed")

	// Removing again is a no-op.
	require.NoError(t, removeNftBundle(dest))
	_, err = os.Stat(filepath.Join(dest, nftlock.FileName))
	require.True(t, os.IsNotExist(err))

	// So is removing from a directory that does not exist.
	require.NoError(t, removeNftBundle(filepath.Join(dest, "missing")))
}

func TestCommand_InstallNftBundleMissingSource(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	cmd := &Command{flagCNIBinSourceDir: src, logger: hclog.NewNullLogger()}

	require.NoError(t, cmd.installNftBundle(dest))

	_, err := os.Lstat(filepath.Join(dest, consulNftName))
	require.True(t, os.IsNotExist(err))
}

func TestCommand_InstallNftBundleError(t *testing.T) {
	src := t.TempDir()
	writeTestNftBundle(t, filepath.Join(src, consulNftName), "v1")
	cmd := &Command{flagCNIBinSourceDir: src, logger: hclog.NewNullLogger()}

	// Run fails before enabling the plugin when the bundle cannot be installed.
	require.Error(t, cmd.installNftBundle(filepath.Join(t.TempDir(), "missing")))
}

func TestCommand_InstallNftBundle(t *testing.T) {
	src, dest := t.TempDir(), t.TempDir()
	writeTestNftBundle(t, filepath.Join(src, consulNftName), "v1")
	cmd := &Command{flagCNIBinSourceDir: src, logger: hclog.NewNullLogger()}

	require.NoError(t, cmd.installNftBundle(dest))
	content, err := os.ReadFile(filepath.Join(dest, consulNftName, "nft"))
	require.NoError(t, err)
	require.Equal(t, "v1", string(content))
}

func TestCommand_SyncNftBundle(t *testing.T) {
	t.Run("installs the bundle when enabled", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, filepath.Join(src, consulNftName), "v1")
		cmd := &Command{flagCNIBinSourceDir: src, flagInstallNftBundle: true, logger: hclog.NewNullLogger()}

		require.NoError(t, cmd.syncNftBundle(dest))
		content, err := os.ReadFile(filepath.Join(dest, consulNftName, "nft"))
		require.NoError(t, err)
		require.Equal(t, "v1", string(content))
	})

	t.Run("does not touch the node when disabled and no bundle is installed", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, filepath.Join(src, consulNftName), "v1")
		cmd := &Command{flagCNIBinSourceDir: src, logger: hclog.NewNullLogger()}

		require.NoError(t, cmd.syncNftBundle(dest))
		entries, err := os.ReadDir(dest)
		require.NoError(t, err)
		require.Empty(t, entries, "nothing must be written to the CNI bin dir")
	})

	t.Run("removes a previously installed bundle when disabled", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, filepath.Join(src, consulNftName), "v1")
		enabled := &Command{flagCNIBinSourceDir: src, flagInstallNftBundle: true, logger: hclog.NewNullLogger()}
		require.NoError(t, enabled.syncNftBundle(dest))

		disabled := &Command{flagCNIBinSourceDir: src, logger: hclog.NewNullLogger()}
		require.NoError(t, disabled.syncNftBundle(dest))
		entries, err := os.ReadDir(dest)
		require.NoError(t, err)
		require.Empty(t, entries, "bundle, versions and lock file must be removed")
	})
}

// chmodForTest changes the mode of path and restores a writable mode when the test ends, so that the temp
// dir can be removed. Permission checks do not apply to root, so the test is skipped when run as root.
func chmodForTest(t *testing.T, path string, mode os.FileMode) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("permission checks do not apply to root")
	}
	require.NoError(t, os.Chmod(path, mode))
	t.Cleanup(func() { _ = os.Chmod(path, 0o755) })
}

func TestInstallNftBundle_Errors(t *testing.T) {
	t.Run("temp dir cannot be created", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		require.NoError(t, os.WriteFile(filepath.Join(dest, nftlock.FileName), nil, 0o644))
		chmodForTest(t, dest, 0o555)

		require.ErrorContains(t, installNftBundle(src, dest), "could not create temp dir")
	})

	t.Run("bundle cannot be copied", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		// The copy of lib keeps the read-only mode, so its files cannot be created.
		chmodForTest(t, filepath.Join(src, "lib"), 0o555)

		require.ErrorIs(t, installNftBundle(src, dest), fs.ErrPermission)
		require.Empty(t, bundleVersions(t, dest))
		tmp, err := filepath.Glob(filepath.Join(dest, nftBundleTempPrefix+"*"))
		require.NoError(t, err)
		require.Empty(t, tmp, "temp dir must be removed")
	})

	t.Run("existing non-symlink cannot be removed", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		link := filepath.Join(dest, consulNftName)
		require.NoError(t, os.MkdirAll(link, 0o755))
		require.NoError(t, os.WriteFile(filepath.Join(link, "nft"), []byte("stale"), 0o755))
		chmodForTest(t, link, 0o555)

		require.ErrorContains(t, installNftBundle(src, dest), "could not remove")
	})

	t.Run("symlink cannot be created", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		require.NoError(t, installNftBundle(src, dest))
		require.NoError(t, os.Remove(filepath.Join(dest, consulNftName)))
		chmodForTest(t, dest, 0o555)

		require.ErrorContains(t, installNftBundle(src, dest), "could not create symlink")
	})

	t.Run("old version cannot be removed", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		require.NoError(t, installNftBundle(src, dest))
		oldest := bundleVersions(t, dest)
		require.Len(t, oldest, 1)
		writeTestNftBundle(t, src, "v2")
		require.NoError(t, installNftBundle(src, dest))
		chmodForTest(t, filepath.Join(dest, oldest[0], "lib"), 0o555)

		writeTestNftBundle(t, src, "v3")
		require.ErrorContains(t, installNftBundle(src, dest), "could not remove old nft bundle")
	})

	t.Run("version cannot be renamed into place", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		hash, err := hashDir(src)
		require.NoError(t, err)
		// A dangling symlink looks like a missing version, but a directory cannot be renamed over it.
		require.NoError(t, os.Symlink("missing", filepath.Join(dest, nftBundleVersionPrefix+hash)))

		require.ErrorContains(t, installNftBundle(src, dest), "could not rename")
	})

	t.Run("version cannot be checked", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		hash, err := hashDir(src)
		require.NoError(t, err)
		versionName := nftBundleVersionPrefix + hash
		require.NoError(t, os.Symlink(versionName, filepath.Join(dest, versionName)))

		require.ErrorIs(t, installNftBundle(src, dest), syscall.ELOOP)
	})

	t.Run("destination cannot be listed", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		require.NoError(t, os.WriteFile(filepath.Join(dest, nftlock.FileName), nil, 0o644))
		chmodForTest(t, dest, 0o333)

		require.ErrorContains(t, installNftBundle(src, dest), "could not read")
	})
}

func TestRemoveNftBundle_Errors(t *testing.T) {
	t.Run("lock file cannot be opened", func(t *testing.T) {
		dest := t.TempDir()
		lockFile := filepath.Join(dest, nftlock.FileName)
		require.NoError(t, os.WriteFile(lockFile, nil, 0o644))
		chmodForTest(t, lockFile, 0o000)

		require.ErrorContains(t, removeNftBundle(dest), "could not lock nft bundle")
	})

	t.Run("symlink cannot be removed", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		require.NoError(t, installNftBundle(src, dest))
		chmodForTest(t, dest, 0o555)

		require.ErrorIs(t, removeNftBundle(dest), fs.ErrPermission)
	})

	t.Run("version cannot be removed", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		require.NoError(t, installNftBundle(src, dest))
		versions := bundleVersions(t, dest)
		require.Len(t, versions, 1)
		chmodForTest(t, filepath.Join(dest, versions[0], "lib"), 0o555)

		require.ErrorIs(t, removeNftBundle(dest), fs.ErrPermission)
	})

	t.Run("destination cannot be listed", func(t *testing.T) {
		src, dest := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		require.NoError(t, installNftBundle(src, dest))
		chmodForTest(t, dest, 0o333)

		require.ErrorIs(t, removeNftBundle(dest), fs.ErrPermission)
	})
}

func TestHashDir_Errors(t *testing.T) {
	_, err := hashDir(filepath.Join(t.TempDir(), "missing"))
	require.ErrorIs(t, err, fs.ErrNotExist)

	src := t.TempDir()
	writeTestNftBundle(t, src, "v1")
	chmodForTest(t, filepath.Join(src, "nft"), 0o000)
	_, err = hashDir(src)
	require.ErrorIs(t, err, fs.ErrPermission)
}

func TestCopyDir_Errors(t *testing.T) {
	t.Run("missing source", func(t *testing.T) {
		require.ErrorIs(t, copyDir(filepath.Join(t.TempDir(), "missing"), t.TempDir()), fs.ErrNotExist)
	})

	t.Run("unsupported file type", func(t *testing.T) {
		src := t.TempDir()
		require.NoError(t, os.Symlink("nft", filepath.Join(src, "link")))
		require.ErrorContains(t, copyDir(src, t.TempDir()), "unsupported file type")
	})

	t.Run("destination cannot be created", func(t *testing.T) {
		src, dst := t.TempDir(), t.TempDir()
		writeTestNftBundle(t, src, "v1")
		chmodForTest(t, dst, 0o555)
		require.ErrorIs(t, copyDir(src, filepath.Join(dst, "bundle")), fs.ErrPermission)
	})

	t.Run("source file cannot be read", func(t *testing.T) {
		src := t.TempDir()
		writeTestNftBundle(t, src, "v1")
		chmodForTest(t, filepath.Join(src, "nft"), 0o000)
		require.ErrorIs(t, copyDir(src, t.TempDir()), fs.ErrPermission)
	})
}

func TestCopyRegularFile_ReadError(t *testing.T) {
	// Reading a directory fails after it has been opened.
	err := copyRegularFile(t.TempDir(), filepath.Join(t.TempDir(), "file"), 0o644)
	require.ErrorContains(t, err, "could not copy")
}

func TestIsExistErr(t *testing.T) {
	require.True(t, isExistErr(fs.ErrExist))
	require.True(t, isExistErr(&os.LinkError{Op: "rename", Err: syscall.ENOTEMPTY}))
	require.False(t, isExistErr(fs.ErrPermission))
}
