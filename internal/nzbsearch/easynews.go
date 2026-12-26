package nzbsearch

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strings"
	"unicode"

	"github.com/Nomadcxx/yorkie/internal/artifact"
	"github.com/Nomadcxx/yorkie/internal/httpx"
)

const (
	EasyNewsURL = "https://members.easynews.com/"
	// easyLimit admits a full page of 1,000 rows.
	easyLimit = 16 << 20
)

// EasyNews looks releases up in an EasyNews account's index, which reaches
// back much further than the free ones. It supplies the NZB only; SABnzbd
// downloads the files from its own Usenet provider.
type EasyNews struct {
	http               *httpx.Client
	username, password string
}

// NewEasyNews takes the origin so tests can stand in for EasyNewsURL.
func NewEasyNews(origin, username, password string) (*EasyNews, error) {
	if username == "" || password == "" {
		return nil, errors.New("EasyNews requires a username and password")
	}
	client, err := httpx.New(origin, nil)
	if err != nil {
		return nil, err
	}
	client.SetTimeout(downloadTimeout)
	return &EasyNews{http: client, username: username, password: password}, nil
}

// Check signs in with a one-row search.
func (e *EasyNews) Check(ctx context.Context) error {
	_, err := e.search(ctx, "audiobook", 1)
	if errors.Is(err, errUnrecognised) {
		return errors.New("EasyNews returned an unexpected reply")
	}
	return err
}

// easyRow is one file. Its keys are mostly numbers: 0 is the ID, 10 the name,
// 11 the extension and 19 the set the file was posted in.
type easyRow map[string]json.RawMessage

func (r easyRow) text(key string) string {
	var s string
	if json.Unmarshal(r[key], &s) != nil {
		return ""
	}
	return s
}

// holds checks every text field, because the code may sit in the file name or
// only in the post's subject.
func (r easyRow) holds(code string) bool {
	for key := range r {
		if containsToken(r.text(key), code) {
			return true
		}
	}
	return false
}

func (r easyRow) valid() bool {
	id, sig := r.text("0"), r.text("sig")
	return id != "" && sig != "" && !strings.Contains(id, "|") &&
		!strings.ContainsFunc(id, unicode.IsControl) && !strings.ContainsFunc(sig, unicode.IsControl)
}

// easySets groups rows by set in reply order, which is newest first. It drops
// NZB files: uploaders often post a release's NZB after the release, and that
// newer set holds no book.
func easySets(rows []easyRow) [][]easyRow {
	var sets [][]easyRow
	at := map[string]int{}
	for _, row := range rows {
		id := row.text("19")
		if id == "" || strings.EqualFold(row.text("11"), ".nzb") {
			continue
		}
		i, ok := at[id]
		if !ok {
			i = len(sets)
			at[id] = i
			sets = append(sets, nil)
		}
		sets[i] = append(sets[i], row)
	}
	return sets
}

// find returns the NZB of the newest set that carries the code. EasyNews
// matches loosely, so a set that never mentions the code is not accepted.
func (e *EasyNews) find(ctx context.Context, code string) ([]byte, error) {
	rows, err := e.search(ctx, code, 1000)
	if err != nil {
		return nil, err
	}
	sets := easySets(rows)
	if len(sets) == 0 {
		return nil, errNoMatch
	}
	for _, set := range sets {
		for _, row := range set {
			if row.holds(code) {
				return e.nzb(ctx, set)
			}
		}
	}
	// No row shows the code, but the NZB's own subjects may.
	data, err := e.nzb(ctx, sets[0])
	if err != nil {
		return nil, err
	}
	for _, subject := range artifact.NZBSubjects(data) {
		if containsToken(subject, code) {
			return data, nil
		}
	}
	return nil, errNoMatch
}

func (e *EasyNews) search(ctx context.Context, text string, rows int) ([]easyRow, error) {
	query := url.Values{
		"fly": {"2"}, "pby": {fmt.Sprint(rows)}, "pno": {"1"}, "sS": {"0"}, "st": {"adv"}, "safeO": {"0"}, "sb": {"1"},
		"s1": {"dtime"}, "s1d": {"-"}, "s2": {"nsubject"}, "s2d": {"+"}, "s3": {"nrfile"}, "s3d": {"+"}, "gps": {text},
	}
	body, err := e.send(ctx, http.MethodGet, "2.0/search/solr-search/?"+query.Encode(), "", nil, easyLimit)
	if err != nil {
		return nil, err
	}
	var page struct {
		Data *[]easyRow `json:"data"`
	}
	if json.Unmarshal(body, &page) != nil || page.Data == nil {
		return nil, errUnrecognised
	}
	return *page.Data, nil
}

// nzb asks EasyNews to build an NZB from the files of one set.
func (e *EasyNews) nzb(ctx context.Context, set []easyRow) ([]byte, error) {
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	if err := form.WriteField("autoNZB", "1"); err != nil {
		return nil, err
	}
	for i, row := range set {
		if !row.valid() {
			return nil, errUnrecognised
		}
		value := row.text("0") + "|" + base64.RawStdEncoding.EncodeToString([]byte(row.text("10"))) +
			":" + base64.RawStdEncoding.EncodeToString([]byte(row.text("11")))
		if err := form.WriteField(fmt.Sprintf("%d&sig=%s", i, row.text("sig")), value); err != nil {
			return nil, err
		}
	}
	if err := form.Close(); err != nil {
		return nil, err
	}
	data, err := e.send(ctx, http.MethodPost, "2.0/api/dl-nzb", form.FormDataContentType(), &body, artifact.NZBLimit)
	if err != nil {
		return nil, err
	}
	if artifact.ValidateNZB(data, artifact.NZBLimit) != nil {
		return nil, errUnusable
	}
	return data, nil
}

// send signs one request. It never follows a redirect, so the login stays on
// the EasyNews origin.
func (e *EasyNews) send(ctx context.Context, method, reference, contentType string, body io.Reader, limit int64) ([]byte, error) {
	req, err := e.http.Request(ctx, method, reference, body)
	if err != nil {
		return nil, err
	}
	req.SetBasicAuth(e.username, e.password)
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	return e.http.Send(req, limit)
}
