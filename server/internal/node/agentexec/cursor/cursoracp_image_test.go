package cursor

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

func TestCursorACPImageOnlyAndTextImagePersistenceAndReplay(t *testing.T) {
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
	uuid := "33333333-4444-4555-8666-777777777777"
	newFakeACPServer(t, cursorHome, "normal", uuid)

	h := startACPBridgeHarness(t, home, nil, nil)
	pngB64 := makeTestPNG(t, 48, 32)

	// 1. Start with an image-only prompt (no text) -> must still create a user image item.
	raw, err := h.call("session.start", map[string]any{
		"cwd":             workDir,
		"images":          []proto.Image{{Mime: "image/png", Data: pngB64}},
		"permission_mode": proto.ModeBypass,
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
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		for _, it := range h.fetchItems(sid) {
			if it.Role == "user" && it.Kind == proto.KindImage {
				imageItem = it
				return true
			}
		}
		return false
	})
	if imageItem.Image == nil || !imageItem.Image.Lazy || imageItem.Image.Data != "" {
		t.Fatalf("image item should carry lazy placeholder without inline data, got %+v", imageItem.Image)
	}
	if imageItem.Image.Width != 48 || imageItem.Image.Height != 32 || imageItem.Image.Version == "" {
		t.Fatalf("image placeholder metadata = %+v, want 48x32 with version", imageItem.Image)
	}

	// 2. Fetch full original image via session.image.
	fullRaw, err := h.call("session.image", map[string]any{
		"session_id": sid,
		"item_id":    imageItem.ID,
	})
	if err != nil {
		t.Fatalf("session.image full failed: %v", err)
	}
	var fullImg proto.Image
	if err := json.Unmarshal(fullRaw, &fullImg); err != nil {
		t.Fatalf("unmarshal full image: %v", err)
	}
	if fullImg.Data != pngB64 || fullImg.Mime != "image/png" {
		t.Fatalf("session.image full mismatch: mime=%q len(data)=%d want len=%d", fullImg.Mime, len(fullImg.Data), len(pngB64))
	}

	// 3. Send a text+image follow-up and verify both items exist and disk persistence works.
	pngB64Second := makeTestPNG(t, 24, 24)
	if _, err := h.call("session.send", map[string]any{
		"session_id": sid,
		"text":       "describe this screenshot",
		"images":     []proto.Image{{Mime: "image/png", Data: pngB64Second}},
	}); err != nil {
		t.Fatalf("session.send text+image failed: %v", err)
	}

	var secondImgItem proto.Item
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		items := h.fetchItems(sid)
		hasText := false
		for _, it := range items {
			if it.Role == "user" && it.Kind == "text" && it.Text == "describe this screenshot" {
				hasText = true
			}
			if it.Role == "user" && it.Kind == proto.KindImage && it.ID != imageItem.ID {
				secondImgItem = it
			}
		}
		return hasText && secondImgItem.ID != ""
	})

	// Verify persisted image files exist on disk under .persona-acp-images.
	firstImgFile := filepath.Join(cursorACPSessionsRoot(home), uuid, ".persona-acp-images", imageItem.Image.Version+".json")
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		_, err := os.Stat(firstImgFile)
		return err == nil
	})
	imgFile := filepath.Join(cursorACPSessionsRoot(home), uuid, ".persona-acp-images", secondImgItem.Image.Version+".json")
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		_, err := os.Stat(imgFile)
		return err == nil
	})

	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		row := h.findRow(sid)
		if row == nil || row.Status != proto.StatusDone {
			return false
		}
		for _, it := range h.fetchItems(sid) {
			if it.Role == "assistant" && it.Kind == "text" && it.Text == "echo:describe this screenshot" {
				return true
			}
		}
		return false
	})

	// 4. Close session on bridge 1 to release its lock, then replay via session/load on a fresh bridge.
	if _, err := h.call("session.close", map[string]any{"session_id": sid}); err != nil {
		t.Fatalf("session.close on bridge 1 failed: %v", err)
	}
	h.stop()

	h2 := startACPBridgeHarness(t, home, nil, nil)
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		return h2.findRow(sid) != nil
	})
	var replayedImg proto.Item
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		for _, it := range h2.fetchItems(sid) {
			if it.Role == "user" && it.Kind == proto.KindImage {
				replayedImg = it
				return true
			}
		}
		return false
	})
	replayFullRaw, err := h2.call("session.image", map[string]any{
		"session_id": sid,
		"item_id":    replayedImg.ID,
	})
	if err != nil {
		t.Fatalf("replayed session.image failed: %v", err)
	}
	var replayFull proto.Image
	if err := json.Unmarshal(replayFullRaw, &replayFull); err != nil {
		t.Fatalf("unmarshal replay image: %v", err)
	}
	if replayFull.Data != pngB64 {
		t.Fatalf("replayed image data mismatch: got %d bytes want %d", len(replayFull.Data), len(pngB64))
	}
}
