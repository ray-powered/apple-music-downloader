package media

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"

	"amdl/internal/ids"

	"github.com/SyngUp/amcore-hiro-go/cdnhttp"
)

const resumeMetadataVersion = cdnhttp.ResumeStateVersion

type resumeMetadata = cdnhttp.ResumeState

func resumableDownloadPaths(dir, owner, resumeKey string) (string, string) {
	sum := sha256.Sum256([]byte(resumeKey))
	name := "resume-" + hex.EncodeToString(sum[:]) + ".mp4"
	path := filepath.Join(resumeOwnerDir(dir, owner), name)
	return path, path + ".json"
}

// resumeOwnerPrefix starts the name of every resume owner's folder.
const resumeOwnerPrefix = "resume-job-"

func resumeOwnerDir(dir, owner string) string {
	sum := sha256.Sum256([]byte(owner))
	return filepath.Join(dir, resumeOwnerPrefix+hex.EncodeToString(sum[:]))
}

func loadResumeCheckpoint(path, metadataPath, uri string) (int64, resumeMetadata) {
	return cdnhttp.LoadResumeState(path, metadataPath, uri)
}

func sourceFingerprint(uri string) string {
	return cdnhttp.SourceFingerprint(uri)
}

func writeResumeMetadata(path string, metadata resumeMetadata) error {
	return cdnhttp.SaveResumeState(path, metadata)
}

// cleanupResumableDownload removes one checkpoint and its metadata. It leaves
// the job's directory, even empty: a sibling track may have just created it
// and be about to open its own checkpoint there. cleanupResumeOwner removes
// the directory once the job is done with it.
func cleanupResumableDownload(path string) {
	cdnhttp.CleanupResumeState(path, "")
}

func cleanupResumeForKey(dir, owner, resumeKey string) {
	path, _ := resumableDownloadPaths(dir, owner, resumeKey)
	cleanupResumableDownload(path)
}

func cleanupResumeOwner(dir, owner string) {
	if dir == "" || owner == "" {
		return
	}
	_ = os.RemoveAll(resumeOwnerDir(dir, owner))
}

// detachResumeOwner atomically moves owner's deterministic resume directory to
// a unique sibling trash path under dir and returns a closure that removes the
// detached directory outside any lock. The trash path keeps resumeOwnerPrefix
// so CleanupStaleResume reclaims it if the process crashes before the returned
// closure runs. If nothing exists at the owner path, it returns nil. If rename
// fails for any other reason, it falls back to removing the directory in place
// before returning nil so a concurrent re-add of the same owner cannot race
// with the removal.
func detachResumeOwner(dir, owner string) func() {
	return detachResumeOwnerWith(dir, owner, func(src, dst string) error {
		return replaceFile(context.Background(), src, dst)
	})
}

func detachResumeOwnerWith(dir, owner string, rename func(oldPath, newPath string) error) func() {
	if dir == "" || owner == "" {
		return nil
	}
	src := resumeOwnerDir(dir, owner)
	dst := filepath.Join(dir, resumeOwnerPrefix+ids.NewID("trash"))
	err := rename(src, dst)
	if err == nil {
		return func() {
			_ = os.RemoveAll(dst)
		}
	}
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	_ = os.RemoveAll(src)
	return nil
}

// cleanupEmptyResumeOwner removes the owner's resume directory only when it is
// already empty. Unlike cleanupResumeOwner, it never deletes checkpoints inside
// the directory, so it is safe after a record run ends (or pauses/fails without
// partial checkpoints left behind) while preserving any active resume files.
func cleanupEmptyResumeOwner(dir, owner string) {
	if dir == "" || owner == "" {
		return
	}
	_ = os.Remove(resumeOwnerDir(dir, owner))
}
