package corpus

import "encoding/json"

type tokkResponse struct {
	Status  string `json:"status"`
	Reason  string `json:"reason"`
	Message string `json:"message"`
	Outline []struct {
		Role string `json:"role"`
		Name string `json:"name"`
	} `json:"outline"`
	Tokens  int `json:"tokens"`
	Unnamed int `json:"unnamed"`
	Page    int `json:"page"`
	Pages   int `json:"pages"`
}

// ParseResponse turns the JSON printed by `tokk read --format json` into a
// Page, or a Failure for any non-ok or unparsable output.
func ParseResponse(stdout []byte, latencyMS int64) (Page, *Failure) {
	var r tokkResponse
	if err := json.Unmarshal(stdout, &r); err != nil || r.Status == "" {
		msg := "stdout is not a tokk response"
		if err != nil {
			msg = err.Error()
		}
		return Page{}, &Failure{Reason: "bad_output", Message: msg}
	}
	if r.Status != "ok" {
		reason := r.Reason
		if reason == "" {
			reason = r.Status
		}
		return Page{}, &Failure{Reason: reason, Message: r.Message}
	}
	p := Page{Index: r.Page, Pages: r.Pages, Tokens: r.Tokens, Unnamed: r.Unnamed, LatencyMS: latencyMS}
	for _, n := range r.Outline {
		p.Entries = append(p.Entries, Entry{Role: n.Role, Name: n.Name})
	}
	return p, nil
}
