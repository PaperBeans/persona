//go:build !node_shard || node_cursoracp

package node

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
)

func makeTestPNG(t *testing.T, w, h int) string {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.Set(x, y, color.RGBA{R: 0x33, G: 0x88, B: 0xdd, A: 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes())
}

// TestCursorACPImagePreviewRoutesThroughNode verifies that session.image with a preview size
// routes through the node's thumbnail generator (session_image.go) for a Cursor ACP image item.
// Full image persistence and replay coverage lives in agentexec/cursor/cursoracp_image_test.go.
func TestCursorACPImagePreviewRoutesThroughNode(t *testing.T) {
	home := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	if err := os.MkdirAll(cursorHome, 0o755); err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	traceFile := filepath.Join(t.TempDir(), "trace.jsonl")
	uuid := "33333333-4444-4555-8666-777777777777"
	useFakeCursorACP(t, cursorHome, "normal", uuid, traceFile)

	n, _, _, _ := setupCursorACPTestNode(t, home, nil)
	pngB64 := makeTestPNG(t, 48, 32)

	raw, err := nodeCall(t, n, "session.start", map[string]any{
		"cwd":             workDir,
		"launcher":        "cursor",
		"images":          []proto.Image{{Mime: "image/png", Data: pngB64}},
		"permission_mode": "bypassPermissions",
	})
	if err != nil {
		t.Fatalf("session.start image-only failed: %v", err)
	}
	var startRes struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(raw, &startRes); err != nil {
		t.Fatalf("unmarshal start: %v", err)
	}
	sid := startRes.Session.SessionID

	var imageItem proto.Item
	waitCursorACPCondition(t, 5*time.Second, func() bool {
		itemsRaw, err := nodeCall(t, n, "session.items", map[string]any{"session_id": sid})
		if err != nil {
			return false
		}
		var res struct {
			Items []proto.Item `json:"items"`
		}
		if json.Unmarshal(itemsRaw, &res) != nil {
			return false
		}
		for _, it := range res.Items {
			if it.Role == "user" && it.Kind == proto.KindImage {
				imageItem = it
				return true
			}
		}
		return false
	})

	prevRaw, err := nodeCall(t, n, "session.image", map[string]any{
		"session_id": sid,
		"item_id":    imageItem.ID,
		"preview":    16,
	})
	if err != nil {
		t.Fatalf("session.image preview failed: %v", err)
	}
	var prevImg proto.Image
	if err := json.Unmarshal(prevRaw, &prevImg); err != nil {
		t.Fatalf("unmarshal preview image: %v", err)
	}
	if prevImg.Preview != 16 || prevImg.Data == "" || prevImg.Version == "" {
		t.Fatalf("unexpected preview image: %+v", prevImg)
	}
}
