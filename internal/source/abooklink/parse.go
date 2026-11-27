package abooklink

import (
	"errors"
	"html"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/Nomadcxx/yorkie/internal/catalog"
	"github.com/PuerkitoBio/goquery"
)

var (
	digits    = regexp.MustCompile(`^[0-9]{1,12}$`)
	lineBreak = regexp.MustCompile(`(?i)<br\s*/?>`)
	sizeText  = regexp.MustCompile(`(?i)^([0-9]+(?:\.[0-9]+)?)\s*(k|m|g|t)i?b`)
)

func validID(id string) bool { return digits.MatchString(id) }

// query reads SMF arguments, which use ';' as well as '&'.
func query(u *url.URL) url.Values {
	if u == nil {
		return url.Values{}
	}
	values, _ := url.ParseQuery(strings.ReplaceAll(u.RawQuery, ";", "&"))
	return values
}

// resolve returns a forum URL or nil for any other origin or script.
func (p *Provider) resolve(from *url.URL, reference string) *url.URL {
	u, err := from.Parse(strings.TrimSpace(reference))
	if err != nil || u.Scheme != p.index.Scheme || !strings.EqualFold(u.Host, p.index.Host) || u.Path != p.index.Path || u.User != nil {
		return nil
	}
	u.Fragment, u.RawFragment = "", ""
	return u
}

func (p *Provider) action(u *url.URL) string {
	if u == nil {
		return ""
	}
	return query(u).Get("action")
}

// topicID extracts N from topic=N.0 or topic=N.msg123.
func topicID(u *url.URL) string {
	id, _, _ := strings.Cut(query(u).Get("topic"), ".")
	if !validID(id) {
		return ""
	}
	return id
}

func boardCategory(u *url.URL) catalog.Category {
	board, _, _ := strings.Cut(query(u).Get("board"), ".")
	for category, id := range boards {
		if id == board {
			return category
		}
	}
	return ""
}

// listing parses a board page or search results. A page that is neither is
// an error, so a changed layout or an interstitial never reads as "no results".
func (p *Provider) listing(doc *goquery.Document, from *url.URL, category catalog.Category) ([]catalog.Entry, error) {
	var links *goquery.Selection
	switch {
	case doc.Find("#messageindex").Length() > 0:
		links = doc.Find(`#messageindex td.subject span[id^="msg_"] > a`)
	case doc.Find(".search_results_posts, #search_jump_to").Length() > 0:
		links = doc.Find(".search_results_posts .topic_details h5")
	default:
		return nil, errors.New("abook.link returned an unrecognized page")
	}
	var entries []catalog.Entry
	seen := make(map[string]bool)
	links.Each(func(_ int, s *goquery.Selection) {
		entryCategory := category
		if s.Is("h5") {
			board, _ := s.Find(`a[href*="board="]`).First().Attr("href")
			entryCategory = boardCategory(p.resolve(from, board))
			s = s.Find(`a[href*="topic="]`).First()
		}
		href, _ := s.Attr("href")
		u := p.resolve(from, href)
		id := topicID(u)
		title := catalog.CleanText(s.Text(), 300)
		if id == "" || title == "" || seen[id] {
			return
		}
		seen[id] = true
		entry := catalog.Entry{
			Identity:  catalog.Identity{Source: name, SourceID: id},
			Kind:      catalog.KindNZB,
			Title:     title,
			SourceURL: p.link("topic=" + id + ".0").String(),
		}
		if entryCategory != "" {
			entry.Categories = []catalog.Category{entryCategory}
		}
		entries = append(entries, entry)
	})
	return entries, nil
}

// nextBoardPage returns the next topic offset linked from a board page, or 0.
func (p *Provider) nextBoardPage(doc *goquery.Document, from *url.URL, board string, start int) int {
	next := 0
	doc.Find(`.pagelinks a[href*="board="]`).Each(func(_ int, s *goquery.Selection) {
		href, _ := s.Attr("href")
		id, offset, _ := strings.Cut(query(p.resolve(from, href)).Get("board"), ".")
		n, err := strconv.Atoi(offset)
		if id == board && err == nil && n > start && (next == 0 || n < next) {
			next = n
		}
	})
	return next
}

// firstPost returns the opening post of a topic page.
func firstPost(doc *goquery.Document) (*goquery.Selection, error) {
	post := doc.Find("#forumposts .post_wrapper").First()
	if post.Length() == 0 || post.Find(".post .inner").Length() == 0 {
		return nil, errors.New("abook.link returned an unrecognized topic page")
	}
	return post, nil
}

