package audiobookbay

import (
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/PuerkitoBio/goquery"
)

var (
	slug     = regexp.MustCompile(`^/abss/([A-Za-z0-9%_-]{1,200})/?$`)
	infoHash = regexp.MustCompile(`^[0-9a-fA-F]{40}$`)
	posted   = regexp.MustCompile(`Posted:\s*([0-9]{1,2} [A-Z][a-z]{2} [0-9]{4})`)
	format   = regexp.MustCompile(`Format:\s*([A-Za-z0-9]{2,10})`)
	fileSize = regexp.MustCompile(`(?i)([0-9]+(?:\.[0-9]+)?)\s*(KB|MB|GB|TB)s?\b`)
)

// sourceID returns the slug of a /abss/<slug>/ detail URL on any host. Mirrors
// often link to another mirror's address; the slug alone names the book, and
// Yorkie reads it back from the configured mirror.
func (p *Provider) sourceID(u *url.URL) string {
	if u == nil {
		return ""
	}
	match := slug.FindStringSubmatch(u.EscapedPath())
	if match == nil {
		return ""
	}
	return match[1]
}

// recognized separates real site pages, including "Not Found" searches, from
// challenge or error pages that would otherwise read as no results.
func recognized(doc *goquery.Document) error {
	if doc.Find("#content").Length() == 0 {
		return errors.New("AudioBookBay returned an unrecognized page")
	}
	return nil
}

func (p *Provider) listing(doc *goquery.Document, from *url.URL, category catalog.Category) ([]catalog.Entry, error) {
	if err := recognized(doc); err != nil {
		return nil, err
	}
	var entries []catalog.Entry
	doc.Find("#content div.post").Each(func(_ int, post *goquery.Selection) {
		link := post.Find(".postTitle h2 a").First()
		href, _ := link.Attr("href")
		u, err := from.Parse(href)
		if err != nil {
			return
		}
		id := p.sourceID(u)
		title := catalog.CleanText(link.Text(), 300)
		if id == "" || title == "" {
			return
		}
		entry := catalog.Entry{
			Identity:   catalog.Identity{Source: name, SourceID: id},
			Kind:       catalog.KindTorrent,
			Title:      title,
			SourceURL:  p.detailURL(id),
			Categories: categories(post.Find(".postInfo").Text(), category),
			CoverURL:   imageURL(from, post.Find(".postContent img").First()),
		}
		meta := post.Find(".postContent").Text()
		if match := posted.FindStringSubmatch(meta); match != nil {
			if t, err := time.Parse("2 Jan 2006", match[1]); err == nil {
				entry.PublishedAt = &t
			}
		}
		if match := format.FindStringSubmatch(meta); match != nil {
			entry.Format = strings.ToUpper(match[1])
		}
		if _, after, ok := strings.Cut(meta, "File Size:"); ok {
			entry.SizeBytes = parseSize(after)
		}
		entries = append(entries, entry)
	})
	return entries, nil
}

// labels are the site's category labels that differ from Yorkie's names.
var labels = map[string]catalog.Category{
	"general fiction": catalog.GeneralFiction, "action": catalog.ActionAdventure, "adventure": catalog.ActionAdventure,
}

// categories maps the site's category labels onto Yorkie's, keeping the
// requested one first. Listings separate labels with no-break spaces and
// details with commas.
func categories(info string, requested catalog.Category) []catalog.Category {
	var out []catalog.Category
	if requested != "" {
		out = append(out, requested)
	}
	info, _, _ = strings.Cut(info, "Language:")
	info = strings.TrimPrefix(strings.TrimSpace(info), "Category:")
	for _, label := range strings.FieldsFunc(info, func(r rune) bool { return r == ' ' || r == ',' }) {
		category, ok := labels[strings.ToLower(strings.TrimSpace(label))]
		if !ok {
			category, ok = catalog.ParseCategory(label)
		}
		if ok && !slices.Contains(out, category) {
			out = append(out, category)
		}
	}
	return out
}

