// Copyright 2025 Emin Salih Açıkgöz
// SPDX-License-Identifier: Apache-2.0

package fileutil

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"strings"
)

// maxSymlinkDepth bounds the recursive symlink resolution performed by
// canonicalize, mirroring the kernel's ELOOP protection against link cycles.
const maxSymlinkDepth = 255

// SafePath resolves targetPath against baseDir and verifies that the resulting
// absolute path remains strictly contained inside baseDir.
//
// Relative target paths are joined to baseDir; absolute target paths are checked
// directly against baseDir containment. Absoluteness is detected consistently
// across platforms: a leading "/" or "\" is treated as absolute even on systems
// (such as Windows) where filepath.IsAbs does not recognize it, so foreign-style
// absolute paths are never silently joined under baseDir and can instead be
// rejected by the containment check.
//
// Containment is enforced in two stages. First a lexical check (filepath.Rel on
// cleaned strings) rejects "..", foreign absolute paths and sibling-prefix
// tricks. Then a symlink-aware check resolves the real base and the real target
// (following existing symlinks and tolerating a not-yet-existing tail) and
// requires the resolved target to stay inside the resolved base. A symlink that
// resolves back inside the base is transparent and accepted; any symlink that
// escapes the base is rejected.
//
// Residual race (SCB-002): the path is validated as a string and re-resolved by
// the operating system when the caller later opens it. A sufficiently fast
// attacker who can replace a component between the check and the use can still
// redirect the operation. Callers that write must additionally run the write
// preflight (see SafeOpenFile/SafeWriteFile/ValidateWriteTarget), which rejects
// a symlinked leaf explicitly on every platform (and uses O_NOFOLLOW where
// available), narrowing the window, but fully closing it requires directory-fd
// relative operations (openat2/os.Root), which are not available here. The
// validated base root is therefore a trusted input.
func SafePath(baseDir, targetPath string) (string, error) {
	if baseDir == "" {
		return "", errors.New("base directory cannot be empty")
	}

	baseAbs, err := filepath.Abs(baseDir)
	if err != nil {
		return "", fmt.Errorf("invalid base directory %q: %w", baseDir, err)
	}
	baseAbs = filepath.Clean(baseAbs)

	absPath := filepath.Clean(targetPath)
	if !filepath.IsAbs(targetPath) && !strings.HasPrefix(targetPath, "/") && !strings.HasPrefix(targetPath, `\`) {
		absPath = filepath.Clean(filepath.Join(baseAbs, targetPath))
	}

	rel, err := filepath.Rel(baseAbs, absPath)
	if err != nil {
		return "", fmt.Errorf("failed to compute relative path: %w", err)
	}

	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("path traversal rejected: %q escapes base directory %q", targetPath, baseDir)
	}

	if err := verifyResolvedContainment(baseAbs, absPath); err != nil {
		return "", err
	}

	return absPath, nil
}

// verifyResolvedContainment canonicalizes baseAbs and absPath and rejects the
// target when the resolved target escapes the resolved base.
func verifyResolvedContainment(baseAbs, absPath string) error {
	resolvedBase, err := canonicalize(baseAbs, 0)
	if err != nil {
		return fmt.Errorf("failed to resolve base directory %q: %w", baseAbs, err)
	}

	resolvedTarget, err := canonicalize(absPath, 0)
	if err != nil {
		return fmt.Errorf("failed to resolve path %q: %w", absPath, err)
	}

	rel, err := filepath.Rel(resolvedBase, resolvedTarget)
	if err != nil {
		return fmt.Errorf("failed to compute relative path: %w", err)
	}
	if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return fmt.Errorf(
			"path traversal rejected: %q resolves outside base directory %q via symlink",
			absPath, baseAbs,
		)
	}

	return nil
}

// canonicalize returns the absolute, symlink-resolved form of p. Unlike
// filepath.EvalSymlinks it tolerates a trailing path that does not exist yet
// (common for files about to be created): the deepest existing ancestor is
// resolved with filepath.EvalSymlinks and the remaining components are appended
// to that fully resolved prefix.
//
// Resolution must go through filepath.EvalSymlinks rather than a hand-rolled
// os.Readlink + filepath.Join loop: the kernel follows each symlink and only
// then applies a subsequent "..", whereas filepath.Join collapses "<symlink>/.."
// lexically before the symlink is followed. That difference lets a target such
// as "evil -> up/.." (with "up" pointing at a sibling outside the root) resolve
// to the root's parent while the lexical form still appears contained.
//
// A dangling symlink is an error, not a non-existent path: filepath.EvalSymlinks
// reports ENOENT for it, and canonicalize fails closed rather than falling back
// to a lexical join that could silently accept an escaping link.
func canonicalize(p string, depth int) (string, error) {
	if depth > maxSymlinkDepth {
		return "", errors.New("too many levels of symbolic links")
	}
	p = filepath.Clean(p)

	// Find the deepest component that exists, using Lstat so a symlink (even a
	// dangling one) counts as existing rather than being skipped over.
	existing := p
	var tail []string
	for {
		if _, err := os.Lstat(existing); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(existing)
		if parent == existing {
			return "", &os.PathError{Op: "lstat", Path: p, Err: os.ErrNotExist}
		}
		tail = append(tail, filepath.Base(existing))
		existing = parent
	}

	// Resolve the existing prefix component-by-component (following symlinks
	// and applying ".." in kernel order). EvalSymlinks also enforces ELOOP
	// protection; the depth guard above remains as a defensive bound. Any
	// failure, including a dangling symlink, fails closed.
	resolved, err := filepath.EvalSymlinks(existing)
	if err != nil {
		return "", err
	}

	// The tail components come from filepath.Base of a cleaned absolute prefix,
	// so they contain no ".." and no unresolved symlinks; appending them to the
	// fully resolved prefix is safe.
	for i := len(tail) - 1; i >= 0; i-- {
		resolved = filepath.Join(resolved, tail[i])
	}
	return resolved, nil
}

// openNoFollow opens path with flag and perm, additionally refusing to follow a
// symbolic link as the final path component (O_NOFOLLOW on Unix). The parent
// directory has already been validated by SafePath, and rejecting a symlinked
// leaf narrows the check→use window described on SafePath.
func openNoFollow(path string, flag int, perm os.FileMode) (*os.File, error) {
	return os.OpenFile(path, flag|oNoFollow, perm) //nolint:gosec // path validated by SafePath before opening
}

// writeIntent reports whether flag opens the file for modification.
func writeIntent(flag int) bool {
	return flag&(os.O_WRONLY|os.O_RDWR|os.O_CREATE|os.O_TRUNC|os.O_APPEND) != 0
}

// refuseHardlinkedTarget rejects a write to a file with more than one hard link
// (SCB-003): such a file shares its inode with a path that may live outside the
// base directory, so truncating or overwriting it would modify data outside the
// base. The check is best-effort and inherently racy (the link count can change
// between this check and the open); on platforms that cannot report a link
// count it is a no-op.
func refuseHardlinkedTarget(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil // Non-existent target: the subsequent open handles it.
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil // rejectSymlinkLeaf rejects write leaves before this check.
	}
	if nlink, ok := hardlinkCount(info); ok && nlink > 1 {
		return fmt.Errorf(
			"refusing to write %q: file has %d hard links and may be shared outside the base directory",
			path, nlink,
		)
	}
	return nil
}

// rejectNonRegular fails when path exists and is neither a regular file nor a
// symlink. A missing path is allowed: callers may be about to create it. A
// symlinked leaf is also allowed here because the write preflight rejects it
// explicitly and reads rely on openNoFollow where supported, keeping the
// existing symlink diagnostics.
//
// Opening a FIFO blocks until a peer appears, so a managed path (or a backup
// source, base shadow, or lock/journal path) replaced by a FIFO would otherwise
// hang a read or write and make signals unable to interrupt it. Rejecting every
// other non-regular mode (directories, devices, sockets, FIFOs) fails fast
// before any blocking open.
func rejectNonRegular(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil
	}
	if !info.Mode().IsRegular() {
		return &nonRegularError{path: path}
	}
	return nil
}

// rejectSymlinkLeaf refuses to write through a symlinked final component.
// Write preflights use it on every platform so a platform without O_NOFOLLOW
// cannot silently follow the leaf the way its native open would.
func rejectSymlinkLeaf(path string) error {
	info, err := os.Lstat(path)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("refusing to write %q: path is a symbolic link", path)
	}
	return nil
}

// errNotRegular is the cause reported by nonRegularError.
var errNotRegular = errors.New("not a regular file")

// nonRegularError reports an existing path that is not a regular file. It
// displays the path with %q so control characters cannot reach a terminal
// unescaped, while Unwrap keeps a *fs.PathError in the chain for callers that
// inspect the underlying filesystem failure with errors.As.
type nonRegularError struct {
	path string
}

// Error renders the rejected path with Go quoting, which escapes any control
// characters the path may contain.
func (e *nonRegularError) Error() string {
	return fmt.Sprintf("%q is not a regular file", e.path)
}

// Unwrap exposes the filesystem error shape that the replaced open would have
// returned.
func (e *nonRegularError) Unwrap() error {
	return &fs.PathError{Op: "open", Path: e.path, Err: errNotRegular}
}

// SafeReadFile validates targetPath containment inside baseDir then reads the
// file without following a symlinked final component.
//
// Only regular files are opened; non-regular paths (FIFOs, directories,
// devices, sockets) are rejected with a clear error. A missing path returns the
// Lstat error unchanged so callers can keep using os.IsNotExist/errors.Is with
// fs.ErrNotExist.
func SafeReadFile(baseDir, targetPath string) ([]byte, error) {
	safePath, err := SafePath(baseDir, targetPath)
	if err != nil {
		return nil, err
	}

	if err := rejectNonRegular(safePath); err != nil {
		return nil, err
	}

	f, err := openNoFollow(safePath, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	return io.ReadAll(f)
}

// MaxInputBytes is the documented maximum size of a single input file read by
// scbake's bounded readers: 64 MiB (67,108,864 bytes), inclusive. A file of
// exactly MaxInputBytes is accepted; MaxInputBytes+1 is rejected. It applies
// per input to manifests, drift working files and committed bases, XML
// insertion targets, and each merge input.
const MaxInputBytes int64 = 64 << 20

// ErrFileTooLarge marks a rejected over-limit input. Use errors.Is with this
// sentinel or errors.As with *FileTooLargeError to identify cap errors.
var ErrFileTooLarge = errors.New("input file exceeds maximum size")

// FileTooLargeError reports a single input that exceeds its byte limit.
// Path is the target path passed by the caller; callers that display the error
// must quote or sanitize paths derived from project manifests.
type FileTooLargeError struct {
	Path     string
	Limit    int64
	Observed int64
}

// Error renders the path with Go quoting so control characters cannot reach a
// terminal unescaped.
func (e *FileTooLargeError) Error() string {
	return fmt.Sprintf("input file %q exceeds maximum size of %d bytes (observed at least %d bytes)",
		e.Path, e.Limit, e.Observed)
}

// Unwrap exposes ErrFileTooLarge for errors.Is and error-chain inspection.
func (e *FileTooLargeError) Unwrap() error { return ErrFileTooLarge }

// SafeReadFileLimit validates targetPath containment inside baseDir and reads
// it with the same symlink and non-regular protections as SafeReadFile, while
// rejecting input larger than maxBytes before materializing its content.
//
// The limit is inclusive: len(content) == maxBytes is accepted and maxBytes+1
// is rejected with *FileTooLargeError. The opened handle's stat size rejects a
// statically oversized file before any content allocation; a bounded read
// (maxBytes+1) also catches files that grow after the stat or have unreliable
// stat sizes. Read errors are returned rather than treated as a truncated
// success. A missing path preserves the underlying *fs.PathError so callers
// can keep using os.IsNotExist/errors.Is with fs.ErrNotExist.
func SafeReadFileLimit(baseDir, targetPath string, maxBytes int64) ([]byte, error) {
	if maxBytes <= 0 {
		return nil, fmt.Errorf("read limit for %q must be positive", targetPath)
	}
	safePath, err := SafePath(baseDir, targetPath)
	if err != nil {
		return nil, err
	}

	if err := rejectNonRegular(safePath); err != nil {
		return nil, err
	}

	f, err := openNoFollow(safePath, os.O_RDONLY, 0)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()

	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	if info.Size() > maxBytes {
		return nil, &FileTooLargeError{Path: targetPath, Limit: maxBytes, Observed: info.Size()}
	}

	return readAllLimit(f, targetPath, maxBytes, info.Size())
}

// readAllLimit reads at most maxBytes bytes, seeding the buffer capacity from
// sizeHint clamped to [0, maxBytes] and the platform int range. Once the
// buffer is full it probes one byte at a time, so a file that grows after the
// stat check (or reports an unreliable size) is rejected without allocating
// maxBytes+1 or doubling the buffer. A read error is returned, never treated
// as truncated success.
//
//nolint:cyclop // single bounded read loop handles cap, growth, EOF, and error precedence
func readAllLimit(r io.Reader, targetPath string, maxBytes, sizeHint int64) ([]byte, error) {
	const (
		minReadCapacity          = 512
		maxConsecutiveEmptyReads = 100
	)
	maxInt := int(^uint(0) >> 1)
	maxCap := min(max(maxBytes, 0), int64(maxInt))
	data := make([]byte, 0, int(min(max(sizeHint, 0), maxCap)))
	var probe [1]byte
	emptyReads := 0
	for {
		if len(data) < cap(data) {
			n, err := r.Read(data[len(data):cap(data)])
			if n > 0 {
				data = data[:len(data)+n]
				emptyReads = 0
			}
			if err != nil {
				if err == io.EOF {
					return data, nil
				}
				return nil, err
			}
			if n == 0 {
				emptyReads++
				if emptyReads >= maxConsecutiveEmptyReads {
					return nil, io.ErrNoProgress
				}
			}
			continue
		}

		n, err := r.Read(probe[:])
		if n > 0 {
			emptyReads = 0
			if err != nil && err != io.EOF {
				return nil, err
			}
			if int64(len(data)) >= maxBytes || len(data) == maxInt {
				observed := maxBytes
				if int64(len(data)) < maxBytes {
					observed = int64(len(data)) + 1
				} else if maxBytes < math.MaxInt64 {
					observed++
				}
				return nil, &FileTooLargeError{Path: targetPath, Limit: maxBytes, Observed: observed}
			}
			newCap := maxInt
			if cap(data) <= maxInt>>1 {
				newCap = max(cap(data)<<1, minReadCapacity)
			}
			if int64(newCap) > maxCap {
				newCap = int(maxCap)
			}
			grown := make([]byte, len(data), newCap)
			copy(grown, data)
			data = append(grown, probe[0])
		}
		if err != nil {
			if err == io.EOF {
				return data, nil
			}
			return nil, err
		}
		if n == 0 {
			emptyReads++
			if emptyReads >= maxConsecutiveEmptyReads {
				return nil, io.ErrNoProgress
			}
		}
	}
}

// HardlinkCount returns the number of hard links referring to the file
// described by info. ok is false on platforms that cannot report a link count.
func HardlinkCount(info os.FileInfo) (uint64, bool) {
	return hardlinkCount(info)
}

// SafeOpenFile validates targetPath containment inside baseDir then opens the
// file without following a symlinked final component. Non-regular files are
// rejected before opening, so a read or write never blocks on a FIFO. Writes
// additionally refuse a symlinked leaf on every platform and a hard-linked
// target (SCB-003).
func SafeOpenFile(baseDir, targetPath string, flag int, perm os.FileMode) (*os.File, error) {
	safePath, err := SafePath(baseDir, targetPath)
	if err != nil {
		return nil, err
	}

	if err := rejectNonRegular(safePath); err != nil {
		return nil, err
	}

	if writeIntent(flag) {
		if err := rejectSymlinkLeaf(safePath); err != nil {
			return nil, err
		}
		if err := refuseHardlinkedTarget(safePath); err != nil {
			return nil, err
		}
	}

	return openNoFollow(safePath, flag, perm)
}

// validateWriteTarget performs the containment, non-regular, symlink-leaf, and
// hard-link preflight shared by SafeWriteFile and ValidateWriteTarget. It
// returns the resolved safe path without opening it.
func validateWriteTarget(baseDir, targetPath string) (string, error) {
	safePath, err := SafePath(baseDir, targetPath)
	if err != nil {
		return "", err
	}

	if err := rejectNonRegular(safePath); err != nil {
		return "", err
	}

	if err := rejectSymlinkLeaf(safePath); err != nil {
		return "", err
	}

	if err := refuseHardlinkedTarget(safePath); err != nil {
		return "", err
	}
	return safePath, nil
}

// ValidateWriteTarget runs the same containment, non-regular, symlink-leaf,
// and hard-link checks as SafeWriteFile without opening or modifying
// targetPath. Read-only callers such as dry-run previews use it so a planned
// write rejects targets the real write would refuse on every platform.
func ValidateWriteTarget(baseDir, targetPath string) error {
	_, err := validateWriteTarget(baseDir, targetPath)
	return err
}

// SafeWriteFile validates targetPath containment inside baseDir then writes the
// file without following a symlinked final component. Non-regular files are
// rejected before opening (a FIFO write would block), and a hard-linked target
// is refused (SCB-003).
func SafeWriteFile(baseDir, targetPath string, data []byte, perm os.FileMode) error {
	safePath, err := validateWriteTarget(baseDir, targetPath)
	if err != nil {
		return err
	}

	f, err := openNoFollow(safePath, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, perm)
	if err != nil {
		return err
	}

	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}

	return f.Close()
}
