package corpus

import "context"

// Site outcome statuses.
const (
	StatusOK      = "ok"      // page 1 read
	StatusPartial = "partial" // page 1 read, a later page failed
	StatusFailed  = "failed"  // page 1 failed
)

// Failure is a non-ok tokk response.
type Failure struct {
	Reason  string
	Message string
}

// PageReader fetches one outline page of a URL.
type PageReader interface {
	Read(ctx context.Context, url string, page int) (Page, *Failure)
}

// PageStat is the per-page cost record.
type PageStat struct {
	Index     int   `json:"page"`
	Tokens    int   `json:"tokens"`
	Entries   int   `json:"entries"`
	LatencyMS int64 `json:"latency_ms"`
}

// SiteResult is everything recorded for one site. Failures are kept.
type SiteResult struct {
	ID               string         `json:"id"`
	URL              string         `json:"url"`
	Category         string         `json:"category,omitempty"`
	Group            string         `json:"group,omitempty"`
	Status           string         `json:"status"`
	Reason           string         `json:"reason,omitempty"`
	Message          string         `json:"message,omitempty"`
	PagesRead        int            `json:"pages_read"`
	PagesTotal       int            `json:"pages_total"`
	TotalTokens      int            `json:"total_tokens"`
	Unnamed          int            `json:"unnamed"`
	NamedInteractive int            `json:"named_interactive"`
	PageStats        []PageStat     `json:"page_stats"`
	Actions          []ActionResult `json:"actions"`
}

// RunSite reads pages until every action is found, the outline is exhausted,
// a page fails, or maxPages pages were read.
func RunSite(ctx context.Context, r PageReader, s Site, actions []Action, maxPages int) SiteResult {
	res := SiteResult{ID: s.ID, URL: s.URL, Category: s.Category, Group: s.Group, Status: StatusOK, PageStats: []PageStat{}}
	tr, err := NewTracker(actions)
	if err != nil {
		res.Status, res.Reason, res.Message = StatusFailed, "bad_action", err.Error()
		return res
	}
	for n := 1; n <= maxPages; n++ {
		if err := ctx.Err(); err != nil {
			res.fail(n, "canceled", err.Error())
			break
		}
		p, fail := r.Read(ctx, s.URL, n)
		if fail != nil {
			res.fail(n, fail.Reason, fail.Message)
			break
		}
		p.Index = n
		done := tr.Add(p)
		res.PagesRead = n
		res.PagesTotal = max(1, p.Pages)
		res.PageStats = append(res.PageStats, PageStat{Index: n, Tokens: p.Tokens, Entries: len(p.Entries), LatencyMS: p.LatencyMS})
		if done || p.Pages <= n {
			break
		}
	}
	res.TotalTokens = tr.TotalTokens()
	res.Unnamed = tr.Unnamed()
	res.NamedInteractive = tr.NamedInteractive()
	res.Actions = tr.Results()
	return res
}

func (r *SiteResult) fail(page int, reason, msg string) {
	r.Reason, r.Message = reason, msg
	if page == 1 {
		r.Status = StatusFailed
	} else {
		r.Status = StatusPartial
	}
}
