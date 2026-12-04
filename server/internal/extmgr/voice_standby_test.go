package extmgr

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension/host"
)

func standbyHello(t *testing.T, standby bool) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(assistantwire.Hello{
		Assistant: assistantwire.Placement{Standby: standby},
	})
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func startHealthCountingVoiceSocket(t *testing.T) (string, *atomic.Int64) {
	t.Helper()
	dir, err := os.MkdirTemp("", "pvs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	sock := filepath.Join(dir, "voice.sock")
	var healthHits atomic.Int64
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		healthHits.Add(1)
		w.WriteHeader(http.StatusOK)
	})
	mux.HandleFunc("GET /info", func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"protocol": 2, "features": []string{"target"}})
	})
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: mux}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { _ = srv.Close() })
	return sock, &healthHits
}

func TestStandbyStopsAndResumesBuiltinVoiceExtension(t *testing.T) {
	needsVoiceModule(t)
	h := newTestManager(t)
	h.store = newExtensionStore()
	startTestExtensions(t, h, voiceEntry("voice"))
	mux := h.routes()
	master := h.cfg.Token

	waitLong(t, "built-in voice extension running", func() bool {
		hp := h.extensions.get("voice")
		return hp != nil && hp.proc != nil && hp.proc.Ready()
	})
	if code, out := call(t, mux, "GET", "/api/v1/extensions/voice/info", master, ""); code != http.StatusOK {
		t.Fatalf("GET /info while active = %d %v, want 200", code, out)
	}
	socketPath := h.extensions.get("voice").socket

	// Entering member standby must stop the local voice subprocess so it neither runs nor health-probes locally.
	h.Hello(standbyHello(t, true))
	waitLong(t, "built-in voice extension stopped on standby", func() bool {
		hp := h.extensions.get("voice")
		return hp != nil && hp.proc == nil && hp.status == host.StateStopped
	})
	if code, out := call(t, mux, "GET", "/api/v1/extensions/voice/info", master, ""); code != http.StatusNotFound {
		t.Fatalf("GET /info while standby = %d %v, want 404", code, out)
	}
	if _, err := os.Stat(socketPath); !os.IsNotExist(err) {
		t.Fatalf("voice socket %s still present while standby (err=%v)", socketPath, err)
	}

	// Leaving standby must restore the local voice subprocess cleanly.
	h.Hello(standbyHello(t, false))
	waitLong(t, "built-in voice extension resumed after standby", func() bool {
		hp := h.extensions.get("voice")
		return hp != nil && hp.proc != nil && hp.proc.Ready()
	})
	if code, out := call(t, mux, "GET", "/api/v1/extensions/voice/info", master, ""); code != http.StatusOK {
		t.Fatalf("GET /info after leaving standby = %d %v, want 200", code, out)
	}
}

