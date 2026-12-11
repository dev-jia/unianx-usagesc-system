package sync

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/unianx/usagesc/core/internal/config"
	"github.com/unianx/usagesc/core/internal/crypto"
	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/pricing"
	"github.com/unianx/usagesc/core/internal/store"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func newHandlerHTTPClient(h http.Handler) *http.Client {
	return &http.Client{
		Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
			cloned := req.Clone(req.Context())
			if req.Body != nil {
				raw, err := io.ReadAll(req.Body)
				_ = req.Body.Close()
				if err != nil {
					return nil, err
				}
				cloned.Body = io.NopCloser(bytes.NewReader(raw))
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, cloned)
			resp := rec.Result()
			resp.Request = req
			return resp, nil
		}),
	}
}

type memSyncStorage struct {
	mu      sync.Mutex
	files   map[string][]byte
	etags   map[string]string
	getLog  []string
	putCnt  int
	delLog  []string
}

func newMemStorage() *memSyncStorage {
	return &memSyncStorage{
		files: make(map[string][]byte),
		etags: make(map[string]string),
	}
}

func (m *memSyncStorage) Name() string { return "mem" }

func (m *memSyncStorage) TestConnection(context.Context) error { return nil }

func (m *memSyncStorage) ListDevices(context.Context) ([]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	seen := make(map[string]struct{})
	for p := range m.files {
		if strings.HasPrefix(p, "devices/") {
			rest := strings.TrimPrefix(p, "devices/")
			if id, _, ok := strings.Cut(rest, "/"); ok && id != "" {
				seen[id] = struct{}{}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

func (m *memSyncStorage) GetFile(_ context.Context, relPath string, ifNoneMatch string) ([]byte, string, bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.getLog = append(m.getLog, relPath)
	b, ok := m.files[relPath]
	if !ok {
		return nil, "", false, ErrNotFound
	}
	etag := m.etags[relPath]
	if ifNoneMatch != "" && etag != "" && ifNoneMatch == etag {
		return nil, etag, true, nil
	}
	cp := append([]byte(nil), b...)
	return cp, etag, false, nil
}

func (m *memSyncStorage) PutBatch(_ context.Context, _ string, files []BatchFile) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.putCnt++
	for _, f := range files {
		if f.Delete {
			delete(m.files, f.Path)
			delete(m.etags, f.Path)
			m.delLog = append(m.delLog, f.Path)
			continue
		}
		cp := append([]byte(nil), f.Content...)
		m.files[f.Path] = cp
		sum := sha256.Sum256(cp)
		m.etags[f.Path] = `"` + hex.EncodeToString(sum[:8]) + `"`
	}
	return nil
}

func openTestDeviceStore(t *testing.T, id, name string) (*store.Store, *config.Config) {
	t.Helper()
	dir := t.TempDir()
	cfg, err := config.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.DeviceID = id
	cfg.DeviceName = name
	cfg.Sync.Provider = "webdav"
	cfg.Sync.RootPath = "usagesc"

	st, err := store.Open(filepath.Join(dir, config.DBFileName))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	rates, err := pricing.BuiltinRates()
	if err != nil {
		t.Fatal(err)
	}
	if err := st.SeedPricingRates(context.Background(), rates); err != nil {
		t.Fatal(err)
	}
	if err := st.UpsertDevice(context.Background(), model.Device{
		DeviceID: id, DeviceName: name, OS: "linux", Arch: "amd64", IsLocal: true, LastSeenMS: time.Now().UnixMilli(),
	}); err != nil {
		t.Fatal(err)
	}
	return st, cfg
}

func TestTwoDeviceConcurrentZeroConflictPushPull(t *testing.T) {
	ctx := context.Background()
	mem := newMemStorage()
	stA, cfgA := openTestDeviceStore(t, "dev-a", "laptop-a")
	stB, cfgB := openTestDeviceStore(t, "dev-b", "workstation-b")

	ts := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC).UnixMilli()
	evA := model.UsageEvent{
		DeviceID: "dev-a", Tool: "claudecode", ExternalID: "a-1", TimestampMS: ts,
		MonthKey: "2026-12", DayKey: "2026-12-10", SessionIDHash: "sess-a",
		ProjectTag: "proj-alpha", Model: "claude-sonnet-4-5", Provider: "anthropic",
		InputTokens: 1000, OutputTokens: 500, ComputedCostUSD: 0.0105,
	}
	evB := model.UsageEvent{
		DeviceID: "dev-b", Tool: "codex", ExternalID: "b-1", TimestampMS: ts + 60_000,
		MonthKey: "2026-12", DayKey: "2026-12-10", SessionIDHash: "sess-b",
		ProjectTag: "proj-beta", Model: "gpt-5-codex", Provider: "openai",
		InputTokens: 2000, OutputTokens: 300, ComputedCostUSD: 0.0055,
	}
	if _, err := stA.UpsertEvents(ctx, []model.UsageEvent{evA}, true); err != nil {
		t.Fatal(err)
	}
	if _, err := stB.UpsertEvents(ctx, []model.UsageEvent{evB}, true); err != nil {
		t.Fatal(err)
	}

	engA := &Engine{Store: stA, Config: cfgA, Storage: mem, PBKDF2Iterations: crypto.MinIterations}
	engB := &Engine{Store: stB, Config: cfgB, Storage: mem, PBKDF2Iterations: crypto.MinIterations}

	// Concurrent push from both devices: zero conflicts because per-device subdirs are disjoint.
	var wg sync.WaitGroup
	var errA, errB error
	wg.Add(2)
	go func() {
		defer wg.Done()
		_, errA = engA.Sync(ctx, Options{Push: true})
	}()
	go func() {
		defer wg.Done()
		_, errB = engB.Sync(ctx, Options{Push: true})
	}()
	wg.Wait()
	if errA != nil || errB != nil {
		t.Fatalf("concurrent push failed: errA=%v errB=%v", errA, errB)
	}

	// Both devices pull each other.
	repA, err := engA.Sync(ctx, Options{Pull: true})
	if err != nil {
		t.Fatalf("pull A: %v", err)
	}
	repB, err := engB.Sync(ctx, Options{Pull: true})
	if err != nil {
		t.Fatalf("pull B: %v", err)
	}
	if repA.PulledEvents != 1 || repB.PulledEvents != 1 {
		t.Fatalf("unexpected pulled events: repA=%+v repB=%+v", repA, repB)
	}

	cntA, _ := stA.TotalEventCount(ctx)
	cntB, _ := stB.TotalEventCount(ctx)
	if cntA != 2 || cntB != 2 {
		t.Fatalf("expected 2 total events on both devices, got A=%d B=%d", cntA, cntB)
	}
	dirtyA, _ := stA.DirtyMonthsCount(ctx)
	dirtyB, _ := stB.DirtyMonthsCount(ctx)
	if dirtyA != 0 || dirtyB != 0 {
		t.Fatalf("expected dirty shards cleared after push & pull (remote pull must not mark dirty), got A=%d B=%d", dirtyA, dirtyB)
	}

	// Second pull should skip via index ETag/SHA without re-downloading.
	repA2, err := engA.Sync(ctx, Options{Pull: true})
	if err != nil {
		t.Fatal(err)
	}
	if repA2.PulledEvents != 0 || repA2.PulledShards != 0 {
		t.Fatalf("expected second pull to skip unchanged index/shards, got %+v", repA2)
	}
}

func TestE2EELifecycleRotationAndWrongPassphraseInstantReject(t *testing.T) {
	ctx := context.Background()
	mem := newMemStorage()
	stA, cfgA := openTestDeviceStore(t, "dev-a", "laptop-a")
	stB, cfgB := openTestDeviceStore(t, "dev-b", "laptop-b")

	ts := time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC).UnixMilli()
	if _, err := stA.UpsertEvents(ctx, []model.UsageEvent{{
		DeviceID: "dev-a", Tool: "claudecode", ExternalID: "sec-1", TimestampMS: ts,
		MonthKey: "2026-12", DayKey: "2026-12-10", SessionIDHash: "s1",
		ProjectTag: "secret-project-xyz", Model: "claude-sonnet-4-5", Provider: "anthropic",
		InputTokens: 500, OutputTokens: 200,
	}}, true); err != nil {
		t.Fatal(err)
	}

	// 1. Plaintext push first.
	engA := &Engine{Store: stA, Config: cfgA, Storage: mem, PBKDF2Iterations: crypto.MinIterations}
	if _, err := engA.Sync(ctx, Options{Push: true}); err != nil {
		t.Fatal(err)
	}
	if _, ok := mem.files["devices/dev-a/shards/2026-12.jsonl.gz"]; !ok {
		t.Fatalf("expected plaintext shard uploaded")
	}

	// 2. Enable E2EE on Device A and push -> uploads .enc and deletes stale .jsonl.gz.
	cfgA.Sync.E2EEEnabled = true
	engA.Secrets = Secrets{E2EEPassphrase: "alpha-secret-passphrase"}
	repEnc, err := engA.Sync(ctx, Options{Push: true})
	if err != nil {
		t.Fatalf("enable E2EE push failed: %v", err)
	}
	if repEnc.DeletedStale != 1 {
		t.Fatalf("expected 1 stale plaintext shard deleted, got %d", repEnc.DeletedStale)
	}
	if _, stillPlain := mem.files["devices/dev-a/shards/2026-12.jsonl.gz"]; stillPlain {
		t.Fatalf("plaintext shard should have been deleted when enabling E2EE")
	}
	encBlob, ok := mem.files["devices/dev-a/shards/2026-12.jsonl.gz.enc"]
	if !ok || string(encBlob[:8]) != crypto.Magic {
		t.Fatalf("expected encrypted USAGSC01 shard on remote")
	}
	if strings.Contains(string(encBlob), "secret-project-xyz") || strings.Contains(string(encBlob), "claude-sonnet-4-5") {
		t.Fatalf("encrypted shard must not leak plaintext strings")
	}

	// 3. Device B tries Pull with WRONG passphrase -> rejected at meta.json key_check WITHOUT fetching shard.
	mem.mu.Lock()
	mem.getLog = nil
	mem.mu.Unlock()
	engWrong := &Engine{
		Store: stB, Config: cfgB, Storage: mem,
		Secrets: Secrets{E2EEPassphrase: "wrong-pass"}, PBKDF2Iterations: crypto.MinIterations,
	}
	_, err = engWrong.Sync(ctx, Options{Pull: true})
	if !errors.Is(err, crypto.ErrWrongPassphrase) {
		t.Fatalf("expected ErrWrongPassphrase, got %v", err)
	}
	mem.mu.Lock()
	for _, p := range mem.getLog {
		if strings.Contains(p, "shards/") {
			t.Fatalf("wrong passphrase must abort at key_check before downloading shards, saw GET %s", p)
		}
	}
	mem.mu.Unlock()

	// 4. Device B pulls with CORRECT passphrase.
	engB := &Engine{
		Store: stB, Config: cfgB, Storage: mem,
		Secrets: Secrets{E2EEPassphrase: "alpha-secret-passphrase"}, PBKDF2Iterations: crypto.MinIterations,
	}
	repB, err := engB.Sync(ctx, Options{Pull: true})
	if err != nil || repB.PulledEvents != 1 {
		t.Fatalf("pull B with valid passphrase failed: rep=%+v err=%v", repB, err)
	}

	// 5. Device A rotates passphrase -> old passphrase rejected immediately.
	engA.Secrets.E2EEPassphrase = "beta-rotated-passphrase"
	if _, err := engA.Sync(ctx, Options{Push: true}); err != nil {
		t.Fatalf("rotate passphrase push failed: %v", err)
	}
	if _, err := engB.Sync(ctx, Options{Pull: true}); !errors.Is(err, crypto.ErrWrongPassphrase) {
		t.Fatalf("old passphrase must fail after rotation, got %v", err)
	}

	// 6. Device A disables E2EE -> re-uploads plaintext and deletes stale .enc shard.
	cfgA.Sync.E2EEEnabled = false
	engA.Secrets.E2EEPassphrase = ""
	repPlain, err := engA.Sync(ctx, Options{Push: true})
	if err != nil || repPlain.DeletedStale != 1 {
		t.Fatalf("disable E2EE failed: rep=%+v err=%v", repPlain, err)
	}
	if _, stillEnc := mem.files["devices/dev-a/shards/2026-12.jsonl.gz.enc"]; stillEnc {
		t.Fatalf("encrypted shard should be deleted after disabling E2EE")
	}
	if _, ok := mem.files["devices/dev-a/shards/2026-12.jsonl.gz"]; !ok {
		t.Fatalf("expected plaintext shard restored")
	}
}

func TestWebDAVStorageWithRateLimitAndETag(t *testing.T) {
	var mu sync.Mutex
	files := make(map[string][]byte)
	var putAttempts atomic.Int32

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "alice" || pass != "app-secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		p := strings.TrimPrefix(r.URL.Path, "/dav/")
		p = strings.Trim(p, "/")

		switch r.Method {
		case "PROPFIND":
			if r.Header.Get("Depth") == "0" {
				w.WriteHeader(http.StatusMultiStatus)
				return
			}
			mu.Lock()
			dirs := make(map[string]struct{})
			for k := range files {
				if strings.HasPrefix(k, "usagesc/devices/") {
					rest := strings.TrimPrefix(k, "usagesc/devices/")
					if id, _, has := strings.Cut(rest, "/"); has {
						dirs[id] = struct{}{}
					}
				}
			}
			mu.Unlock()
			var b strings.Builder
			b.WriteString(`<?xml version="1.0" encoding="utf-8"?><D:multistatus xmlns:D="DAV:">`)
			b.WriteString(`<D:response><D:href>/dav/usagesc/devices/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop></D:propstat></D:response>`)
			for id := range dirs {
				fmt.Fprintf(&b, `<D:response><D:href>/dav/usagesc/devices/%s/</D:href><D:propstat><D:prop><D:resourcetype><D:collection/></D:resourcetype></D:prop></D:propstat></D:response>`, id)
			}
			b.WriteString(`</D:multistatus>`)
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(b.String()))
		case "MKCOL":
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			if putAttempts.Add(1) == 1 {
				w.Header().Set("Retry-After", "0")
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			body, _ := io.ReadAll(r.Body)
			mu.Lock()
			files[p] = body
			mu.Unlock()
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			mu.Lock()
			data, exists := files[p]
			mu.Unlock()
			if !exists {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			sum := sha256.Sum256(data)
			etag := `"` + hex.EncodeToString(sum[:8]) + `"`
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", etag)
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(data)
		case http.MethodDelete:
			mu.Lock()
			delete(files, p)
			mu.Unlock()
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	st, err := NewWebDAVStorage(model.SyncConfig{
		Provider: "webdav",
		Endpoint: "https://dav.example.test/dav",
		RootPath: "usagesc",
	}, Secrets{Username: "alice", Token: "app-secret"})
	if err != nil {
		t.Fatal(err)
	}
	st.httpClient = newHandlerHTTPClient(handler)
	st.minInterval = 0 // Speed up unit test.

	ctx := context.Background()
	if err := st.TestConnection(ctx); err != nil {
		t.Fatalf("TestConnection: %v", err)
	}
	err = st.PutBatch(ctx, "", []BatchFile{
		{Path: "devices/dev-w1/meta.json", Content: []byte(`{"device_id":"dev-w1"}`)},
		{Path: "devices/dev-w1/stale.txt", Delete: true},
	})
	if err != nil {
		t.Fatalf("PutBatch with 429 retry: %v", err)
	}
	if putAttempts.Load() != 2 {
		t.Fatalf("expected 1 retry after 429 (total 2 PUT attempts), got %d", putAttempts.Load())
	}

	devs, err := st.ListDevices(ctx)
	if err != nil || len(devs) != 1 || devs[0] != "dev-w1" {
		t.Fatalf("ListDevices got %v err=%v", devs, err)
	}
	got, etag, notMod, err := st.GetFile(ctx, "devices/dev-w1/meta.json", "")
	if err != nil || notMod || string(got) != `{"device_id":"dev-w1"}` {
		t.Fatalf("GetFile failed: got=%q notMod=%v err=%v", got, notMod, err)
	}
	_, _, notMod2, err := st.GetFile(ctx, "devices/dev-w1/meta.json", etag)
	if err != nil || !notMod2 {
		t.Fatalf("expected 304 Not Modified on matching ETag, got notMod=%v err=%v", notMod2, err)
	}
}

func TestGitHubSingleCommitBatchAndETagPull(t *testing.T) {
	var mu sync.Mutex
	headSHA := "commit-0"
	baseTreeSHA := "tree-0"
	treeFiles := map[string][]byte{}
	blobs := map[string][]byte{}
	var commitCreates atomic.Int32
	var refConflicts atomic.Int32
	seq := 0

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer gh-pat-123" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/sync":
			_ = json.NewEncoder(w).Encode(map[string]any{"full_name": "octo/sync"})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/sync/git/ref/heads/main":
			_ = json.NewEncoder(w).Encode(map[string]any{"object": map[string]string{"sha": headSHA}})
		case r.Method == http.MethodGet && r.URL.Path == "/repos/octo/sync/git/commits/"+headSHA:
			_ = json.NewEncoder(w).Encode(map[string]any{"tree": map[string]string{"sha": baseTreeSHA}})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/sync/git/blobs":
			var req struct{ Content string `json:"content"` }
			_ = json.NewDecoder(r.Body).Decode(&req)
			raw, _ := base64.StdEncoding.DecodeString(req.Content)
			seq++
			sha := fmt.Sprintf("blob-%d", seq)
			blobs[sha] = raw
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": sha})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/sync/git/trees":
			var req struct {
				Tree []struct {
					Path string  `json:"path"`
					SHA  *string `json:"sha"`
				} `json:"tree"`
			}
			_ = json.NewDecoder(r.Body).Decode(&req)
			for _, item := range req.Tree {
				if item.SHA == nil {
					delete(treeFiles, item.Path)
				} else {
					treeFiles[item.Path] = blobs[*item.SHA]
				}
			}
			seq++
			baseTreeSHA = fmt.Sprintf("tree-%d", seq)
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": baseTreeSHA})
		case r.Method == http.MethodPost && r.URL.Path == "/repos/octo/sync/git/commits":
			commitCreates.Add(1)
			seq++
			headSHA = fmt.Sprintf("commit-%d", seq)
			_ = json.NewEncoder(w).Encode(map[string]string{"sha": headSHA})
		case r.Method == http.MethodPatch && r.URL.Path == "/repos/octo/sync/git/refs/heads/main":
			if refConflicts.Add(1) == 1 {
				// Simulate 1 fast-forward conflict retry.
				w.WriteHeader(http.StatusConflict)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"ref": "refs/heads/main"})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/octo/sync/git/trees/"):
			etag := `"tree-etag-` + baseTreeSHA + `"`
			if r.Header.Get("If-None-Match") == etag {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			var items []map[string]string
			for p, b := range treeFiles {
				sum := sha256.Sum256(b)
				bsha := hex.EncodeToString(sum[:8])
				blobs[bsha] = b
				items = append(items, map[string]string{"path": p, "type": "blob", "sha": bsha})
			}
			w.Header().Set("ETag", etag)
			_ = json.NewEncoder(w).Encode(map[string]any{"tree": items})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/repos/octo/sync/git/blobs/"):
			sha := strings.TrimPrefix(r.URL.Path, "/repos/octo/sync/git/blobs/")
			b, ok := blobs[sha]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{
				"content":  base64.StdEncoding.EncodeToString(b),
				"encoding": "base64",
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	})

	gh, err := NewGitHubStorage(model.SyncConfig{
		Provider: "github",
		Endpoint: "https://api.github.test",
		Repo:     "octo/sync",
		Branch:   "main",
		RootPath: "usagesc",
	}, Secrets{Token: "gh-pat-123"})
	if err != nil {
		t.Fatal(err)
	}
	gh.httpClient = newHandlerHTTPClient(handler)

	ctx := context.Background()
	if err := gh.TestConnection(ctx); err != nil {
		t.Fatal(err)
	}
	err = gh.PutBatch(ctx, "sync: 3 files", []BatchFile{
		{Path: "schema_version.json", Content: []byte(`{"version":1}`)},
		{Path: "devices/dev-gh1/meta.json", Content: []byte(`{"device_id":"dev-gh1"}`)},
		{Path: "devices/dev-gh1/index.json", Content: []byte(`{"shards":{}}`)},
	})
	if err != nil {
		t.Fatalf("GitHub PutBatch: %v", err)
	}
	// 1 commit on initial attempt + 1 commit on 409 conflict retry = 2 calls, zero extra commits per file.
	if commitCreates.Load() != 2 {
		t.Fatalf("expected 1 commit per batch attempt (2 total incl retry), got %d", commitCreates.Load())
	}

	devs, err := gh.ListDevices(ctx)
	if err != nil || len(devs) != 1 || devs[0] != "dev-gh1" {
		t.Fatalf("ListDevices: %v err=%v", devs, err)
	}
	data, etag, notMod, err := gh.GetFile(ctx, "devices/dev-gh1/meta.json", "")
	if err != nil || notMod || string(data) != `{"device_id":"dev-gh1"}` {
		t.Fatalf("GetFile failed: %q err=%v", data, err)
	}
	_, _, notMod2, err := gh.GetFile(ctx, "devices/dev-gh1/meta.json", etag)
	if err != nil || !notMod2 {
		t.Fatalf("expected blob ETag cache hit, got notMod=%v err=%v", notMod2, err)
	}
}

func TestGiteaBatchAndSequentialFallback(t *testing.T) {
	for _, disableBatch := range []bool{false, true} {
		t.Run(fmt.Sprintf("fallback=%v", disableBatch), func(t *testing.T) {
			var mu sync.Mutex
			repoFiles := map[string][]byte{}
			var batchCalls, singleCalls atomic.Int32

			handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "token gt-tok-1" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				mu.Lock()
				defer mu.Unlock()
				switch {
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/me/usage":
					_ = json.NewEncoder(w).Encode(map[string]string{"full_name": "me/usage"})
				case r.Method == http.MethodGet && r.URL.Path == "/api/v1/repos/me/usage/git/trees/main":
					var items []map[string]string
					for p, b := range repoFiles {
						sum := sha256.Sum256(b)
						items = append(items, map[string]string{"path": p, "type": "blob", "sha": hex.EncodeToString(sum[:8])})
					}
					_ = json.NewEncoder(w).Encode(map[string]any{"tree": items})
				case r.Method == http.MethodPost && r.URL.Path == "/api/v1/repos/me/usage/contents":
					batchCalls.Add(1)
					if disableBatch {
						w.WriteHeader(http.StatusNotFound)
						return
					}
					var req struct {
						Files []giteaBatchOp `json:"files"`
					}
					_ = json.NewDecoder(r.Body).Decode(&req)
					for _, f := range req.Files {
						if f.Operation == "delete" {
							delete(repoFiles, f.Path)
						} else {
							raw, _ := base64.StdEncoding.DecodeString(f.Content)
							repoFiles[f.Path] = raw
						}
					}
					w.WriteHeader(http.StatusCreated)
				case strings.HasPrefix(r.URL.Path, "/api/v1/repos/me/usage/contents/"):
					rel := strings.TrimPrefix(r.URL.Path, "/api/v1/repos/me/usage/contents/")
					if r.Method == http.MethodGet {
						b, ok := repoFiles[rel]
						if !ok {
							w.WriteHeader(http.StatusNotFound)
							return
						}
						sum := sha256.Sum256(b)
						_ = json.NewEncoder(w).Encode(map[string]string{
							"sha":     hex.EncodeToString(sum[:8]),
							"content": base64.StdEncoding.EncodeToString(b),
						})
						return
					}
					singleCalls.Add(1)
					var req struct{ Content string `json:"content"` }
					_ = json.NewDecoder(r.Body).Decode(&req)
					raw, _ := base64.StdEncoding.DecodeString(req.Content)
					repoFiles[rel] = raw
					w.WriteHeader(http.StatusCreated)
				default:
					w.WriteHeader(http.StatusNotFound)
				}
			})

			gt, err := NewGiteaStorage(model.SyncConfig{
				Provider:    "gitea",
				Endpoint:    "https://gitea.example.test",
				Repo:        "me/usage",
				Branch:      "main",
				RootPath:    "usagesc",
				InsecureTLS: true,
			}, Secrets{Token: "gt-tok-1"})
			if err != nil {
				t.Fatal(err)
			}
			gt.httpClient = newHandlerHTTPClient(handler)

			ctx := context.Background()
			if err := gt.PutBatch(ctx, "sync commit", []BatchFile{
				{Path: "devices/dev-gt/meta.json", Content: []byte(`{"device_id":"dev-gt"}`)},
				{Path: "devices/dev-gt/index.json", Content: []byte(`{"shards":{}}`)},
			}); err != nil {
				t.Fatalf("Gitea PutBatch: %v", err)
			}
			if !disableBatch && (batchCalls.Load() != 1 || singleCalls.Load() != 0) {
				t.Fatalf("expected single batch commit, got batch=%d single=%d", batchCalls.Load(), singleCalls.Load())
			}
			if disableBatch && singleCalls.Load() != 2 {
				t.Fatalf("expected sequential fallback of 2 files, got %d", singleCalls.Load())
			}
			devs, err := gt.ListDevices(ctx)
			if err != nil || len(devs) != 1 || devs[0] != "dev-gt" {
				t.Fatalf("ListDevices: %v err=%v", devs, err)
			}
		})
	}
}

