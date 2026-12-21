package catalog

import (
	"context"
	"os"
	"testing"
)

// This optional check fetches pinned public source and probes Apple metadata.
// If HEAD cannot supply a size, the probe requests only byte 0.
func TestLivePinnedCatalogMetadata(t *testing.T) {
	if os.Getenv("SINAPIS_LIVE_CATALOG") != "1" {
		t.Skip("opt in with SINAPIS_LIVE_CATALOG=1")
	}
	versions, err := List(context.Background(), "ios", "darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	if len(versions) != 3 {
		t.Fatalf("pinned Mac catalog returned %d pairings", len(versions))
	}
	for _, version := range versions {
		total, known := version.DownloadBytes()
		t.Logf("%s model=%s build=%s pcc=%s bytes=%d known=%t checksum=%s pcc_checksum=%s",
			version.Name, version.Model, version.Build, version.PCCBuild, total, known, version.Checksum, version.PCC.Checksum)
	}
}