func TestStandbyStopsAndResumesHubJSONVoiceExtension(t *testing.T) {
	sock, healthHits := startHealthCountingVoiceSocket(t)
	h := newTestManager(t)
	h.store = newExtensionStore()
	startTestExtensions(t, h,
		ExtensionConfig{ID: "voice", Name: "Voice", Kind: "voice", Socket: sock},
		ExtensionConfig{ID: "off", Name: "Off Voice", Kind: "voice", Socket: sock, Disabled: true},
	)
	mux := h.routes()
	master := h.cfg.Token

	waitLong(t, "hub.json voice extension ready", func() bool {
		hp := h.extensions.get("voice")
		return hp != nil && hp.proc != nil && hp.proc.Ready() && healthHits.Load() > 0
	})
	if code, out := call(t, mux, "GET", "/api/v1/extensions/voice/info", master, ""); code != http.StatusOK {
		t.Fatalf("GET /info active = %d %v, want 200", code, out)
	}

	// Entering standby stops the local voice proc (and its health probe loop); disabled voice stays disabled.
	h.Hello(standbyHello(t, true))
	waitLong(t, "hub.json voice extension stopped on standby", func() bool {
		hp := h.extensions.get("voice")
		return hp != nil && hp.proc == nil && hp.status == host.StateStopped
	})
	if off := h.extensions.get("off"); off == nil || off.proc != nil || off.status != extensionDisabled {
		t.Fatalf("disabled voice extension while standby = %+v, want disabled with nil proc", off)
	}
	hitsBeforeResume := healthHits.Load()

	// Leaving standby resumes the enabled voice extension and keeps the disabled one disabled.
	h.Hello(standbyHello(t, false))
	waitLong(t, "hub.json voice extension resumed", func() bool {
		hp := h.extensions.get("voice")
		return hp != nil && hp.proc != nil && hp.proc.Ready() && healthHits.Load() > hitsBeforeResume
	})
	if code, out := call(t, mux, "GET", "/api/v1/extensions/voice/info", master, ""); code != http.StatusOK {
		t.Fatalf("GET /info resumed = %d %v, want 200", code, out)
	}
	if off := h.extensions.get("off"); off == nil || off.proc != nil || off.status != extensionDisabled {
		t.Fatalf("disabled voice extension after resume = %+v, want disabled with nil proc", off)
	}
}

func TestStandbyHoldsVoiceOnStartAndEnableUntilActive(t *testing.T) {
	t.Run("starts_in_standby", func(t *testing.T) {
		sock, healthHits := startHealthCountingVoiceSocket(t)
		h := newTestManager(t)
		h.store = newExtensionStore()
		h.isMemberNow.Store(true)
		startTestExtensions(t, h, ExtensionConfig{ID: "voice", Name: "Voice", Kind: "voice", Socket: sock})

		hp := h.extensions.get("voice")
		if hp == nil || hp.proc != nil || hp.status != host.StateStopped {
			t.Fatalf("voice started while already in standby: %+v", hp)
		}
		if got := healthHits.Load(); got != 0 {
			t.Fatalf("health probes while started in standby = %d, want 0", got)
		}

		// Transitioning out of standby starts it.
		h.Hello(standbyHello(t, false))
		waitLong(t, "voice starts when leaving initial standby", func() bool {
			cur := h.extensions.get("voice")
			return cur != nil && cur.proc != nil && cur.proc.Ready() && healthHits.Load() > 0
		})
	})

	t.Run("enabled_while_in_standby", func(t *testing.T) {
		needsVoiceModule(t)
		h := newTestManager(t)
		h.store = newExtensionStore()
		h.isMemberNow.Store(true)
		startTestExtensions(t, h)

		if err := h.extensions.reg.SetEnabled(context.Background(), voiceExtensionID, true, "test"); err != nil {
			t.Fatal(err)
		}
		hp := h.extensions.get(voiceExtensionID)
		if hp == nil || hp.proc != nil || hp.status != host.StateStopped {
			t.Fatalf("voice enabled while in standby = %+v, want stopped with nil proc", hp)
		}

		// Leaving standby starts the enabled built-in voice extension.
		h.Hello(standbyHello(t, false))
		waitLong(t, "voice starts after leaving standby", func() bool {
			cur := h.extensions.get(voiceExtensionID)
			return cur != nil && cur.proc != nil && cur.proc.Ready()
		})

		// Rapid standby toggles converge to the final standby role cleanly.
		h.Hello(standbyHello(t, true))
		h.Hello(standbyHello(t, false))
		h.Hello(standbyHello(t, true))
		waitLong(t, "voice converges to standby after rapid toggles", func() bool {
			cur := h.extensions.get(voiceExtensionID)
			return cur != nil && cur.proc == nil && cur.status == host.StateStopped
		})
		h.Hello(standbyHello(t, false))
		waitLong(t, "voice converges to active after final toggle", func() bool {
			cur := h.extensions.get(voiceExtensionID)
			return cur != nil && cur.proc != nil && cur.proc.Ready()
		})
	})
}
