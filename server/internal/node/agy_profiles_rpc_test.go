//go:build !node_shard || node_agy

package node

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/agentexec/agy"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestAgyProfileCLIRemovalDrainsBeforePurge(t *testing.T) {
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("requires a private Unix socket")
	}
	home := shortHome(t)
	node := &Node{home: home}
	listener, err := node.listenOnce(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	for _, purge := range []bool{false, true} {
		addAgyProfileFixture(t, home, "work")
		if node.drainDisabledAgyProfile("work") {
			t.Fatal("the local socket may not drain enabled profiles")
		}
		ctx, done := node.trackAgyProfileCall(t.Context(), "work")
		go func() {
			<-ctx.Done()
			done()
		}()
		if err := RemoveAgyProfile(home, "work", purge); err != nil {
			t.Fatal(err)
		}
		if ctx.Err() == nil {
			t.Fatal("CLI removal left a request running")
		}
		_, err := os.Stat(agyProfileHome(home, "work"))
		if purge && !os.IsNotExist(err) || !purge && err != nil {
			t.Fatalf("purge %t: %v", purge, err)
		}
	}
}

func TestAgyProfileDeletionStopsOnlyItsWorkers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture needs a Unix shell")
	}
	gate, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	fixture := setupFakeAgyWarm(t, map[string]string{"FAKE_ACP_GATE_ADDR": gate.Addr().String()})
	node := fixture.node
	for _, id := range []string{"work", "other"} {
		addAgyProfileFixture(t, fixture.home, id)
		token := filepath.Join(agyProfileData(agyProfileHome(fixture.home, id)), agyProfileToken)
		writeAgyProfileFixture(t, token, `{"refresh_token":"fixture"}`)
		mustAgyWarmRun(t, node, proto.ModelRunParams{Launcher: "agy@" + id, Prompt: "hello"})
	}
	before := node.agyPool().workerPIDs()
	finished := make(chan error, 1)
	go func() {
		_, err := runModelWithNode(t, node, proto.ModelRunParams{Launcher: "agy@work", Prompt: "BLOCK_GATE_1"})
		finished <- err
	}()
	if err := gate.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	conn, err := gate.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if err := node.changeAgyProfiles(assistantwire.AgyProfilesDeleteRPC, assistantwire.AgyProfileChange{ID: "work"}); err != nil {
		t.Fatal(err)
	}
	if err := <-finished; err == nil {
		t.Fatal("active request survived deletion")
	}
	after := node.agyPool().workerPIDs()
	if after["agy-profile:work"] != 0 || after["agy-profile:other"] == 0 || after["agy-profile:other"] != before["agy-profile:other"] {
		t.Fatalf("workers before %v, after %v", before, after)
	}
	if _, err := node.agyChannelFor(t.Context(), "agy@work"); err == nil {
		t.Fatal("deleted profile still accepts requests")
	}
}

