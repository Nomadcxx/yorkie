package sabnzbd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/Nomadcxx/yorkie/internal/downloader"
	"github.com/Nomadcxx/yorkie/internal/httpx"
	"github.com/Nomadcxx/yorkie/internal/queue"
)

var jobUUID = regexp.MustCompile(`^[0-9a-fA-F]{8}(-[0-9a-fA-F]{4}){3}-[0-9a-fA-F]{12}$`)

type Client struct {
	http                          *httpx.Client
	key, user, password, category string
}

func New(endpoint, key, user, password, category string) (*Client, error) {
	if key == "" {
		return nil, errors.New("SABnzbd requires an API key")
	}
	if category == "" {
		return nil, errors.New("SABnzbd requires a category")
	}
	client, err := httpx.New(endpoint, nil)
	if err != nil {
		return nil, err
	}
	return &Client{http: client, key: key, user: user, password: password, category: category}, nil
}

func (c *Client) Items(ctx context.Context) ([]queue.Item, error) {
	active, err := c.slots(ctx, "queue")
	if err != nil {
		return nil, err
	}
	history, err := c.slots(ctx, "history")
	if err != nil {
		return nil, err
	}
	var items []queue.Item
	seen := make(map[string]bool)
	// History takes precedence when a job moves from queue to history mid-poll.
	for _, s := range append(history, active...) {
		if s.ID == "" || seen[s.ID] || s.category() != c.category {
			continue
		}
		seen[s.ID] = true
		items = append(items, c.item(s))
	}
	return items, nil
}

type slot struct {
	ID          string `json:"nzo_id"`
	Name        string `json:"name"`
	Filename    string `json:"filename"`
	Category    string `json:"category"`
	Cat         string `json:"cat"`
	Status      string `json:"status"`
	Storage     string `json:"storage"`
	Percentage  string `json:"percentage"`
	MB          string `json:"mb"`
	MBLeft      string `json:"mbleft"`
	TimeLeft    string `json:"timeleft"`
	Bytes       *int64 `json:"bytes"`
	FailMessage string `json:"fail_message"`
	history     bool
}

func (s slot) category() string {
	if s.Category != "" {
		return s.Category
	}
	return s.Cat
}

// stages names SABnzbd's work after the last article, by lower-case status.
var stages = map[string]string{
	"checking": "checking", "quickcheck": "checking", "verifying": "verifying", "repairing": "repairing",
	"fetching": "fetching", "extracting": "unpacking", "moving": "moving", "running": "running script",
}

func (c *Client) item(s slot) queue.Item {
	item := queue.Item{ID: s.ID, Title: s.Name, Category: s.category()}
	if item.Title == "" {
		item.Title = s.Filename
	}
	status := strings.ToLower(s.Status)
	item.Stage = stages[status]
	if s.history {
		switch status {
		case "completed":
			item.State, item.Complete, item.FinalPath = queue.Completed, true, s.Storage
			one := 1.0
			item.Progress, item.BytesDone, item.BytesTotal = &one, s.Bytes, s.Bytes
		case "failed":
			item.State = queue.Failed
			item.Error = "SABnzbd reported a failed job"
			if s.FailMessage != "" {
				item.Error = strings.ReplaceAll(s.FailMessage, c.key, "[redacted]")
			}
		default:
			// Verifying, repairing, extracting and moving all precede completion.
			item.State = queue.Downloading
		}
		return item
	}
	switch status {
	case "paused":
		item.State = queue.Paused
	case "queued", "grabbing", "propagating", "fetching":
		item.State = queue.Queued
	case "downloading", "checking", "quickcheck", "verifying", "repairing", "extracting", "moving", "running":
		item.State = queue.Downloading
	default:
		item.State = queue.Unknown
	}
	if p, err := strconv.ParseFloat(s.Percentage, 64); err == nil && p >= 0 && p <= 100 {
		p /= 100
		item.Progress = &p
	}
	total, totalOK := megabytes(s.MB)
	left, leftOK := megabytes(s.MBLeft)
	if totalOK {
		item.BytesTotal = &total
		if leftOK && left <= total {
			done := total - left
			item.BytesDone = &done
		}
	}
	item.ETASeconds = clock(s.TimeLeft)
	return item
}