func (p *Provider) details(doc *goquery.Document, from *url.URL, entry catalog.Entry) (catalog.Entry, error) {
	post, err := firstPost(doc)
	if err != nil {
		return catalog.Entry{}, err
	}
	inner := post.Find(".post .inner").First()
	if title := catalog.CleanText(post.Find(".keyinfo h5 a").First().Text(), 300); title != "" {
		entry.Title = title
	}
	text := postText(inner)
	entry.Kind = catalog.KindNZB
	entry.SourceURL = from.String()
	entry.Author = label(text, "Author")
	entry.Narrator = label(text, "Read By", "Narrator", "Narrated By")
	entry.Format = strings.ToUpper(label(text, "Media Format", "File Type", "Format"))
	entry.SizeBytes = parseSize(label(text, "Total Size", "Size"))
	entry.Description = description(text)
	if cover, ok := inner.Find("img.bbc_img").First().Attr("src"); ok {
		if u, err := from.Parse(cover); err == nil && (u.Scheme == "https" || u.Scheme == "http") {
			entry.CoverURL = u.String()
		}
	}
	return entry, nil
}

// postText renders a post with its line breaks and without hidden content.
func postText(inner *goquery.Selection) string {
	clone := inner.Clone()
	clone.Find(".hiddenbox, .unhiddenbox, script, style").Remove()
	markup, _ := clone.Html()
	markup = lineBreak.ReplaceAllString(markup, "\n")
	doc, err := goquery.NewDocumentFromReader(strings.NewReader("<div>" + markup + "</div>"))
	if err != nil {
		return ""
	}
	return strings.ReplaceAll(html.UnescapeString(doc.Text()), " ", " ")
}

// label returns the value of the first "Name: value" line among names.
func label(text string, names ...string) string {
	for _, name := range names {
		pattern := regexp.MustCompile(`(?im)^[ \t]*` + regexp.QuoteMeta(name) + `[ \t]*:[ \t]*(\S[^\n]*)$`)
		if match := pattern.FindStringSubmatch(text); match != nil {
			return catalog.CleanText(match[1], 200)
		}
	}
	return ""
}

// description returns the text after a "Description" heading up to the next link section.
func description(text string) string {
	lines := strings.Split(text, "\n")
	start := -1
	var out []string
	for i, line := range lines {
		line = strings.TrimSpace(line)
		lower := strings.ToLower(line)
		if start < 0 {
			if strings.HasSuffix(lower, "description") {
				start = i
			}
			continue
		}
		if strings.HasSuffix(lower, " link") || strings.HasPrefix(lower, "note:") {
			break
		}
		if line != "" && strings.Trim(line, "=") != "" {
			out = append(out, line)
		}
	}
	return catalog.CleanText(strings.Join(out, "\n"), 8000)
}

func parseSize(raw string) int64 {
	match := sizeText.FindStringSubmatch(raw)
	if match == nil {
		return 0
	}
	value, err := strconv.ParseFloat(match[1], 64)
	if err != nil {
		return 0
	}
	shift := map[string]uint{"k": 10, "m": 20, "g": 30, "t": 40}[strings.ToLower(match[2])]
	return int64(value * float64(uint64(1)<<shift))
}

// releaseCodes reads the unlocked "Search:" and "Password:" code blocks. The
// labels are text nodes, either bare in the box or wrapped in a span.
func releaseCodes(post *goquery.Selection) (search, password string) {
	var pending string
	var walk func(*goquery.Selection)
	walk = func(nodes *goquery.Selection) {
		nodes.Each(func(_ int, s *goquery.Selection) {
			switch {
			case s.Is("code.bbc_code"):
				value := strings.TrimSpace(s.Text())
				switch {
				case pending == "password" && password == "":
					password = value
				case (pending == "search" || pending == "") && search == "":
					search = value
				}
				pending = ""
			case goquery.NodeName(s) == "#text":
				switch strings.ToLower(strings.TrimSuffix(strings.TrimSpace(s.Text()), ":")) {
				case "search":
					pending = "search"
				case "password", "pass":
					pending = "password"
				}
			default:
				walk(s.Contents())
			}
		})
	}
	walk(post.Find(".post .inner").Find(".hiddenbox, .unhiddenbox").Contents())
	return search, password
}