func TestAgyProfileDeletionWaitsForDrainBeforeCleanup(t *testing.T) {
	home := t.TempDir()
	addAgyProfileFixture(t, home, "work")
	token := filepath.Join(agyProfileData(agyProfileHome(home, "work")), agyProfileToken)
	writeAgyProfileFixture(t, token, `{"refresh_token":"fixture"}`)
	failed := errors.New("drain failed")
	err := removeAgyProfile(home, "work", func(id string) error {
		if _, err := enabledAgyProfileEnv(home, id); err == nil {
			t.Fatal("accepted a new request while draining")
		}
		return failed
	}, clearAgyProfileSignInAndIndex, false)
	if !errors.Is(err, failed) {
		t.Fatalf("drain error = %v", err)
	}
	if _, err := os.Stat(token); err != nil {
		t.Fatal("deleted credentials while workers might still be running")
	}
	node := &Node{home: home}
	if err := node.changeAgyProfiles(assistantwire.AgyProfilesDeleteRPC, assistantwire.AgyProfileChange{ID: "work"}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(token); !os.IsNotExist(err) {
		t.Fatalf("retry left credentials on disk: %v", err)
	}
}

func TestAgyProfilesRPC(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", agyProfileData(home))
	n := &Node{home: home}
	call := func(method, body string) assistantwire.AgyProfiles {
		t.Helper()
		response, err := n.agyProfilesCall(method, json.RawMessage(body))
		if err != nil {
			t.Fatal(err)
		}
		return response.(assistantwire.AgyProfiles)
	}
	if view := call(assistantwire.AgyProfilesListRPC, "{}"); view.PoolMode != assistantwire.AgyPoolExplicit || len(view.Profiles) != 1 {
		t.Fatalf("initial view: %+v", view)
	}
	if _, err := n.agyProfilesCall(assistantwire.AgyProfilesPatchRPC, json.RawMessage(`{"pool_mode":"pooled"}`)); err == nil {
		t.Fatal("saved a cross-account mode without confirmation")
	}
	if _, err := n.agyProfilesCall(assistantwire.AgyProfilesAddRPC, json.RawMessage(`{"id":"invalid;command"}`)); err == nil {
		t.Fatal("accepted invalid ID")
	}
	if view := call(assistantwire.AgyProfilesPatchRPC, `{"pool_mode":"pooled","confirm_non_isolated":true}`); view.PoolMode != assistantwire.AgyPoolPooled {
		t.Fatalf("mode was not saved: %+v", view)
	}
	if err := os.MkdirAll(filepath.Join(agyProfileData(home), "brain"), 0o700); err != nil {
		t.Fatal(err)
	}
	artifact := filepath.Join(agyProfileData(home), "brain", "artifact")
	writeAgyProfileFixture(t, artifact, "preserve")
	for _, id := range []string{"alpha", "beta"} {
		call(assistantwire.AgyProfilesAddRPC, `{"id":"`+id+`"}`)
		data := agyProfileData(agyProfileHome(home, id))
		writeAgyProfileFixture(t, filepath.Join(data, agyProfileToken),
			`{"id_token_email":"fixture`+"@"+`example.test","refresh_token":"secret-marker-`+id+`"}`)
		writeAgyProfileFixture(t, filepath.Join(data, "conversation_summaries.db"), "private")
	}
	view := call(assistantwire.AgyProfilesPatchRPC, `{"id":"beta","display_name":"Work","enabled":false}`)
	beta := view.Profiles[2]
	if beta.Enabled != proto.BoolFalse || beta.SignedIn != proto.BoolTrue ||
		beta.DuplicateOf != "agy@alpha" || beta.DisplayName != "Work" || !strings.HasSuffix(beta.HeadlessLoginCommand, "beta --no-browser") {
		t.Fatalf("unexpected profile: %+v", beta)
	}
	wire, err := json.Marshal(view)
	if err != nil || strings.Contains(string(wire), "example.test") || strings.Contains(string(wire), "secret-marker") {
		t.Fatalf("credential material escaped: %q, %v", wire, err)
	}
	view = call(assistantwire.AgyProfilesDeleteRPC, `{"id":"alpha"}`)
	if len(view.Profiles) != 2 || view.Profiles[1].DuplicateOf != "" {
		t.Fatalf("deleted profile stayed visible: %+v", view.Profiles)
	}
	data := agyProfileData(agyProfileHome(home, "alpha"))
	for _, name := range []string{agyProfileToken, "conversation_summaries.db"} {
		if _, err := os.Stat(filepath.Join(data, name)); !os.IsNotExist(err) {
			t.Fatalf("%s was not cleared: %v", name, err)
		}
	}
	if got, err := os.ReadFile(artifact); err != nil || string(got) != "preserve" {
		t.Fatalf("shared artifact was affected: %q, %v", got, err)
	}

	// Unified token pair (agy 1.5.31+) is detected on status and removed on delete.
	call(assistantwire.AgyProfilesAddRPC, `{"id":"gamma"}`)
	gammaData := agyProfileData(agyProfileHome(home, "gamma"))
	writeAgyProfileFixture(t, filepath.Join(gammaData, agy.UnifiedTokenFile),
		`{"id_token_email":"gamma@example.test","unified":true,"token":{"refresh_token":"secret-marker-gamma"}}`)
	writeAgyProfileFixture(t, filepath.Join(gammaData, agy.UnifiedSessionFile), "")
	view = call(assistantwire.AgyProfilesListRPC, `{}`)
	var gamma *assistantwire.AgyProfileView
	for i := range view.Profiles {
		if view.Profiles[i].ID == "gamma" {
			gamma = &view.Profiles[i]
			break
		}
	}
	if gamma == nil || gamma.SignedIn != proto.BoolTrue {
		t.Fatalf("unified-token profile not reported signed in: %+v", view.Profiles)
	}
	call(assistantwire.AgyProfilesDeleteRPC, `{"id":"gamma"}`)
	for _, name := range []string{agy.UnifiedTokenFile, agy.UnifiedSessionFile} {
		if _, err := os.Stat(filepath.Join(gammaData, name)); !os.IsNotExist(err) {
			t.Fatalf("%s was not cleared on profile delete: %v", name, err)
		}
	}
}

func TestAgyProfileDisableNotifiesLaunchersChangedOnDrainFailure(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", agyProfileData(home))
	for _, id := range []string{"work", "other"} {
		addAgyProfileFixture(t, home, id)
	}
	c1, c2 := net.Pipe()
	defer c1.Close()
	defer c2.Close()
	notified := make(chan struct{}, 4)
	barrier := make(chan struct{}, 2)
	hubPeer := rpc.New("hub", c2)
	hubPeer.OnEvent = func(event string, _ json.RawMessage) {
		switch event {
		case "launchers.changed":
			notified <- struct{}{}
		case "test.barrier":
			barrier <- struct{}{}
		}
	}
	nodePeer := rpc.New("node", c1)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	go func() { _ = hubPeer.Serve(ctx, c2) }()
	go func() { _ = nodePeer.Serve(ctx, c1) }()

	n := &Node{
		home: home,
		peer: nodePeer,
		runtimes: &runtimeRegistry{conns: map[int]*runtimeConn{
			1: {serial: 1, localAgy: true, ready: true, peer: nil},
		}},
	}
	// Pre-commit error (not_found) must not notify launchers.changed.
	if _, err := n.agyProfilesCall(assistantwire.AgyProfilesPatchRPC, json.RawMessage(`{"id":"missing","enabled":false}`)); err == nil {
		t.Fatal("expected error for unknown profile")
	}
	if err := nodePeer.Notify("test.barrier", nil); err != nil {
		t.Fatal(err)
	}
	select {
	case <-barrier:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for peer barrier")
	}
	if len(notified) != 0 {
		t.Fatalf("pre-commit error unexpectedly emitted %d launchers.changed notification(s)", len(notified))
	}
	for _, tc := range []struct {
		method string
		body   string
		id     proto.AgyProfileID
	}{
		{assistantwire.AgyProfilesPatchRPC, `{"id":"work","enabled":false}`, "work"},
		{assistantwire.AgyProfilesDeleteRPC, `{"id":"other"}`, "other"},
	} {
		_, err := n.agyProfilesCall(tc.method, json.RawMessage(tc.body))
		var rpcErr *rpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != "agy_profile_change_failed" {
			t.Fatalf("%s = %v, want agy_profile_change_failed", tc.method, err)
		}
		select {
		case <-notified:
		case <-time.After(2 * time.Second):
			t.Fatalf("%s committed disable before drain failure without notifying launchers.changed", tc.method)
		}
		view, err := n.agyProfilesView()
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, p := range view.Profiles {
			if p.ID == tc.id {
				found = true
				if p.Enabled != proto.BoolFalse {
					t.Fatalf("%s did not persist enabled=false: %+v", tc.method, p)
				}
			}
		}
		if !found {
			t.Fatalf("profile %s missing from view after drain failure", tc.id)
		}
	}
}

// On Linux and Windows the default account's agy sign-in usually lives in the system keyring (Secret Service,
// Credential Manager), which the node does not read: without a valid token file its state is unknown, never "not
// signed in" with file isolation, and it binds no duplicate (#37938). macOS answers from the login keychain.
func TestAgyProfilesDefaultAccountSignInOffMacOS(t *testing.T) {
	home := t.TempDir()
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", agyProfileData(home))
	t.Setenv(agy.FileSignInEnv, "")
	if err := os.Unsetenv(agy.FileSignInEnv); err != nil {
		t.Fatal(err)
	}
	prevOS, prevKC := agyRuntimeGOOS, agy.KeychainStampFn
	t.Cleanup(func() { agyRuntimeGOOS, agy.KeychainStampFn = prevOS, prevKC })
	n := &Node{home: home}
	dataDir, _ := n.agyDataRootForEnv(nil)
	token := filepath.Join(dataDir, agyProfileToken)
	signIn := `{"id_token_email":"fixture` + "@" + `example.test","refresh_token":"secret-marker"}`
	if err := AddAgyProfile(home, "work", "", 0); err != nil {
		t.Fatal(err)
	}
	writeAgyProfileFixture(t, filepath.Join(agyProfileData(agyProfileHome(home, "work")), agyProfileToken), signIn)

	for _, tc := range []struct {
		name, goos, keychain, token, force string
		signedIn                           proto.OptionalBool
		isolation, duplicate               string
	}{
		{name: "linux keyring, no token file", goos: "linux", signedIn: proto.BoolUnset},
		{name: "windows credential manager, empty token file", goos: "windows", token: "", signedIn: proto.BoolUnset},
		{name: "linux valid token file", goos: "linux", token: signIn, signedIn: proto.BoolTrue, isolation: "file", duplicate: "agy"},
		{name: "windows forced file storage, no token file", goos: "windows", force: "1", signedIn: proto.BoolFalse, isolation: "file"},
		{name: "macOS keychain signed in", goos: "darwin", keychain: "keychain:fixture-account", signedIn: proto.BoolTrue, isolation: "keychain"},
		{name: "macOS keychain empty", goos: "darwin", keychain: "keychain:none", signedIn: proto.BoolFalse, isolation: "file"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			agyRuntimeGOOS = tc.goos
			agy.KeychainStampFn = func() string { return tc.keychain }
			if tc.force != "" {
				t.Setenv(agy.FileSignInEnv, tc.force)
			}
			if err := os.Remove(token); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if tc.token != "" || strings.HasPrefix(tc.name, "windows credential") {
				writeAgyProfileFixture(t, token, tc.token)
			}
			view, err := n.agyProfilesView()
			if err != nil {
				t.Fatal(err)
			}
			if len(view.Profiles) != 2 {
				t.Fatalf("profiles = %+v, want the default and work", view.Profiles)
			}
			def, work := view.Profiles[0], view.Profiles[1]
			if def.Launcher != "agy" || def.SignedIn != tc.signedIn || def.IsolationMode != tc.isolation {
				t.Fatalf("default account = %+v, want signed_in %v, isolation %q", def, tc.signedIn, tc.isolation)
			}
			if work.SignedIn != proto.BoolTrue || work.IsolationMode != "file" || work.DuplicateOf != tc.duplicate {
				t.Fatalf("named profile = %+v, want signed in, file isolation, duplicate of %q", work, tc.duplicate)
			}
			wire, err := json.Marshal(def)
			if err != nil {
				t.Fatal(err)
			}
			if tc.signedIn == proto.BoolUnset && (strings.Contains(string(wire), "signed_in") || strings.Contains(string(wire), "isolation_mode")) {
				t.Fatalf("unknown default account still sends a state: %s", wire)
			}
		})
	}
}
