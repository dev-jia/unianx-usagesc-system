package sync

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/pricing"
)

type GitHubStorage struct {
	endpoint   string
	owner      string
	repo       string
	branch     string
	rootPath   string
	token      string
	httpClient *http.Client

	mu         sync.Mutex
	treeLoaded bool
	treeETag   string
	treeBlobs  map[string]string // relPath -> blob SHA
}

func NewGitHubStorage(cfg model.SyncConfig, sec Secrets) (*GitHubStorage, error) {
	owner, repo, err := parseRepoOwnerName(cfg.Repo)
	if err != nil {
		return nil, err
	}
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	if endpoint == "" {
		endpoint = "https://api.github.com"
	}
	branch := strings.TrimSpace(cfg.Branch)
	if branch == "" {
		branch = "main"
	}
	token := strings.TrimSpace(sec.Token)
	if token == "" {
		return nil, fmt.Errorf("github PAT token is required")
	}
	return &GitHubStorage{
		endpoint:   endpoint,
		owner:      owner,
		repo:       repo,
		branch:     branch,
		rootPath:   strings.Trim(strings.TrimSpace(cfg.RootPath), "/"),
		token:      token,
		httpClient: pricing.NewHTTPClient(30*time.Second, cfg.InsecureTLS),
		treeBlobs:  make(map[string]string),
	}, nil
}

func (g *GitHubStorage) Name() string {
	return "github"
}

func (g *GitHubStorage) doJSON(ctx context.Context, method, apiPath string, body any, headers map[string]string) (*http.Response, []byte, error) {
	var bodyReader io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, nil, err
		}
		bodyReader = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, g.endpoint+apiPath, bodyReader)
	if err != nil {
		return nil, nil, err
	}
	req.Header.Set("Authorization", "Bearer "+g.token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "usagesc/0.1")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		if v != "" {
			req.Header.Set(k, v)
		}
	}
	resp, err := g.httpClient.Do(req)
	if err != nil {
		return nil, nil, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	_ = resp.Body.Close()
	if readErr != nil {
		return nil, nil, readErr
	}
	return resp, raw, nil
}

func (g *GitHubStorage) TestConnection(ctx context.Context) error {
	apiPath := fmt.Sprintf("/repos/%s/%s", url.PathEscape(g.owner), url.PathEscape(g.repo))
	resp, _, err := g.doJSON(ctx, http.MethodGet, apiPath, nil, nil)
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrAuthFailed
	case http.StatusNotFound:
		return fmt.Errorf("github repository %s/%s not found or token lacks access", g.owner, g.repo)
	case http.StatusOK:
		return nil
	default:
		return fmt.Errorf("github test returned HTTP %d", resp.StatusCode)
	}
}

func (g *GitHubStorage) stripRoot(repoPath string) (string, bool) {
	repoPath = strings.Trim(repoPath, "/")
	if g.rootPath == "" {
		return repoPath, true
	}
	if repoPath == g.rootPath {
		return "", true
	}
	prefix := g.rootPath + "/"
	if strings.HasPrefix(repoPath, prefix) {
		return strings.TrimPrefix(repoPath, prefix), true
	}
	return "", false
}