func (p *Provider) details(doc *goquery.Document, from *url.URL, entry catalog.Entry) (catalog.Entry, error) {
	if err := recognized(doc); err != nil {
		return catalog.Entry{}, err
	}
	post := doc.Find("#content div.post").First()
	title := catalog.CleanText(post.Find(`.postTitle h1`).First().Text(), 300)
	if title == "" {
		return catalog.Entry{}, errors.New("AudioBookBay returned an unrecognized detail page")
	}
	entry.Title = title
	entry.Kind = catalog.KindTorrent
	entry.SourceURL = p.detailURL(entry.SourceID)
	entry.Author = catalog.CleanText(post.Find("span.author").First().Text(), 200)
	entry.Narrator = catalog.CleanText(post.Find("span.narrator").First().Text(), 200)
	if f := catalog.CleanText(post.Find("span.format").First().Text(), 20); f != "" {
		entry.Format = strings.ToUpper(f)
	}
	if cover := imageURL(from, post.Find(`img[itemprop="image"]`).First()); cover != "" {
		entry.CoverURL = cover
	}
	if date, ok := post.Find(`meta[itemprop="datePublished"]`).Attr("content"); ok {
		if t, err := time.Parse("2006-01-02", date); err == nil {
			entry.PublishedAt = &t
		}
	}
	var paragraphs []string
	post.Find("div.desc p").Each(func(_ int, s *goquery.Selection) {
		if text := catalog.CleanText(s.Text(), 4000); text != "" {
			paragraphs = append(paragraphs, text)
		}
	})
	entry.Description = catalog.CleanText(strings.Join(paragraphs, "\n\n"), 8000)
	rows := torrentRows(post)
	if size := parseSize(rows["Combined File Size:"]); size > 0 {
		entry.SizeBytes = size
	}
	if categories := categories(post.Find(".postInfo").Text(), ""); len(categories) > 0 {
		entry.Categories = categories
	}
	return entry, nil
}

// torrentRows reads the two-column torrent information table.
func torrentRows(post *goquery.Selection) map[string]string {
	rows := make(map[string]string)
	post.Find("table tr").Each(func(_ int, row *goquery.Selection) {
		cells := row.Find("td")
		if cells.Length() >= 2 {
			rows[strings.TrimSpace(cells.Eq(0).Text())] = strings.TrimSpace(cells.Eq(1).Text())
		}
	})
	return rows
}

// torrentLink returns the detail page's torrent link, moved onto the
// configured mirror so the login cookie never leaves it, and the expected
// infohash.
func (p *Provider) torrentLink(doc *goquery.Document, from *url.URL) (*url.URL, string, error) {
	if err := recognized(doc); err != nil {
		return nil, "", err
	}
	post := doc.Find("#content div.post").First()
	hash := strings.ToLower(torrentRows(post)["Info Hash:"])
	if !infoHash.MatchString(hash) {
		hash = ""
	}
	href, ok := post.Find(`a[href*="downld"]`).First().Attr("href")
	u, err := from.Parse(href)
	if !ok || err != nil || !strings.HasPrefix(u.Path, "/downld") {
		return nil, "", errors.New("AudioBookBay detail page has no torrent link")
	}
	link := *p.base
	link.Path, link.RawPath, link.RawQuery = u.Path, u.RawPath, u.RawQuery
	return &link, hash, nil
}

func imageURL(from *url.URL, img *goquery.Selection) string {
	src, ok := img.Attr("src")
	if !ok {
		return ""
	}
	u, err := from.Parse(src)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	return u.String()
}

func parseSize(raw string) int64 {
	match := fileSize.FindStringSubmatch(raw)
	if match == nil {
		return 0
	}
	value, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0
	}
	shift := map[string]uint{"KB": 10, "MB": 20, "GB": 30, "TB": 40}[strings.ToUpper(match[2])]
	return int64(value * float64(uint64(1)<<shift))
}