// megabytes converts SAB's decimal MiB strings to bytes.
func megabytes(raw string) (int64, bool) {
	mb, err := strconv.ParseFloat(raw, 64)
	if err != nil || mb < 0 || mb > 1<<40 {
		return 0, false
	}
	return int64(mb * (1 << 20)), true
}

// clock parses SAB's [D:]H:MM:SS time left.
func clock(raw string) *int64 {
	parts := strings.Split(raw, ":")
	if len(parts) < 3 || len(parts) > 4 {
		return nil
	}
	scale := []int64{86400, 3600, 60, 1}[4-len(parts):]
	var total int64
	for i, part := range parts {
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil || n < 0 {
			return nil
		}
		total += n * scale[i]
	}
	return &total
}

func (c *Client) slots(ctx context.Context, mode string) ([]slot, error) {
	query := url.Values{}
	if mode == "history" {
		// ponytail: track the newest 100 history rows. Persist outstanding
		// arrivals by job ID before adding history pagination.
		query.Set("limit", "100")
		query.Set("category", c.category) // history filters by category, the queue by cat
	}
	return c.list(ctx, mode, query)
}

// Find looks one job up in the queue, then the history, whatever category it
// is in now. A job moving between the two is seen in the second.
func (c *Client) Find(ctx context.Context, id string) (queue.Item, bool, error) {
	if !validID(id) {
		return queue.Item{}, false, errors.New("invalid SABnzbd job ID")
	}
	for _, mode := range []string{"queue", "history"} {
		slots, err := c.list(ctx, mode, url.Values{"cat": {""}, "nzo_ids": {id}})
		if err != nil {
			return queue.Item{}, false, err
		}
		// Older versions ignore nzo_ids and list everything.
		if i := slices.IndexFunc(slots, func(s slot) bool { return s.ID == id }); i >= 0 {
			return c.item(slots[i]), true, nil
		}
	}
	return queue.Item{}, false, nil
}

func (c *Client) list(ctx context.Context, mode string, query url.Values) ([]slot, error) {
	body, err := c.read(ctx, mode, query)
	if err != nil {
		return nil, err
	}
	// Decode only the requested mode. SAB may return a boolean status and
	// an error string in other fields.
	var outer map[string]json.RawMessage
	if err := json.Unmarshal(body, &outer); err != nil || outer[mode] == nil {
		return nil, errors.New("SABnzbd returned an invalid " + mode + " response")
	}
	var page struct {
		Slots []slot `json:"slots"`
	}
	if err := json.Unmarshal(outer[mode], &page); err != nil || page.Slots == nil {
		return nil, errors.New("SABnzbd returned an invalid " + mode + " list")
	}
	for i := range page.Slots {
		page.Slots[i].history = mode == "history"
	}
	return page.Slots, nil
}

func (c *Client) Check(ctx context.Context) error {
	body, err := c.read(ctx, "version", nil)
	if err != nil {
		return err
	}
	var version struct {
		Version string `json:"version"`
	}
	if json.Unmarshal(body, &version) != nil || version.Version == "" {
		return errors.New("SABnzbd returned an invalid version")
	}
	body, err = c.read(ctx, "get_cats", nil)
	if err != nil {
		return err
	}
	var cats struct {
		Categories []string `json:"categories"`
	}
	if json.Unmarshal(body, &cats) != nil {
		return errors.New("SABnzbd returned an invalid category list")
	}
	if !slices.Contains(cats.Categories, c.category) {
		return errors.New("SABnzbd category does not exist")
	}
	return nil
}

