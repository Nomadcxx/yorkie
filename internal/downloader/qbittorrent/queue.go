package qbittorrent

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unicode"
	"unicode/utf8"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/httpx"
	"github.com/Nomadcxx/yorkie/internal/queue"
)

type Client struct {
	http                     *httpx.Client
	user, password, category string
	authMu                   sync.Mutex
	authGeneration           atomic.Uint64
	loginRejected            bool
}

func New(endpoint, user, password, category string) (*Client, error) {
	client, err := httpx.New(endpoint, nil)
	if err != nil {
		return nil, err
	}
	if category == "" {
		return nil, errors.New("qBittorrent requires a category")
	}
	return &Client{http: client, user: user, password: password, category: category}, nil
}

func (c *Client) Items(ctx context.Context) ([]queue.Item, error) {
	return c.items(ctx, "")
}

func (c *Client) items(ctx context.Context, hash string) ([]queue.Item, error) {
	query := url.Values{"category": {c.category}}
	if hash != "" {
		query.Set("hashes", hash)
	}
	body, err := c.read(ctx, "torrents/info?"+query.Encode(), 8<<20)
	if err != nil {
		return nil, err
	}
	var torrents []struct {
		Hash       string   `json:"hash"`
		Name       string   `json:"name"`
		Category   string   `json:"category"`
		State      string   `json:"state"`
		Content    string   `json:"content_path"`
		Progress   *float64 `json:"progress"`
		Completion int64    `json:"completion_on"`
		Size       *int64   `json:"size"`
		Completed  *int64   `json:"completed"`
		Download   *int64   `json:"dlspeed"`
		Upload     *int64   `json:"upspeed"`
		ETA        *int64   `json:"eta"`
	}
	if err := json.Unmarshal(body, &torrents); err != nil || torrents == nil {
		return nil, errors.New("qBittorrent returned an invalid torrent list")
	}

	items := make([]queue.Item, 0, len(torrents))
	for _, torrent := range torrents {
		if torrent.Category != c.category || torrent.Hash == "" || (hash != "" && !strings.EqualFold(torrent.Hash, hash)) {
			continue
		}
		progress := torrent.Progress
		if progress != nil && (*progress < 0 || *progress > 1) {
			progress = nil
		}
		complete := progress != nil && *progress == 1 && torrent.Completion > 0
		state := torrentState(torrent.State, complete)
		var failure string
		if torrent.State == "missingFiles" {
			failure = "torrent files missing"
		} else if state == queue.Failed {
			failure = "qBittorrent reported a torrent error"
		}
		eta := nonnegative(torrent.ETA)
		if eta != nil && *eta >= 8640000 { // Web API sentinel for an unknown ETA.
			eta = nil
		}
		items = append(items, queue.Item{
			ID: torrent.Hash, Title: torrent.Name, State: state, Complete: complete,
			Category: torrent.Category, FinalPath: torrent.Content, Progress: progress,
			BytesTotal: nonnegative(torrent.Size), BytesDone: nonnegative(torrent.Completed),
			DownloadBPS: nonnegative(torrent.Download), UploadBPS: nonnegative(torrent.Upload),
			ETASeconds: eta, Error: failure,
		})
	}
	return items, nil
}

func torrentState(raw string, complete bool) string {
	switch raw {
	case "error", "missingFiles":
		return queue.Failed
	case "stoppedDL", "stoppedUP", "pausedDL", "pausedUP":
		return queue.Paused
	case "uploading", "stalledUP", "forcedUP":
		return queue.Seeding
	case "queuedDL", "queuedUP", "allocating", "checkingDL", "checkingUP", "checkingResumeData", "moving":
		return queue.Queued
	case "downloading", "stalledDL", "forcedDL", "metaDL", "forcedMetaDL":
		return queue.Downloading
	default:
		if complete {
			return queue.Completed
		}
		return queue.Unknown
	}
}

