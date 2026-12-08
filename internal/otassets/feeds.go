package otassets

import (
	"context"
	"encoding/json"
	"fmt"

	"net/http"
	"net/url"
	"sort"
	"strings"
	"time"
)

// Fetching advisories from a URL (off by default, per feed): the URL is a
// CSAF document, CISA's KEV catalog, a ROLIE feed of CSAF documents (the
// format CSAF providers publish their lists in), or a provider's index.txt.
// Every request goes through the outbound policy's client the caller hands
// in (internal/netguard): the server never calls an address the policy
// refuses, nor follows a redirect to one.

// MaxFeedDocuments bounds what one fetch reads from a feed: the newest ones.
const MaxFeedDocuments = 50

// FetchResult says what a fetch did.
type FetchResult struct {
	Documents int            `json:"documents"`
	Imported  []ImportResult `json:"imported"`
	Errors    []string       `json:"errors,omitempty"`
}

func get(ctx context.Context, c *http.Client, u string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, http.NoBody)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json, text/plain")
	req.Header.Set("User-Agent", "OpenEdge-OT-inventory")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s answered %d", u, resp.StatusCode)
	}
	return ReadAllLimited(resp.Body, MaxCSAFBytes)
}

type rolie struct {
	Feed struct {
		Entry []struct {
			Updated string `json:"updated"`
			Link    []struct {
				Rel  string `json:"rel"`
				Href string `json:"href"`
			} `json:"link"`
			Content struct {
				Src string `json:"src"`
			} `json:"content"`
		} `json:"entry"`
	} `json:"feed"`
}

// documentURLs reads the documents a list names, newest first.
func documentURLs(base string, raw []byte) ([]string, bool) {
	var r rolie
	if json.Unmarshal(raw, &r) == nil && len(r.Feed.Entry) > 0 {
		type e struct {
			at  string
			url string
		}
		var list []e
		for _, x := range r.Feed.Entry {
			u := x.Content.Src
			for _, l := range x.Link {
				if u == "" && (l.Rel == "self" || strings.HasSuffix(l.Href, ".json")) {
					u = l.Href
				}
			}
			if u != "" {
				list = append(list, e{x.Updated, u})
			}
		}
		sort.SliceStable(list, func(i, j int) bool { return list[i].at > list[j].at })
		out := make([]string, 0, len(list))
		for _, x := range list {
			out = append(out, resolve(base, x.url))
		}
		return out, true
	}
	t := strings.TrimSpace(string(raw))
	if t != "" && !strings.HasPrefix(t, "{") && !strings.HasPrefix(t, "[") {
		var out []string
		lines := strings.Split(t, "\n")
		for i := len(lines) - 1; i >= 0; i-- {
			l := strings.TrimSpace(strings.SplitN(lines[i], ",", 2)[0])
			l = strings.Trim(l, `"`)
			if strings.HasSuffix(l, ".json") {
				out = append(out, resolve(base, l))
			}
		}
		return out, len(out) > 0
	}
	return nil, false
}

func resolve(base, ref string) string {
	b, err := url.Parse(base)
	if err != nil {
		return ref
	}
	r, err := url.Parse(ref)
	if err != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

// Fetch reads a feed's URL and imports what it finds.
func (s *Store) Fetch(ctx context.Context, org int, feedID int64, client *http.Client, a *Actor) (*FetchResult, error) {
	if a != nil && !a.Writer {
		return nil, ErrForbidden
	}
	u, enabled, err := s.FeedURL(ctx, org, feedID)
	if err != nil {
		return nil, err
	}
	if a == nil && !enabled {
		return nil, invalid("the feed is off")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	res := &FetchResult{Imported: []ImportResult{}}
	raw, err := get(ctx, client, u)
	if err != nil {
		s.FeedFetched(ctx, org, feedID, "error: "+err.Error())
		return nil, invalid("fetch: %v", err)
	}
	docs := [][2]string{}
	if IsCSAF(raw) {
		docs = append(docs, [2]string{u, string(raw)})
	} else if _, ok := ParseKEV(raw); ok {
		docs = append(docs, [2]string{u, string(raw)})
	} else if urls, ok := documentURLs(u, raw); ok {
		if len(urls) > MaxFeedDocuments {
			urls = urls[:MaxFeedDocuments]
		}
		for _, d := range urls {
			b, err := get(ctx, client, d)
			if err != nil {
				res.Errors = append(res.Errors, err.Error())
				continue
			}
			docs = append(docs, [2]string{d, string(b)})
		}
	} else {
		s.FeedFetched(ctx, org, feedID, "error: not a CSAF document, a KEV catalog, a ROLIE feed or an index")
		return nil, invalid("%s is not a CSAF document, CISA's KEV catalog, a ROLIE feed or an index.txt", u)
	}
	res.Documents = len(docs)
	for _, d := range docs {
		r, err := s.ImportAdvisory(ctx, org, []byte(d[1]), "url", d[0], a)
		if err != nil {
			res.Errors = append(res.Errors, d[0]+": "+err.Error())
			continue
		}
		res.Imported = append(res.Imported, *r)
	}
	status := fmt.Sprintf("ok: %d document(s), %d imported", res.Documents, len(res.Imported))
	if len(res.Errors) > 0 {
		status += fmt.Sprintf(", %d error(s): %s", len(res.Errors), res.Errors[0])
	}
	s.FeedFetched(ctx, org, feedID, status)
	return res, nil
}
