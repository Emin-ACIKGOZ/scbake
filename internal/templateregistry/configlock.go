package templateregistry

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"scbake/internal/util"
)

// configLockTimeout bounds how long a mutation waits for another process to
// release the registry config lock. It is a variable so tests can shorten it.
var configLockTimeout = 10 * time.Second

// configLockPoll is the interval between attempts to acquire the config lock.
const configLockPoll = 10 * time.Millisecond

// configLockFilePerm is the mode for a newly created lock sidecar. It is the
// umask-applied default (0666), not the config's 0600, so a user in the same
// group as a group-writable config can open the lock too. The sidecar holds no
// data, so its mode reveals nothing.
const configLockFilePerm os.FileMode = 0o666

// errLockBusy reports that another open file holds the registry config lock.
var errLockBusy = errors.New("registry config lock is held by another process")

// configLock is an exclusive lock on a persistent sidecar file next to the
// resolved config, held for one load-mutate-save cycle. The OS drops the lock
// when the holder exits, so a crashed process cannot leave the config locked,
// and the sidecar is never removed, so nothing races a delete.
type configLock struct {
	file   *os.File
	path   string
	target string
}

// acquireConfigLock waits up to configLockTimeout for the exclusive lock on
// target + ".lock". After locking it checks that the path still names the
// locked handle; if the file was replaced while waiting, the handle is dropped
// and the lock is taken again on the new file, so two holders can never lock
// different inodes at the same path.
func acquireConfigLock(target string) (*configLock, error) {
	lockPath := target + ".lock"
	deadline := time.Now().Add(configLockTimeout)
	for {
		f, err := openConfigLockFile(lockPath)
		if err != nil {
			if errors.Is(err, fs.ErrPermission) {
				return nil, fmt.Errorf("registry config directory %s is not writable; the config was not changed: %w",
					util.Sanitize(filepath.Dir(lockPath)), util.SanitizeError(err))
			}
			return nil, fmt.Errorf("opening registry config lock %s: %w", util.Sanitize(lockPath), util.SanitizeError(err))
		}

		err = lockFileNonBlocking(f)
		if err == nil && lockPathMatches(f, lockPath) {
			return &configLock{file: f, path: lockPath, target: target}, nil
		}
		_ = f.Close()
		if err != nil && !errors.Is(err, errLockBusy) {
			return nil, fmt.Errorf("locking registry config %s: %w", util.Sanitize(lockPath), util.SanitizeError(err))
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting for registry config lock %s", util.Sanitize(lockPath))
		}
		time.Sleep(configLockPoll)
	}
}

// openConfigLockFile opens the lock sidecar for locking, creating it with
// configLockFilePerm when it is missing. If the write open is refused for an
// existing file, the file is opened read-only: flock and LockFileEx lock without
// write access, so a user who can only read the sidecar can still serialize.
func openConfigLockFile(lockPath string) (*os.File, error) {
	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR, configLockFilePerm) //nolint:gosec // lockPath is derived from the resolved registry config path
	if err != nil && errors.Is(err, fs.ErrPermission) {
		if ro, roErr := os.OpenFile(lockPath, os.O_RDONLY, 0); roErr == nil { //nolint:gosec // same derived lockPath
			return ro, nil
		}
	}
	return f, err
}

// release unlocks and closes the lock handle. The lock file stays in place.
// Release is idempotent.
func (l *configLock) release() error {
	if l == nil || l.file == nil {
		return nil
	}
	f := l.file
	l.file = nil
	unlockErr := unlockFile(f)
	return errors.Join(unlockErr, f.Close())
}

// lockPathMatches reports whether the open handle and path still name the same
// file. Lstat is used so a symlink leaf is never accepted as the locked file.
func lockPathMatches(f *os.File, path string) bool {
	locked, err := f.Stat()
	if err != nil {
		return false
	}
	atPath, err := os.Lstat(path)
	return err == nil && os.SameFile(locked, atPath)
}