// Add uploads an NZB once. Only an explicit refusal is ErrRejected; any other
// failure leaves the outcome unknown.
func (c *Client) Add(ctx context.Context, nzb artifact.Artifact) (string, error) {
	name, data := nzb.Filename, artifact.UTF8NZB(nzb.Bytes)
	if len(data) == 0 || len(data) > 32<<20 {
		return "", fmt.Errorf("invalid NZB transfer details; %w", downloader.ErrRejected)
	}
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	if !strings.HasSuffix(strings.ToLower(name), ".nzb") || len(name) > 255 || !utf8.ValidString(name) || strings.ContainsFunc(name, unicode.IsControl) {
		name = "audiobook.nzb"
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	file, err := form.CreateFormFile("name", name)
	if err != nil {
		return "", downloader.ErrRejected
	}
	if _, err := file.Write(data); err != nil {
		return "", downloader.ErrRejected
	}
	if err := form.Close(); err != nil {
		return "", downloader.ErrRejected
	}
	query := url.Values{"nzbname": {strings.TrimSuffix(name, path.Ext(name))}}
	if nzb.Password != "" {
		query.Set("password", nzb.Password)
	}
	req, err := c.request(ctx, http.MethodPost, "addfile", query, &body)
	if err != nil {
		return "", fmt.Errorf("%w; %w", err, downloader.ErrRejected)
	}
	req.Header.Set("Content-Type", form.FormDataContentType())
	response, err := c.http.Send(req, 64<<10)
	if err != nil {
		return "", downloader.SendFailure("SABnzbd", err)
	}
	var result struct {
		Status *bool    `json:"status"`
		IDs    []string `json:"nzo_ids"`
		Error  any      `json:"error"`
	}
	if json.Unmarshal(response, &result) != nil || result.Status == nil {
		return "", errors.New("SABnzbd did not confirm the NZB submission")
	}
	if !*result.Status {
		reason, _ := result.Error.(string)
		reason = strings.Join(strings.Fields(catalog.CleanText(reason, 120)), " ")
		// The reason reaches the screen, so drop one that echoes a secret.
		for _, secret := range []string{nzb.Password, c.key, c.user, c.password} {
			if secret != "" && strings.Contains(reason, secret) {
				reason = ""
			}
		}
		if reason != "" {
			reason = " (" + reason + ")"
		}
		return "", fmt.Errorf("SABnzbd refused the NZB%s; %w", reason, downloader.ErrRejected)
	}
	if len(result.IDs) != 1 || !validID(result.IDs[0]) {
		return "", errors.New("SABnzbd accepted the NZB without a job ID")
	}
	return result.IDs[0], nil
}

func (c *Client) Pause(ctx context.Context, id string) error  { return c.control(ctx, id, "pause") }
func (c *Client) Resume(ctx context.Context, id string) error { return c.control(ctx, id, "resume") }

func (c *Client) control(ctx context.Context, id, action string) error {
	if !validID(id) {
		return errors.New("invalid SABnzbd job ID")
	}
	active, err := c.slots(ctx, "queue")
	if err != nil {
		return err
	}
	i := slices.IndexFunc(active, func(s slot) bool { return s.ID == id && s.category() == c.category })
	if i < 0 {
		return errors.New("job is not in the configured SABnzbd queue category")
	}
	switch state := c.item(active[i]).State; {
	case state == queue.Unknown:
		return errors.New("job state does not permit pause or resume")
	case (state == queue.Paused) == (action == "pause"):
		return nil
	}
	req, err := c.request(ctx, http.MethodPost, "queue", url.Values{"name": {action}, "value": {id}}, nil)
	if err != nil {
		return err
	}
	body, err := c.http.Send(req, 4096)
	if err != nil {
		return err
	}
	var result struct {
		Status bool `json:"status"`
	}
	if json.Unmarshal(body, &result) != nil || !result.Status {
		return errors.New("SABnzbd did not confirm the job control")
	}
	return nil
}

// validID accepts SAB job IDs and rejects lists, wildcards and "all".
func validID(id string) bool {
	if jobUUID.MatchString(id) {
		return true
	}
	return strings.HasPrefix(id, "SABnzbd_nzo_") && len(id) <= 128 && !strings.ContainsFunc(id, func(r rune) bool {
		return !(r == '_' || r == '-' || r < unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)))
	})
}

func (c *Client) read(ctx context.Context, mode string, query url.Values) ([]byte, error) {
	req, err := c.request(ctx, http.MethodGet, mode, query, nil)
	if err != nil {
		return nil, err
	}
	return c.http.Read(req, 8<<20)
}

func (c *Client) request(ctx context.Context, method, mode string, query url.Values, body io.Reader) (*http.Request, error) {
	if query == nil {
		query = url.Values{}
	}
	query.Set("mode", mode)
	query.Set("output", "json")
	query.Set("apikey", c.key)
	if !query.Has("cat") {
		query.Set("cat", c.category)
	}
	req, err := c.http.Request(ctx, method, "api?"+query.Encode(), body)
	if err != nil {
		return nil, err
	}
	if c.user != "" {
		req.SetBasicAuth(c.user, c.password)
	}
	return req, nil
}
