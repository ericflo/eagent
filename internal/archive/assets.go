package archive

import (
	"context"
	"encoding/json"
	"fmt"
	"mime"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/ericflo/eagent/internal/event"
	"github.com/ericflo/eagent/internal/finalechat"
	"github.com/ericflo/eagent/internal/protocol/artifact"
)

// When a whole session no longer fits, keep a rolling window large enough
// for one maximum-size phone message. Filling 2 GiB again on every new
// event would stall the project-wide publisher even with blob deduplication.
const recentAssetBytes = finalechat.MaxAttachments * finalechat.MaxAttachmentSize

func assetType(name string) string {
	if ct := mime.TypeByExtension(filepath.Ext(name)); ct != "" {
		return ct
	}
	return "application/octet-stream"
}

// The hashes have fixed width. Measure the exact manifest cost of a file
// without copying it, including JSON escaping and the final short chunk.
func fileEntryBytes(name, role, contentType string, size int64) int {
	digest := strings.Repeat("0", 64)
	f := artifact.File{Path: name, Role: role, ContentType: contentType, Size: size, SHA256: digest}
	for size > 0 {
		n := min(size, artifact.MaxBlobBytes)
		f.Chunks = append(f.Chunks, artifact.Chunk{Size: n, SHA256: digest})
		size -= n
	}
	raw, _ := json.Marshal(f)
	return len(raw) + 1 // preceding comma
}

// Reserve space for the commit request's previous_revision_id (UUID),
// client_key (64 hex digits) and JSON framing within the 1 MiB HTTP limit.
const commitOverhead = 256

type assetBudget struct {
	bytes int64
	files int
	json  int
}

func (b *assetBudget) take(name, role, contentType string, size int64) error {
	if size > artifact.MaxFileBytes {
		return fileTooLarge(name)
	}
	if size > b.bytes {
		return fmt.Errorf("%w: revision exceeds %d GiB", ErrTooLarge, artifact.MaxRevisionBytes>>30)
	}
	if b.files <= 0 {
		return fmt.Errorf("%w: revision exceeds %d files", ErrTooLarge, artifact.MaxFiles)
	}
	entry := fileEntryBytes(name, role, contentType, size)
	if entry > b.json {
		return fmt.Errorf("%w: manifest exceeds the 1 MiB limit", ErrTooLarge)
	}
	b.bytes -= size
	b.files--
	b.json -= entry
	return nil
}

// Start with all native records, the viewer and context. Account for the
// references before choosing assets. In the limited pass, reserving a list
// of every omission is an upper bound: "omitted" is shorter than "included".
func (e *Export) assetBudget(refs []attachmentReference, omitted map[string]int64, publish bool) (assetBudget, error) {
	missing := 0
	for _, ref := range refs {
		if ref.Status != "included" || omitted != nil {
			missing++
		}
	}
	d := e.Manifest.Dataset
	d["completeness_scope"] = "Complete committed JSONL prefix and declared session attachments at the captured file lengths; project files, running processes, credentials and unrecorded tool effects are excluded."
	d["capture_complete"] = missing == 0 && len(omitted) == 0
	d["unavailable_attachment_references"] = missing
	if omitted != nil {
		d["omitted_assets"] = len(omitted)
	}
	raw, err := json.Marshal(e.Manifest)
	if err != nil {
		return assetBudget{}, err
	}
	b := assetBudget{bytes: artifact.MaxRevisionBytes, files: artifact.MaxFiles - len(e.Manifest.Files), json: artifact.MaxManifestBytes - len(raw)}
	if publish {
		b.json -= commitOverhead
	}
	for _, f := range e.Manifest.Files {
		b.bytes -= f.Size
	}
	reserve := func(name string, value any) error {
		raw, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			return err
		}
		return b.take(name, "context", "application/json", int64(len(raw)+1))
	}
	if err := reserve("context/attachments.json", refs); err != nil {
		return b, err
	}
	if omitted != nil {
		if err := reserve("context/omitted-assets.json", omitted); err != nil {
			return b, err
		}
	}
	return b, nil
}

func (e *Export) captureAssets(ctx context.Context, root *os.Root, sessionPath string, events []event.Event, files map[string]os.FileInfo, publish bool) error {
	refs, messages := attachmentReferences(sessionPath, events, files)
	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	// The most recent directly shared files take precedence over tool
	// previews and other outputs. Break ties consistently across retries.
	sort.Slice(names, func(i, j int) bool {
		a, b := names[i], names[j]
		if messages[a] != messages[b] {
			return messages[a] > messages[b]
		}
		if ta, tb := files[a].ModTime(), files[b].ModTime(); !ta.Equal(tb) {
			return ta.After(tb)
		}
		return a < b
	})
	budget, err := e.assetBudget(refs, nil, publish)
	if err != nil {
		return err
	}
	for _, name := range names {
		err = budget.take(name, "asset", assetType(name), files[name].Size())
		if err != nil {
			break
		}
	}
	var omitted map[string]int64
	if err != nil {
		if !publish {
			return err
		}
		omitted = make(map[string]int64, len(files))
		for name, info := range files {
			omitted[name] = info.Size()
		}
		budget, err = e.assetBudget(refs, omitted, true)
		if err != nil {
			return err
		}
		budget.keepAssets(names, omitted)
		missing := 0
		for i, ref := range refs {
			if _, skipped := omitted[ref.ArchivePath]; skipped {
				refs[i].Status = "omitted"
			}
			if refs[i].Status != "included" {
				missing++
			}
		}
		e.Manifest.Dataset["omitted_assets"] = len(omitted)
		e.Manifest.Dataset["unavailable_attachment_references"] = missing
		if err := e.addJSON("context/omitted-assets.json", "context", omitted); err != nil {
			return err
		}
	}
	if err := e.addJSON("context/attachments.json", "context", refs); err != nil {
		return err
	}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		if _, skip := omitted[name]; skip {
			continue
		}
		if err := e.addAsset(root, name, files[name]); err != nil {
			return err
		}
	}
	return nil
}

// Remove files from the omission list in priority order. One huge file
// must not exclude the rest, and a later small file may still fit.
func (b assetBudget) keepAssets(names []string, omitted map[string]int64) {
	var eligible int64
	for _, size := range omitted {
		if size <= artifact.MaxFileBytes {
			eligible += size
		}
	}
	if eligible > b.bytes {
		b.bytes = min(b.bytes, recentAssetBytes)
	}
	for _, name := range names {
		if b.take(name, "asset", assetType(name), omitted[name]) == nil {
			delete(omitted, name)
		}
	}
}
