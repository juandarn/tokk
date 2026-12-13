package protocol

import (
	"bytes"
	"encoding/json"
)

// pageView is the "page" object as written: the diff or the outline is always
// present for the change that was reported, even when empty.
type pageView struct {
	URL        string       `json:"url"`
	Diff       *[]DiffEntry `json:"diff,omitempty"`
	Outline    *[]Node      `json:"outline,omitempty"`
	Candidates []Candidate  `json:"candidates,omitempty"`
	Closest    []string     `json:"closest,omitempty"`
	CoveredBy  string       `json:"covered_by,omitempty"`
}

func (r Response) marshalAct() ([]byte, error) {
	notes := r.Notes
	if notes == nil {
		notes = []string{}
	}
	var view *pageView
	if r.State != nil {
		view = &pageView{URL: r.State.URL, Candidates: r.State.Candidates, Closest: r.State.Closest, CoveredBy: r.State.CoveredBy}
		if r.Change == ChangeOutline {
			nodes := r.State.Outline
			if nodes == nil {
				nodes = []Node{}
			}
			view.Outline = &nodes
		} else {
			d := r.State.Diff
			if d == nil {
				d = []DiffEntry{}
			}
			view.Diff = &d
		}
	}
	change := r.Change
	if change == "" {
		change = ChangeDiff
	}
	return json.Marshal(struct {
		V         int          `json:"v"`
		Status    string       `json:"status"`
		Reason    string       `json:"reason,omitempty"`
		Kind      string       `json:"kind,omitempty"`
		Message   string       `json:"message,omitempty"`
		Session   string       `json:"session,omitempty"`
		Change    string       `json:"change"`
		Steps     []StepResult `json:"steps"`
		Notes     []string     `json:"notes"`
		Hint      string       `json:"hint,omitempty"`
		Truncated bool         `json:"truncated"`
		Pages     int          `json:"pages,omitempty"`
		NextPage  int          `json:"next_page,omitempty"`
		Page      *pageView    `json:"page,omitempty"`
	}{r.V, r.Status, r.Reason, r.Kind, r.Message, r.Session, change, r.Steps, notes, hint(notes), r.Truncated, r.Pages, r.NextPage, view})
}

// UnmarshalJSON reads both response shapes; "page" is a number for a paged
// read and an object for an act result.
func (r *Response) UnmarshalJSON(data []byte) error {
	type plain Response
	aux := struct {
		*plain
		Page json.RawMessage `json:"page"`
	}{plain: (*plain)(r)}
	if err := json.Unmarshal(data, &aux); err != nil {
		return err
	}
	raw := bytes.TrimSpace(aux.Page)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	if raw[0] == '{' {
		var st PageState
		if err := json.Unmarshal(raw, &st); err != nil {
			return err
		}
		r.State = &st
		return nil
	}
	return json.Unmarshal(raw, &r.Page)
}
