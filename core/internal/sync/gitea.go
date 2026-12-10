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
	"time"

	"github.com/unianx/usagesc/core/internal/model"
	"github.com/unianx/usagesc/core/internal/pricing"
)

type GiteaStorage struct {
	endpoint   string
	owner      string
	repo       string
	branch     string
	rootPath   string
	token      string
	httpClient *http.Client
}

func NewGiteaStorage(cfg model.SyncConfig, sec Secrets) (*GiteaStorage, error) {
	endpoint := strings.TrimRight(strings.TrimSpace(cfg.Endpoint), "/")
	if endpoint == "" {
		return nil, fmt.Errorf("gitea instance endpoint is required")
	}
	owner, repo, err := parseRepoOwnerName(cfg.Repo)
	if err != nil {
		return nil, err
	}
	branch := strings.TrimSpace(cfg.Branch)
	if branch == "" {
		branch = "main"
	}
	token := strings.TrimSpace(sec.Token)
	if token == "" {
		return nil, fmt.Errorf("gitea API token is required")
	}
	return &GiteaStorage{
		endpoint:   endpoint,
		owner:      owner,
		repo:       repo,
		branch:     branch,
		rootPath:   strings.Trim(strings.TrimSpace(cfg.RootPath), "/"),
		token:      token,
		httpClient: pricing.NewHTTPClient(30*time.Second, cfg.InsecureTLS),
	}, nil
}

func (g *GiteaStorage) Name() string {
	return "gitea"
}

func (g *GiteaStorage) doJSON(ctx context.Context, method, apiPath string, body any, headers map[string]string) (*http.Response, []byte, error) {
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
	req.Header.Set("Authorization", "token "+g.token)
	req.Header.Set("Accept", "application/json")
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

func (g *GiteaStorage) TestConnection(ctx context.Context) error {
	apiPath := fmt.Sprintf("/api/v1/repos/%s/%s", url.PathEscape(g.owner), url.PathEscape(g.repo))
	resp, _, err := g.doJSON(ctx, http.MethodGet, apiPath, nil, nil)
	if err != nil {
		return err
	}
	switch resp.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrAuthFailed
	case http.StatusNotFound:
		return fmt.Errorf("gitea repository %s/%s not found or token lacks access", g.owner, g.repo)
	case http.StatusOK:
		return nil
	default:
		return fmt.Errorf("gitea test returned HTTP %d", resp.StatusCode)
	}
}

func (g *GiteaStorage) existingFileSHAs(ctx context.Context) (map[string]string, bool) {
	treePath := fmt.Sprintf("/api/v1/repos/%s/%s/git/trees/%s?recursive=1",
		url.PathEscape(g.owner), url.PathEscape(g.repo), url.PathEscape(g.branch))
	resp, raw, err := g.doJSON(ctx, http.MethodGet, treePath, nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		return nil, false
	}
	var tr struct {
		Tree []struct {
			Path string `json:"path"`
			Type string `json:"type"`
			SHA  string `json:"sha"`
		} `json:"tree"`
	}
	if err := json.Unmarshal(raw, &tr); err != nil {
		return nil, false
	}
	out := make(map[string]string, len(tr.Tree))
	for _, item := range tr.Tree {
		if item.Type == "blob" {
			out[strings.Trim(item.Path, "/")] = item.SHA
		}
	}
	return out, true
}