func TestWebDAVHTTP409MissingRootAndEnsureRoot(t *testing.T) {
	var mu sync.Mutex
	dirs := map[string]bool{"/dav/": true}
	files := map[string][]byte{}
	var mkcolRootCount atomic.Int32

	parentDir := func(p string) string {
		trimmed := strings.TrimSuffix(p, "/")
		idx := strings.LastIndex(trimmed, "/")
		if idx <= 0 {
			return "/"
		}
		return trimmed[:idx+1]
	}

	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		mu.Lock()
		defer mu.Unlock()
		switch r.Method {
		case "PROPFIND":
			if !dirs[p] {
				// Simulate Nutstore/Alist returning 409 when parent/target collection does not exist yet.
				w.WriteHeader(http.StatusConflict)
				return
			}
			w.Header().Set("Content-Type", "application/xml")
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = w.Write([]byte(`<D:multistatus xmlns:D="DAV:"></D:multistatus>`))
		case "MKCOL":
			col := p
			if !strings.HasSuffix(col, "/") {
				col += "/"
			}
			if col == "/dav/usagesc/" {
				mkcolRootCount.Add(1)
			}
			if !dirs[parentDir(col)] {
				w.WriteHeader(http.StatusConflict)
				return
			}
			if dirs[col] {
				w.WriteHeader(http.StatusMethodNotAllowed)
				return
			}
			dirs[col] = true
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			if !dirs[parentDir(p)] {
				w.WriteHeader(http.StatusConflict)
				return
			}
			b, ok := files[p]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write(b)
		case http.MethodPut:
			if !dirs[parentDir(p)] {
				w.WriteHeader(http.StatusConflict)
				return
			}
			body, _ := io.ReadAll(r.Body)
			files[p] = body
			w.WriteHeader(http.StatusCreated)
		case http.MethodDelete:
			if !dirs[parentDir(p)] {
				w.WriteHeader(http.StatusConflict)
				return
			}
			delete(files, p)
			w.WriteHeader(http.StatusNoContent)
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	})

	st, err := NewWebDAVStorage(model.SyncConfig{
		Provider: "webdav",
		Endpoint: "https://dav.example.test/dav",
		RootPath: "usagesc",
	}, Secrets{Username: "alice", Token: "app-secret"})
	if err != nil {
		t.Fatal(err)
	}
	st.httpClient = newHandlerHTTPClient(handler)
	st.minInterval = 0

	ctx := context.Background()
	// Before root directory exists, 409 responses on read/list should be treated as missing/empty.
	devs, err := st.ListDevices(ctx)
	if err != nil || len(devs) != 0 {
		t.Fatalf("ListDevices on 409 root: devs=%v err=%v", devs, err)
	}
	if _, _, _, err := st.GetFile(ctx, "schema_version.json", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetFile on 409 root expected ErrNotFound, got %v", err)
	}
	if err := st.PutBatch(ctx, "", []BatchFile{{Path: "devices/dev-missing/old.txt", Delete: true}}); err != nil {
		t.Fatalf("PutBatch delete on 409 dir should succeed, got %v", err)
	}

	// Full engine push + pull should call EnsureRoot before probing schema_version.json and succeed.
	storeA, cfgA := openTestDeviceStore(t, "dev-w409", "win-box")
	ts := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC).UnixMilli()
	if _, err := storeA.UpsertEvents(ctx, []model.UsageEvent{{
		DeviceID: "dev-w409", Tool: "claudecode", ExternalID: "w-1", TimestampMS: ts,
		MonthKey: "2026-12", DayKey: "2026-12-11", SessionIDHash: "s1",
		ProjectTag: "proj", Model: "claude-sonnet-4-5", Provider: "anthropic",
		InputTokens: 100, OutputTokens: 50, ComputedCostUSD: 0.001,
	}}, true); err != nil {
		t.Fatal(err)
	}

	eng := &Engine{Store: storeA, Config: cfgA, Storage: st}
	rep, err := eng.Sync(ctx, Options{Push: true, Pull: true})
	if err != nil {
		t.Fatalf("Engine.Sync against 409 WebDAV root failed: %v", err)
	}
	if mkcolRootCount.Load() == 0 {
		t.Fatalf("expected EnsureRoot to MKCOL /dav/usagesc/")
	}
	if rep.PushedShards != 1 {
		t.Fatalf("expected 1 pushed shard, got %+v", rep)
	}
	if _, ok := files["/dav/usagesc/schema_version.json"]; !ok {
		t.Fatalf("expected schema_version.json to be uploaded")
	}
}
