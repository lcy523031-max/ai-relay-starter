package main

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

type ghUser struct {
	Login string `json:"login"`
}

type ghRepo struct {
	FullName      string `json:"full_name"`
	HTMLURL       string `json:"html_url"`
	CloneURL      string `json:"clone_url"`
	Private       bool   `json:"private"`
	DefaultBranch string `json:"default_branch"`
}

func githubRequest(client *http.Client, token, method, url string, body any) ([]byte, int, error) {
	var r io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, 0, err
		}
		r = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		return nil, 0, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	return data, resp.StatusCode, err
}

func githubVerifyUser(client *http.Client, token string) (string, error) {
	data, status, err := githubRequest(client, token, "GET", "https://api.github.com/user", nil)
	if err != nil {
		return "", err
	}
	if status != 200 {
		return "", fmt.Errorf("GitHub token verification failed (HTTP %d): %s", status, string(data))
	}
	var u ghUser
	if err := json.Unmarshal(data, &u); err != nil {
		return "", err
	}
	if u.Login == "" {
		return "", fmt.Errorf("unexpected GitHub /user response")
	}
	return u.Login, nil
}

func githubEnsurePrivateRepo(client *http.Client, token, owner, name, description string) (*ghRepo, error) {
	// Check if repo already exists
	data, status, err := githubRequest(client, token, "GET", fmt.Sprintf("https://api.github.com/repos/%s/%s", owner, name), nil)
	if err == nil && status == 200 {
		var r ghRepo
		if json.Unmarshal(data, &r) == nil {
			return &r, nil
		}
	}
	// Create private repo
	payload := map[string]any{
		"name":        name,
		"description": description,
		"private":     true,
		"auto_init":   false,
	}
	data, status, err = githubRequest(client, token, "POST", "https://api.github.com/user/repos", payload)
	if err != nil {
		return nil, err
	}
	if status != 201 && status != 200 {
		return nil, fmt.Errorf("create private GitHub repo failed (HTTP %d): %s", status, string(data))
	}
	var r ghRepo
	if err := json.Unmarshal(data, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// githubPutFile uploads or updates a single file in a GitHub repo via Contents API (used for encrypted backup).
func githubPutFile(client *http.Client, token, owner, repo, path, message string, content []byte) error {
	url := fmt.Sprintf("https://api.github.com/repos/%s/%s/contents/%s", owner, repo, path)
	var sha string
	if data, status, err := githubRequest(client, token, "GET", url, nil); err == nil && status == 200 {
		var existing struct {
			SHA string `json:"sha"`
		}
		if json.Unmarshal(data, &existing) == nil {
			sha = existing.SHA
		}
	}
	payload := map[string]any{
		"message": message,
		"content": base64.StdEncoding.EncodeToString(content),
	}
	if sha != "" {
		payload["sha"] = sha
	}
	data, status, err := githubRequest(client, token, "PUT", url, payload)
	if err != nil {
		return err
	}
	if status != 200 && status != 201 {
		return fmt.Errorf("GitHub upload %s failed (HTTP %d): %s", path, status, string(data))
	}
	return nil
}