func nonnegative(value *int64) *int64 {
	if value != nil && *value < 0 {
		return nil
	}
	return value
}

func (c *Client) Check(ctx context.Context) error {
	if _, err := c.version(ctx); err != nil {
		return err
	}
	body, err := c.read(ctx, "app/webapiVersion", 1024)
	if err != nil {
		return err
	}
	if !strings.HasPrefix(strings.TrimSpace(string(body)), "2.") {
		return errors.New("qBittorrent returned an invalid Web API version")
	}
	body, err = c.read(ctx, "torrents/categories", 1<<20)
	if err != nil {
		return err
	}
	var categories map[string]json.RawMessage
	if err := json.Unmarshal(body, &categories); err != nil || categories == nil {
		return errors.New("qBittorrent returned an invalid category list")
	}
	if _, ok := categories[c.category]; !ok {
		return errors.New("qBittorrent category does not exist")
	}
	return nil
}

func (c *Client) Add(ctx context.Context, torrent artifact.Artifact) (string, error) {
	name, data, expectedRemoteID := torrent.Filename, torrent.Bytes, torrent.InfoHash
	if !validHash(expectedRemoteID) || len(data) == 0 || len(data) > 16<<20 {
		return "", fmt.Errorf("invalid torrent transfer details; %w", downloader.ErrRejected)
	}
	if c.user != "" {
		if _, err := c.version(ctx); err != nil {
			if failure := downloader.SendFailure("qBittorrent", err); errors.Is(failure, downloader.ErrRejected) {
				return "", failure
			}
			return "", fmt.Errorf("%w; %w", err, downloader.ErrRejected)
		}
	}
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if !strings.HasSuffix(strings.ToLower(name), ".torrent") || len(name) > 255 || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		name = "audiobook.torrent"
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("category", c.category); err != nil {
		return "", downloader.ErrRejected
	}
	file, err := form.CreateFormFile("torrents", name)
	if err != nil {
		return "", downloader.ErrRejected
	}
	if _, err := file.Write(data); err != nil {
		return "", downloader.ErrRejected
	}
	if err := form.Close(); err != nil {
		return "", downloader.ErrRejected
	}
	req, err := c.request(ctx, http.MethodPost, "torrents/add", &body)
	if err != nil {
		return "", fmt.Errorf("%w; %w", err, downloader.ErrRejected)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	response, err := c.http.Send(req, 4096)
	if err != nil {
		return "", downloader.SendFailure("qBittorrent", err)
	}
	switch strings.TrimSpace(string(response)) {
	case "Ok.":
		return strings.ToLower(expectedRemoteID), nil
	case "Fails.":
		return "", fmt.Errorf("qBittorrent refused the torrent; %w", downloader.ErrRejected)
	}
	// New qBittorrent releases return structured add results.
	var result struct {
		Success int      `json:"success_count"`
		Failure int      `json:"failure_count"`
		Pending int      `json:"pending_count"`
		IDs     []string `json:"added_torrent_ids"`
	}
	if json.Unmarshal(response, &result) == nil && result.Success == 1 && result.Failure == 0 && result.Pending == 0 &&
		len(result.IDs) == 1 && strings.EqualFold(result.IDs[0], expectedRemoteID) {
		return strings.ToLower(expectedRemoteID), nil
	}
	return "", errors.New("qBittorrent did not confirm the torrent submission")
}

// Find returns one torrent of the configured category.
func (c *Client) Find(ctx context.Context, id string) (queue.Item, bool, error) {
	if !validHash(id) {
		return queue.Item{}, false, errors.New("invalid qBittorrent torrent hash")
	}
	items, err := c.items(ctx, strings.ToLower(id))
	if err != nil || len(items) == 0 {
		return queue.Item{}, false, err
	}
	return items[0], true, nil
}

func (c *Client) Lookup(ctx context.Context, id string) (bool, error) {
	_, found, err := c.Find(ctx, id)
	return found, err
}

func (c *Client) Pause(ctx context.Context, id string) error {
	return c.control(ctx, id, false)
}

func (c *Client) Resume(ctx context.Context, id string) error {
	return c.control(ctx, id, true)
}

func (c *Client) control(ctx context.Context, id string, resume bool) error {
	if !validHash(id) {
		return errors.New("invalid qBittorrent torrent hash")
	}
	items, err := c.items(ctx, strings.ToLower(id))
	if err != nil {
		return err
	}
	if len(items) != 1 {
		return errors.New("torrent is outside the configured qBittorrent category")
	}
	switch items[0].State {
	case queue.Paused:
		if !resume {
			return nil
		}
	case queue.Queued, queue.Downloading, queue.Seeding:
		if resume {
			return nil
		}
	default:
		return errors.New("torrent state does not permit pause or resume")
	}

	version, err := c.version(ctx)
	if err != nil {
		return err
	}
	action := "pause"
	if resume {
		action = "resume"
	}
	if version >= 5 {
		action = "stop"
		if resume {
			action = "start"
		}
	}
	form := url.Values{"hashes": {items[0].ID}}
	req, err := c.request(ctx, http.MethodPost, "torrents/"+action, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	body, err := c.http.Send(req, 1024)
	if err != nil {
		return err
	}
	if reply := strings.TrimSpace(string(body)); reply != "" && reply != "Ok." {
		return errors.New("qBittorrent did not confirm the torrent control")
	}
	return nil
}

func validHash(id string) bool {
	if len(id) != 40 && len(id) != 64 {
		return false
	}
	_, err := hex.DecodeString(id)
	return err == nil
}

func (c *Client) version(ctx context.Context) (int, error) {
	body, err := c.read(ctx, "app/version", 1024)
	if err != nil {
		return 0, err
	}
	version := strings.TrimPrefix(strings.TrimSpace(string(body)), "v")
	majorText, _, found := strings.Cut(version, ".")
	major, err := strconv.Atoi(majorText)
	if !found || err != nil || major < 4 {
		return 0, errors.New("qBittorrent returned an unsupported application version")
	}
	return major, nil
}

func (c *Client) request(ctx context.Context, method, endpoint string, body io.Reader) (*http.Request, error) {
	req, err := c.http.Request(ctx, method, "api/v2/"+endpoint, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Referer", req.URL.Scheme+"://"+req.URL.Host)
	return req, nil
}

func (c *Client) read(ctx context.Context, endpoint string, limit int64) ([]byte, error) {
	get := func() ([]byte, error) {
		req, err := c.request(ctx, http.MethodGet, endpoint, nil)
		if err != nil {
			return nil, err
		}
		return c.http.Read(req, limit)
	}
	generation := c.authGeneration.Load()
	body, err := get()
	if c.user == "" || !(errors.Is(err, httpx.ErrUnauthorized) || errors.Is(err, httpx.ErrBlocked)) {
		return body, err
	}

	c.authMu.Lock()
	if c.loginRejected {
		c.authMu.Unlock()
		return nil, errors.New("qBittorrent did not accept the configured login")
	}
	var loginErr error
	if generation == c.authGeneration.Load() {
		loginErr = c.login(ctx)
	}
	c.authMu.Unlock()
	if loginErr != nil {
		return nil, loginErr
	}
	return get()
}

// login is called under authMu. Only read operations may trigger it.
func (c *Client) login(ctx context.Context) error {
	form := url.Values{"username": {c.user}, "password": {c.password}}
	req, err := c.request(ctx, http.MethodPost, "auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	body, err := c.http.Send(req, 1024)
	if err != nil {
		c.loginRejected = errors.Is(err, httpx.ErrUnauthorized) || errors.Is(err, httpx.ErrBlocked)
		return err
	}
	if strings.TrimSpace(string(body)) != "Ok." {
		c.loginRejected = true
		return errors.New("qBittorrent did not accept the configured login")
	}
	c.authGeneration.Add(1)
	return nil
}