func (g *GiteaStorage) ListDevices(ctx context.Context) ([]string, error) {
	seen := make(map[string]struct{})
	if blobs, ok := g.existingFileSHAs(ctx); ok {
		for p := range blobs {
			rel := p
			if g.rootPath != "" {
				pref := g.rootPath + "/"
				if !strings.HasPrefix(p, pref) {
					continue
				}
				rel = strings.TrimPrefix(p, pref)
			}
			if strings.HasPrefix(rel, "devices/") {
				rest := strings.TrimPrefix(rel, "devices/")
				if id, _, has := strings.Cut(rest, "/"); has && id != "" {
					seen[id] = struct{}{}
				}
			}
		}
	} else {
		fullDevices, err := joinRemotePath(g.rootPath, "devices")
		if err != nil {
			return nil, err
		}
		apiPath := fmt.Sprintf("/api/v1/repos/%s/%s/contents/%s?ref=%s",
			url.PathEscape(g.owner), url.PathEscape(g.repo), fullDevices, url.QueryEscape(g.branch))
		resp, raw, err := g.doJSON(ctx, http.MethodGet, apiPath, nil, nil)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return nil, ErrAuthFailed
		}
		if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusConflict {
			return nil, nil
		}
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("gitea contents returned HTTP %d", resp.StatusCode)
		}
		var entries []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		}
		if err := json.Unmarshal(raw, &entries); err == nil {
			for _, e := range entries {
				if e.Type == "dir" && e.Name != "" {
					seen[e.Name] = struct{}{}
				}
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

func (g *GiteaStorage) GetFile(ctx context.Context, relPath string, ifNoneMatch string) ([]byte, string, bool, error) {
	full, err := joinRemotePath(g.rootPath, relPath)
	if err != nil {
		return nil, "", false, err
	}
	apiPath := fmt.Sprintf("/api/v1/repos/%s/%s/contents/%s?ref=%s",
		url.PathEscape(g.owner), url.PathEscape(g.repo), full, url.QueryEscape(g.branch))
	hdrs := map[string]string{}
	if ifNoneMatch != "" {
		hdrs["If-None-Match"] = ifNoneMatch
	}
	resp, raw, err := g.doJSON(ctx, http.MethodGet, apiPath, nil, hdrs)
	if err != nil {
		return nil, "", false, err
	}
	if resp.StatusCode == http.StatusNotModified {
		return nil, ifNoneMatch, true, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		return nil, "", false, ErrNotFound
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return nil, "", false, ErrAuthFailed
	}
	if resp.StatusCode != http.StatusOK {
		return nil, "", false, fmt.Errorf("gitea get %s returned HTTP %d", relPath, resp.StatusCode)
	}

	var doc struct {
		SHA     string `json:"sha"`
		Content string `json:"content"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, "", false, fmt.Errorf("decode gitea content: %w", err)
	}
	if ifNoneMatch != "" && doc.SHA != "" && ifNoneMatch == doc.SHA {
		return nil, doc.SHA, true, nil
	}
	cleaned := strings.ReplaceAll(strings.ReplaceAll(doc.Content, "\n", ""), "\r", "")
	data, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return nil, "", false, fmt.Errorf("decode gitea base64: %w", err)
	}
	return data, doc.SHA, false, nil
}

func (g *GiteaStorage) lookupSingleFileSHA(ctx context.Context, fullPath string) (string, bool) {
	apiPath := fmt.Sprintf("/api/v1/repos/%s/%s/contents/%s?ref=%s",
		url.PathEscape(g.owner), url.PathEscape(g.repo), fullPath, url.QueryEscape(g.branch))
	resp, raw, err := g.doJSON(ctx, http.MethodGet, apiPath, nil, nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		return "", false
	}
	var doc struct {
		SHA string `json:"sha"`
	}
	if json.Unmarshal(raw, &doc) == nil && doc.SHA != "" {
		return doc.SHA, true
	}
	return "", false
}

type giteaBatchOp struct {
	Operation string `json:"operation"`
	Path      string `json:"path"`
	Content   string `json:"content,omitempty"`
	SHA       string `json:"sha,omitempty"`
}

func (g *GiteaStorage) PutBatch(ctx context.Context, commitMsg string, files []BatchFile) error {
	if len(files) == 0 {
		return nil
	}
	if strings.TrimSpace(commitMsg) == "" {
		commitMsg = "sync: update usage shards"
	}

	existingSHAs, hasTree := g.existingFileSHAs(ctx)
	var ops []giteaBatchOp
	for _, f := range files {
		full, err := joinRemotePath(g.rootPath, f.Path)
		if err != nil {
			return err
		}
		var sha string
		var exists bool
		if hasTree {
			sha, exists = existingSHAs[full]
		} else {
			sha, exists = g.lookupSingleFileSHA(ctx, full)
		}
		if f.Delete {
			if !exists {
				continue
			}
			ops = append(ops, giteaBatchOp{
				Operation: "delete",
				Path:      full,
				SHA:       sha,
			})
			continue
		}
		opName := "create"
		if exists && sha != "" {
			opName = "update"
		}
		ops = append(ops, giteaBatchOp{
			Operation: opName,
			Path:      full,
			Content:   base64.StdEncoding.EncodeToString(f.Content),
			SHA:       sha,
		})
	}
	if len(ops) == 0 {
		return nil
	}

	// Primary: Gitea >= 1.19 single-commit batch contents endpoint.
	batchPath := fmt.Sprintf("/api/v1/repos/%s/%s/contents", url.PathEscape(g.owner), url.PathEscape(g.repo))
	resp, raw, err := g.doJSON(ctx, http.MethodPost, batchPath, map[string]any{
		"branch":  g.branch,
		"message": commitMsg,
		"files":   ops,
	}, nil)
	if err != nil {
		return err
	}
	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return ErrAuthFailed
	}
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusCreated {
		return nil
	}
	if resp.StatusCode != http.StatusNotFound && resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusNotImplemented {
		return fmt.Errorf("gitea batch contents returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	// Fallback for older Gitea servers: sequential create/update/delete calls.
	for _, op := range ops {
		singlePath := fmt.Sprintf("/api/v1/repos/%s/%s/contents/%s",
			url.PathEscape(g.owner), url.PathEscape(g.repo), op.Path)
		var method string
		payload := map[string]any{
			"branch":  g.branch,
			"message": commitMsg,
		}
		switch op.Operation {
		case "delete":
			method = http.MethodDelete
			payload["sha"] = op.SHA
		case "update":
			method = http.MethodPut
			payload["content"] = op.Content
			payload["sha"] = op.SHA
		default:
			method = http.MethodPost
			payload["content"] = op.Content
		}
		sResp, sRaw, err := g.doJSON(ctx, method, singlePath, payload, nil)
		if err != nil {
			return err
		}
		if sResp.StatusCode == http.StatusUnauthorized || sResp.StatusCode == http.StatusForbidden {
			return ErrAuthFailed
		}
		if sResp.StatusCode >= 400 {
			return fmt.Errorf("gitea %s %s returned HTTP %d: %s", method, op.Path, sResp.StatusCode, strings.TrimSpace(string(sRaw)))
		}
	}
	return nil
}
