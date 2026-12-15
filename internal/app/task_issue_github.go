// [INPUT]: 操作者明确指定的 Cairn 公开 Issue 编号。
// [OUTPUT]: 限定字段的身份与状态摘要；不含标题、正文、评论或作者信息。
// [POS]: 匿名只读观察，不能证明内容版本，不创建任务或授予权限。
// [PROTOCOL]: Update this header on change, then check AGENTS.md

// 本文件读取固定公开仓库的 Issue 元数据。
// Author: fxbin
package app

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

const (
	issueRepoAPI                   = "https://api.github.com/repos/" + prAuditProject
	issueRepoID             uint64 = 1339594836
	issueObservationTimeout        = 20 * time.Second
	issueHeaderLimit               = 64 << 10
	issueResponseLimit             = 1 << 20
	issueMetadataDomain            = "cairn/github-issue-meta/v1\x00"
)

// IssueMetadataObservation 的摘要仅覆盖前八个字段。更新时间不是正文修订号。
type IssueMetadataObservation struct {
	RepositoryID   uint64 `json:"repository_id"`
	Repository     string `json:"repository"`
	IssueID        uint64 `json:"issue_id"`
	Number         uint64 `json:"number"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
	State          string `json:"state"`
	Locked         bool   `json:"locked"`
	MetadataSHA256 string `json:"metadata_sha256,omitempty"`
}

var errIssueMetadataChanged = errors.New("GitHub issue metadata changed; retry explicitly")

// ObserveCairnIssue 只允许固定仓库的正整数编号，不继承代理、凭据、重定向或 Cookie。
func ObserveCairnIssue(ctx context.Context, number uint64) (IssueMetadataObservation, error) {
	var zero IssueMetadataObservation
	if number == 0 {
		return zero, errors.New("invalid GitHub issue number")
	}
	ctx, cancel := context.WithTimeout(ctx, issueObservationTimeout)
	defer cancel()
	transport := &http.Transport{DisableCompression: true, MaxResponseHeaderBytes: issueHeaderLimit}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	// 单条 Issue 响应通常不含仓库 ID，必须独立核对仓库。复读时不接受身份或状态漂移。
	var observed IssueMetadataObservation
	endpoint := fmt.Sprintf("%s/issues/%d", issueRepoAPI, number)
	for _, url := range []string{issueRepoAPI, endpoint, endpoint, issueRepoAPI} {
		obj, err := readIssueMetadata(ctx, client, url)
		if err != nil {
			return zero, err
		}
		if url == issueRepoAPI {
			if !matchesIssueRepository(obj) {
				return zero, errors.New("unverified public GitHub repository")
			}
			continue
		}
		current, err := projectIssueMetadata(obj, number, endpoint)
		if err != nil {
			return zero, err
		}
		if observed.Number != 0 && current != observed {
			return zero, errIssueMetadataChanged
		}
		observed = current
	}
	return observed, nil
}

// 只读取单个有界 JSON 响应，错误不回显远端内容或响应头。
func readIssueMetadata(ctx context.Context, client *http.Client, url string) (issueFields, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, errors.New("invalid GitHub issue metadata request")
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "Cairn read-only issue observer")
	resp, err := client.Do(req)
	if err != nil {
		return nil, errors.New("GitHub issue metadata request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub issue metadata unavailable (HTTP %d)", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, issueResponseLimit+1))
	if err != nil || len(body) > issueResponseLimit {
		return nil, errors.New("unreadable or oversized GitHub issue metadata")
	}
	return decodeIssueFields(body)
}

// 逐键解码，避免重复键覆盖、大小写别名和 null 被误当成 false。未知字段不进入投影。
type issueFields map[string]json.RawMessage

// 拒绝重复或歧义字段、尾随数据和非对象输入。
func decodeIssueFields(body []byte) (issueFields, error) {
	invalid := errors.New("invalid GitHub issue metadata object")
	dec := json.NewDecoder(bytes.NewReader(body))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return nil, invalid
	}
	obj := make(issueFields)
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok || strings.ToLower(key) != key || obj[key] != nil {
			return nil, invalid
		}
		var raw json.RawMessage
		if dec.Decode(&raw) != nil {
			return nil, invalid
		}
		obj[key] = raw
	}
	if tok, err := dec.Token(); err != nil || tok != json.Delim('}') {
		return nil, invalid
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, invalid
	}
	return obj, nil
}

// 严格区分缺失、空值和布尔假值。
func (obj issueFields) read(key string, dst any) bool {
	raw := obj[key]
	return raw != nil && !bytes.Equal(raw, []byte("null")) && json.Unmarshal(raw, dst) == nil
}

// 以数字标识和规范地址双重确认公开仓库身份。
func matchesIssueRepository(repo issueFields) bool {
	var id uint64
	var name, url, visibility string
	var private bool
	return repo.read("id", &id) && id == issueRepoID && repo.read("full_name", &name) && name == prAuditProject &&
		repo.read("url", &url) && url == issueRepoAPI && repo.read("private", &private) && !private &&
		repo.read("visibility", &visibility) && visibility == "public"
}

// 仅投影确认的身份、时间及状态，拒绝拉取请求与互相矛盾的附加标识。
func projectIssueMetadata(obj issueFields, number uint64, endpoint string) (IssueMetadataObservation, error) {
	var zero, issue IssueMetadataObservation
	invalid := errors.New("unverified GitHub issue identity or metadata")
	var url, repositoryURL, htmlURL string
	var alternateID uint64
	var redacted bool
	if obj["pull_request"] != nil || (obj["redacted"] != nil && (!obj.read("redacted", &redacted) || redacted)) ||
		!obj.read("url", &url) || url != endpoint || !obj.read("repository_url", &repositoryURL) || repositoryURL != issueRepoAPI ||
		!obj.read("number", &issue.Number) || issue.Number != number || !obj.read("id", &issue.IssueID) || issue.IssueID == 0 ||
		!obj.read("state", &issue.State) || (issue.State != "open" && issue.State != "closed") || !obj.read("locked", &issue.Locked) ||
		!obj.read("created_at", &issue.CreatedAt) || !obj.read("updated_at", &issue.UpdatedAt) {
		return zero, invalid
	}
	if (obj["repository_id"] != nil && (!obj.read("repository_id", &issue.RepositoryID) || issue.RepositoryID != issueRepoID)) ||
		(obj["issue_id"] != nil && (!obj.read("issue_id", &alternateID) || alternateID != issue.IssueID)) ||
		(obj["html_url"] != nil && (!obj.read("html_url", &htmlURL) || htmlURL != fmt.Sprintf("https://github.com/%s/issues/%d", prAuditProject, number))) {
		return zero, invalid
	}
	if raw := obj["repository"]; raw != nil {
		repo, err := decodeIssueFields(raw)
		if err != nil || !matchesIssueRepository(repo) {
			return zero, invalid
		}
	}
	created, e1 := time.Parse(time.RFC3339, issue.CreatedAt)
	updated, e2 := time.Parse(time.RFC3339, issue.UpdatedAt)
	if e1 != nil || e2 != nil || created.IsZero() || created.After(updated) ||
		created.UTC().Format(time.RFC3339) != issue.CreatedAt || updated.UTC().Format(time.RFC3339) != issue.UpdatedAt {
		return zero, invalid
	}
	issue.RepositoryID, issue.Repository = issueRepoID, prAuditProject
	payload, err := json.Marshal(issue)
	if err != nil {
		return zero, invalid
	}
	sum := sha256.Sum256(append([]byte(issueMetadataDomain), payload...))
	issue.MetadataSHA256 = "sha256:" + hex.EncodeToString(sum[:])
	return issue, nil
}