func (g *GitHubStorage) refreshTree(ctx context.Context) error {
	g.mu.Lock()
	etag := g.treeETag
	g.mu.Unlock()

	apiPath := fmt.Sprintf("/repos/%s/%s/git/trees/%s?recursive=1",
		url.PathEscape(g.owner), url.PathEscape(g.repo), url.PathEscape(g.branch))
	hdrs := map[string]string{}
	if etag != "" {
		hdrs["If-None-Match"] = etag
	}
	resp, raw, err := g.doJSON(ctx, http.MethodGet, apiPath, nil, hdrs)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrAuthFailed
	}
	if resp.StatusCode == http.StatusNotModified {
		g.mu.Lock()
		g.treeLoaded = true
		g.mu.Unlock()
		return nil
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusConflict {
		g.mu.Lock()
		g.treeLoaded = true
		g.treeETag = ""
		g.treeBlobs = make(map[string]string)
		g.mu.Unlock()
		return nil
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("github tree returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var treeResp struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(raw, &treeResp); err != nil {
		return fmt.Errorf("decode github tree: %w", err)
	}

	next := make(map[string]string)
	for _, item := range treeResp.Tree {
		if item.Type != "blob" {
			continue
		}
		if rel, ok := g.stripRoot(item.Path); ok && rel != "" {
			next[rel] = item.SHA
		}
	}
	g.mu.Lock()
	g.treeLoaded = true
	g.treeETag = resp.Header.Get("ETag")
	g.treeBlobs = next
	g.mu.Unlock()
	return nil
}

func (g *GitHubStorage) ListDevices(ctx context.Context) ([]string, error) {
	if err := g.refreshTree(ctx); err != nil {
		return nil, err
	}
	g.mu.Lock()
	defer g.mu.Unlock()

	seen := make(map[string]struct{})
	for rel := range g.treeBlobs {
		if !strings.HasPrefix(rel, "devices/") {
			continue
		}
		rest := strings.TrimPrefix(rel, "devices/")
		id, _, ok := strings.Cut(rest, "/")
		if ok && id != "" && id != "." && id != ".." {
			seen[id] = struct{}{}
		}
	}
	out := make([]string, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Strings(out)
	return out, nil
}

func (g *GitHubStorage) GetFile(ctx context.Context, relPath string, ifNoneMatch string) ([]byte, string, bool, error) {
	cleanRel, err := joinRemotePath("", relPath)
	if err != nil {
		return nil, "", false, err
	}
	g.mu.Lock()
	loaded := g.treeLoaded
	g.mu.Unlock()
	if !loaded {
		if err := g.refreshTree(ctx); err != nil {
			return nil, "", false, err
		}
	}

	g.mu.Lock()
	sha, ok := g.treeBlobs[cleanRel]
	g.mu.Unlock()
	if !ok || sha == "" {
		return nil, "", false, ErrNotFound
	}
	if ifNoneMatch != "" && ifNoneMatch == sha {
		return nil, sha, true, nil
	}

	apiPath := fmt.Sprintf("/repos/%s/%s/git/blobs/%s",
		url.PathEscape(g.owner), url.PathEscape(g.repo), url.PathEscape(sha))
	resp, raw, err := g.doJSON(ctx, http.MethodGet, apiPath, nil, nil)
	if err != nil {
		return nil, "", false, err
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", false, ErrNotFound
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, "", false, ErrAuthFailed
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", false, fmt.Errorf("github blob returned HTTP %d", resp.StatusCode)
	}

	var blob struct {
		Content  string `json:"content"`
		Encoding string `json:"encoding"`
	}
	if err := json.Unmarshal(raw, &blob); err != nil {
		return nil, "", false, fmt.Errorf("decode github blob: %w", err)
	}
	cleanedB64 := strings.ReplaceAll(strings.ReplaceAll(blob.Content, "\n", ""), "\r", "")
	data, err := base64.StdEncoding.DecodeString(cleanedB64)
	if err != nil {
		return nil, "", false, fmt.Errorf("decode github blob base64: %w", err)
	}
	return data, sha, false, nil
}

func (g *GitHubStorage) PutBatch(ctx context.Context, commitMsg string, files []BatchFile) error {
	if len(files) == 0 {
		return nil
	}
	if strings.TrimSpace(commitMsg) == "" {
		commitMsg = "sync: update usage shards"
	}

	var lastErr error
	for attempt := 0; attempt < 2; attempt++ {
		err := g.putBatchOnce(ctx, commitMsg, files)
		if err == nil {
			g.mu.Lock()
			g.treeLoaded = false
			g.treeETag = ""
			g.mu.Unlock()
			return nil
		}
		lastErr = err
		if err != ErrConflict || attempt == 1 {
			return err
		}
	}
	return lastErr
}

func (g *GitHubStorage) putBatchOnce(ctx context.Context, commitMsg string, files []BatchFile) error {
	refPath := fmt.Sprintf("/repos/%s/%s/git/ref/heads/%s",
		url.PathEscape(g.owner), url.PathEscape(g.repo), url.PathEscape(g.branch))
	resp, raw, err := g.doJSON(ctx, http.MethodGet, refPath, nil, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrAuthFailed
	}
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusConflict {
		// Empty repository with no initial commit: bootstrap schema_version.json via Contents API.
		if err := g.bootstrapEmptyRepo(ctx); err != nil {
			return err
		}
		resp, raw, err = g.doJSON(ctx, http.MethodGet, refPath, nil, nil)
		if err != nil {
			return err
		}
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("github get ref returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var refResp struct {
		Object struct {
			SHA string `json:"sha"`
		} `json:"object"`
	}
	if err := json.Unmarshal(raw, &refResp); err != nil || refResp.Object.SHA == "" {
		return fmt.Errorf("invalid github ref response")
	}
	headSHA := refResp.Object.SHA

	commitGetPath := fmt.Sprintf("/repos/%s/%s/git/commits/%s",
		url.PathEscape(g.owner), url.PathEscape(g.repo), url.PathEscape(headSHA))
	resp, raw, err = g.doJSON(ctx, http.MethodGet, commitGetPath, nil, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("github get commit returned HTTP %d", resp.StatusCode)
	}
	var commitResp struct {
		Tree struct {
			SHA string `json:"sha"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(raw, &commitResp); err != nil || commitResp.Tree.SHA == "" {
		return fmt.Errorf("invalid github commit response")
	}
	baseTreeSHA := commitResp.Tree.SHA

	var existingPaths map[string]bool
	hasDelete := false
	for _, f := range files {
		if f.Delete {
			hasDelete = true
			break
		}
	}
	if hasDelete {
		existingPaths = make(map[string]bool)
		tPath := fmt.Sprintf("/repos/%s/%s/git/trees/%s?recursive=1",
			url.PathEscape(g.owner), url.PathEscape(g.repo), url.PathEscape(baseTreeSHA))
		tResp, tRaw, err := g.doJSON(ctx, http.MethodGet, tPath, nil, nil)
		if err == nil && tResp.StatusCode == http.StatusOK {
			var tr struct {
				Tree []struct {
					Path string `json:"path"`
					Type string `json:"type"`
				} `json:"tree"`
			}
			if json.Unmarshal(tRaw, &tr) == nil {
				for _, item := range tr.Tree {
					if item.Type == "blob" {
						existingPaths[item.Path] = true
					}
				}
			}
		}
	}

	type treeEntry struct {
		Path string  `json:"path"`
		Mode string  `json:"mode"`
		Type string  `json:"type"`
		SHA  *string `json:"sha"`
	}

	entries := make([]treeEntry, 0, len(files))
	type blobJob struct {
		idx     int
		full    string
		content []byte
	}
	var jobs []blobJob
	for _, f := range files {
		full, err := joinRemotePath(g.rootPath, f.Path)
		if err != nil {
			return err
		}
		if f.Delete {
			if existingPaths != nil && !existingPaths[full] {
				continue
			}
			entries = append(entries, treeEntry{
				Path: full,
				Mode: "100644",
				Type: "blob",
				SHA:  nil,
			})
			continue
		}
		idx := len(entries)
		entries = append(entries, treeEntry{
			Path: full,
			Mode: "100644",
			Type: "blob",
		})
		jobs = append(jobs, blobJob{idx: idx, full: full, content: f.Content})
	}
	if len(entries) == 0 {
		return nil
	}

	// Upload blobs with bounded concurrency (4 goroutines).
	sem := make(chan struct{}, 4)
	var wg sync.WaitGroup
	var blobMu sync.Mutex
	var blobErr error
	for _, j := range jobs {
		wg.Add(1)
		go func(job blobJob) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()

			sha, err := g.createBlob(ctx, job.content)
			blobMu.Lock()
			if err != nil && blobErr == nil {
				blobErr = err
			} else if err == nil {
				entries[job.idx].SHA = &sha
			}
			blobMu.Unlock()
		}(j)
	}
	wg.Wait()
	if blobErr != nil {
		return blobErr
	}

	treesPath := fmt.Sprintf("/repos/%s/%s/git/trees", url.PathEscape(g.owner), url.PathEscape(g.repo))
	resp, raw, err = g.doJSON(ctx, http.MethodPost, treesPath, map[string]any{
		"base_tree": baseTreeSHA,
		"tree":      entries,
	}, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("github create tree returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var newTree struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(raw, &newTree); err != nil || newTree.SHA == "" {
		return fmt.Errorf("invalid github tree create response")
	}

	commitsPath := fmt.Sprintf("/repos/%s/%s/git/commits", url.PathEscape(g.owner), url.PathEscape(g.repo))
	resp, raw, err = g.doJSON(ctx, http.MethodPost, commitsPath, map[string]any{
		"message": commitMsg,
		"tree":    newTree.SHA,
		"parents": []string{headSHA},
	}, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("github create commit returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var newCommit struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(raw, &newCommit); err != nil || newCommit.SHA == "" {
		return fmt.Errorf("invalid github commit create response")
	}

	patchRefPath := fmt.Sprintf("/repos/%s/%s/git/refs/heads/%s",
		url.PathEscape(g.owner), url.PathEscape(g.repo), url.PathEscape(g.branch))
	resp, raw, err = g.doJSON(ctx, http.MethodPatch, patchRefPath, map[string]any{
		"sha":   newCommit.SHA,
		"force": false,
	}, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusConflict || resp.StatusCode == http.StatusUnprocessableEntity {
		return ErrConflict
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("github update ref returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}

func (g *GitHubStorage) createBlob(ctx context.Context, content []byte) (string, error) {
	blobsPath := fmt.Sprintf("/repos/%s/%s/git/blobs", url.PathEscape(g.owner), url.PathEscape(g.repo))
	resp, raw, err := g.doJSON(ctx, http.MethodPost, blobsPath, map[string]any{
		"content":  base64.StdEncoding.EncodeToString(content),
		"encoding": "base64",
	}, nil)
	if err != nil {
		return "", err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return "", ErrAuthFailed
	}
	if resp.StatusCode >= 400 {
		return "", fmt.Errorf("github create blob returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	var out struct {
		SHA string `json:"sha"`
	}
	if err := json.Unmarshal(raw, &out); err != nil || out.SHA == "" {
		return "", fmt.Errorf("invalid github blob create response")
	}
	return out.SHA, nil
}

func (g *GitHubStorage) bootstrapEmptyRepo(ctx context.Context) error {
	full, err := joinRemotePath(g.rootPath, "schema_version.json")
	if err != nil {
		return err
	}
	initDoc := []byte("{\"version\":1}\n")
	cPath := fmt.Sprintf("/repos/%s/%s/contents/%s", url.PathEscape(g.owner), url.PathEscape(g.repo), full)
	resp, raw, err := g.doJSON(ctx, http.MethodPut, cPath, map[string]any{
		"message": "chore: initialize usagesc sync store",
		"content": base64.StdEncoding.EncodeToString(initDoc),
		"branch":  g.branch,
	}, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrAuthFailed
	}
	if resp.StatusCode >= 400 {
		return fmt.Errorf("github bootstrap returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}
	return nil
}
