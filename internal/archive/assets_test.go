package archive

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/ericflo/eagent/internal/protocol/artifact"
)

func TestArchiveAssetSelection(t *testing.T) {
	budget := assetBudget{bytes: artifact.MaxRevisionBytes - 1, files: 100, json: artifact.MaxManifestBytes}
	// Even with one unpublishable file, keep all the other assets if they fit.
	omitted := map[string]int64{"too-large": artifact.MaxFileBytes + 1, "fits": artifact.MaxFileBytes}
	budget.keepAssets([]string{"too-large", "fits"}, omitted)
	if !reflect.DeepEqual(omitted, map[string]int64{"too-large": artifact.MaxFileBytes + 1}) {
		t.Fatalf("one large file excluded other files: %v", omitted)
	}
	// Under aggregate pressure the latest chat file wins, a big preview
	// cannot block a smaller one, and count and JSON limits still apply.
	names := []string{"new", "big", "small", "old", "older", "oldest"}
	omitted = map[string]int64{"new": recentAssetBytes - 5, "big": artifact.MaxFileBytes, "small": 5, "old": artifact.MaxFileBytes, "older": artifact.MaxFileBytes, "oldest": artifact.MaxFileBytes}
	budget.keepAssets(names, omitted)
	if _, found := omitted["new"]; found {
		t.Fatal("latest file omitted")
	}
	if _, found := omitted["small"]; found || len(omitted) != 4 {
		t.Fatalf("skipped remaining files after a large one: %v", omitted)
	}
	for _, b := range []assetBudget{{bytes: 100, files: 1, json: 10000}, {bytes: 100, files: 2, json: fileEntryBytes("new", "asset", assetType("new"), 1)}} {
		omitted = map[string]int64{"new": 1, "old": 1}
		b.keepAssets([]string{"new", "old"}, omitted)
		if !reflect.DeepEqual(omitted, map[string]int64{"old": 1}) {
			t.Fatalf("metadata limit ignored: %v", omitted)
		}
	}
}

func TestFileEntryCostMatchesActualManifest(t *testing.T) {
	e := &Export{Dir: t.TempDir()}
	for i, size := range []int{0, 1, artifact.MaxBlobBytes, artifact.MaxBlobBytes + 1} {
		name := []string{"empty", "a & b.txt", "chunk.dat", "two.bin"}[i]
		if err := e.addBytes(name, "asset", assetType(name), make([]byte, size)); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(e.Manifest.Files[i])
		if err != nil {
			t.Fatal(err)
		}
		if got := fileEntryBytes(name, "asset", assetType(name), int64(size)); got != len(raw)+1 {
			t.Fatalf("size %d cost %d, expected %d", size, got, len(raw)+1)
		}
	}
}
