package archive

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/protocol/artifact"
)

// Capture the complete audit prefix with bounded memory and confined reads.
// The caller holds the cooperating settings writers' lock.
func (e *Export) captureAudit(ctx context.Context, project string) error {
	root, err := os.OpenRoot(project)
	if err != nil {
		return err
	}
	defer root.Close()
	const path = ".agents/eagent/settings-audit.jsonl"
	info, err := root.Lstat(path)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if info.Size() > artifact.MaxFileBytes {
		return fileTooLarge(path)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("settings audit must be a bounded regular file")
	}
	f, err := root.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return e.add("context/settings-audit.jsonl", "source", "application/x-ndjson", func(w io.Writer) error {
		scan := bufio.NewScanner(io.LimitReader(f, info.Size()))
		scan.Buffer(make([]byte, 65536), 16<<20)
		scan.Split(committedLines)
		for scan.Scan() {
			if err := ctx.Err(); err != nil {
				return err
			}
			if _, err := w.Write(scan.Bytes()); err != nil {
				return err
			}
		}
		return scan.Err()
	})
}

type attachmentReference struct {
	Path        string `json:"original_path"`
	ArchivePath string `json:"archive_path,omitempty"`
	Sequence    int64  `json:"first_event"`
	Status      string `json:"status"`
}

// Native attachment paths identify files the session claims to carry. Missing
// references are explicit; an export never guesses a file outside the session.
func attachmentReferences(sessionPath string, events []event.Event, files map[string]os.FileInfo) ([]attachmentReference, map[string]int64) {
	seen := map[string]bool{}
	refs := []attachmentReference{}
	messages := map[string]int64{}
	for _, ev := range events {
		var payload struct {
			Attachments []event.Attachment `json:"attachments"`
			Images      []event.Attachment `json:"images"`
		}
		if json.Unmarshal(ev.Data, &payload) != nil {
			continue
		}
		for i, att := range append(payload.Attachments, payload.Images...) {
			ref := attachmentReference{Path: att.Path, Sequence: ev.Seq, Status: "unavailable"}
			rel := filepath.Clean(att.Path)
			if filepath.IsAbs(rel) {
				var err error
				rel, err = filepath.Rel(sessionPath, rel)
				if err != nil {
					rel = ""
				}
			}
			rel = filepath.ToSlash(rel)
			if artifact.ValidPath(rel) && (strings.HasPrefix(rel, "attachments/") || strings.HasPrefix(rel, "outputs/")) {
				ref.ArchivePath = rel
				// A message can refer to a photo more than once. Keep its
				// first reference for provenance and last use for retention.
				if i < len(payload.Attachments) {
					messages[rel] = ev.Seq
				}
				if file, ok := files[rel]; ok {
					ref.Status = "included"
					if att.Size > 0 && file.Size() != att.Size {
						ref.Status = "recorded_size_mismatch"
					}
				}
			}
			if !seen[att.Path] {
				seen[att.Path] = true
				refs = append(refs, ref)
			}
		}
	}
	sort.Slice(refs, func(i, j int) bool { return refs[i].Path < refs[j].Path })
	return refs, messages
}
