// Package act parses the JSON steps of `tokk act` into typed steps. It does
// no I/O: a step that parses is well formed, not yet known to be possible.
package act

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/juandarn/tokk/internal/protocol"
)

// Step kinds implemented by this milestone.
const (
	Goto   = "goto"
	Click  = "click"
	Type   = "type"
	Select = "select"
	Press  = "press"
	Wait   = "wait"
)

// MaxSteps bounds one act.
const MaxSteps = 50

// Target names an element by accessible name, optionally narrowed by role and
// by Nth (1-based among the elements with the same role and name).
type Target struct {
	Name string
	Role string
	Nth  int
	Ref  int // @N from the text view; Name is empty then
}

// Step is one parsed step.
type Step struct {
	Kind         string
	URL          string // goto
	Target       Target // click, type, select, wait
	Text         string // type: the text; select: the option; wait: text to appear when Target is empty
	Key          Key    // press
	KeyName      string // press, as the agent wrote it
	Append       bool   // type
	Keys         bool   // type
	Irreversible bool   // the agent marked the step irreversible
	TimeoutMS    int    // wait, goto: own cap in milliseconds (0: default)
}

var (
	// built in the design but not by this milestone
	unsupported = map[string]bool{"scroll": true, "switch": true, "dialog": true, "read": true}
	stepKeys    = map[string]bool{Goto: true, Click: true, Type: true, Select: true, Press: true, Wait: true}
	options     = map[string]bool{"irreversible": true, "append": true, "keys": true, "timeout": true}
)

func bad(reason, format string, args ...any) *protocol.Error {
	return &protocol.Error{Reason: reason, Message: fmt.Sprintf(format, args...)}
}

// Parse reads the steps payload. Failures are *protocol.Error with an
// invalid_input reason and say which step is wrong.
func Parse(raw string) ([]Step, *protocol.Error) {
	dec := json.NewDecoder(strings.NewReader(raw))
	var items []json.RawMessage
	if err := dec.Decode(&items); err != nil {
		return nil, bad(protocol.ReasonBadSteps, "steps must be a JSON array of step objects: %v", err)
	}
	if dec.More() {
		return nil, bad(protocol.ReasonBadSteps, "steps must be one JSON array, found extra data after it")
	}
	if len(items) == 0 {
		return nil, bad(protocol.ReasonEmptySteps, "steps is empty; give at least one step")
	}
	if len(items) > MaxSteps {
		return nil, bad(protocol.ReasonBadSteps, "%d steps is over the limit of %d per act", len(items), MaxSteps)
	}
	steps := make([]Step, 0, len(items))
	for i, it := range items {
		s, err := parseStep(it)
		if err != nil {
			err.Message = fmt.Sprintf("step %d: %s", i, err.Message)
			return nil, err
		}
		steps = append(steps, s)
	}
	return steps, nil
}

func parseStep(raw json.RawMessage) (Step, *protocol.Error) {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return Step{}, bad(protocol.ReasonBadStep, "a step must be a JSON object such as {\"click\":\"Name\"}")
	}
	var kind string
	var unknown []string
	for k := range obj {
		switch {
		case stepKeys[k]:
			if kind != "" {
				return Step{}, bad(protocol.ReasonBadStep, "a step has exactly one action, found %q and %q", min(kind, k), max(kind, k))
			}
			kind = k
		case unsupported[k]:
			return Step{}, bad(protocol.ReasonUnsupportedStep, "the %q step is not supported yet; valid: goto, click, type, select, press, wait", k)
		case !options[k]:
			unknown = append(unknown, k)
		}
	}
	sort.Strings(unknown)
	if kind == "" {
		if len(unknown) == 0 {
			return Step{}, bad(protocol.ReasonUnknownStep, "a step needs an action; valid: goto, click, type, select, press, wait")
		}
		return Step{}, bad(protocol.ReasonUnknownStep, "unknown step %q; valid: goto, click, type, select, press, wait", unknown[0])
	}
	if len(unknown) > 0 {
		return Step{}, bad(protocol.ReasonBadStep, "unknown field %q in a %s step", unknown[0], kind)
	}
	s := Step{Kind: kind}
	for _, o := range []struct {
		name string
		dst  *bool
		on   string
	}{{"irreversible", &s.Irreversible, ""}, {"append", &s.Append, Type}, {"keys", &s.Keys, Type}} {
		v, ok := obj[o.name]
		if !ok {
			continue
		}
		if o.on != "" && kind != o.on {
			return Step{}, bad(protocol.ReasonBadStep, "%q only applies to a %s step", o.name, o.on)
		}
		if err := json.Unmarshal(v, o.dst); err != nil {
			return Step{}, bad(protocol.ReasonBadStep, "%q must be true or false", o.name)
		}
	}
	if v, ok := obj["timeout"]; ok {
		if kind != Wait && kind != Goto {
			return Step{}, bad(protocol.ReasonBadStep, "\"timeout\" only applies to a goto or wait step")
		}
		if err := json.Unmarshal(v, &s.TimeoutMS); err != nil || s.TimeoutMS < 1 {
			return Step{}, bad(protocol.ReasonBadStep, "\"timeout\" must be a positive number of milliseconds")
		}
	}
	arg := obj[kind]
	var err *protocol.Error
	switch kind {
	case Goto:
		err = parseGoto(arg, &s)
	case Click:
		s.Target, err = parseTarget(arg, true)
	case Type:
		err = parsePair(arg, &s, "type", "the text to type")
	case Select:
		err = parsePair(arg, &s, "select", "the option to choose")
	case Press:
		err = parsePress(arg, &s)
	case Wait:
		err = parseWait(arg, &s)
	}
	return s, err
}

func parseTarget(raw json.RawMessage, allowNth bool) (Target, *protocol.Error) {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '"' {
		var name string
		_ = json.Unmarshal(raw, &name)
		if strings.TrimSpace(name) == "" {
			return Target{}, bad(protocol.ReasonBadStep, "the target name is empty")
		}
		if n, ok := parseRef(name); ok && allowNth {
			return Target{Ref: n}, nil
		}
		return Target{Name: name}, nil
	}
	var obj struct {
		Role *string `json:"role"`
		Name *string `json:"name"`
		Nth  *int    `json:"nth"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if len(raw) == 0 || raw[0] != '{' || dec.Decode(&obj) != nil {
		return Target{}, bad(protocol.ReasonBadStep, "a target is a name string or {\"role\":...,\"name\":...,\"nth\":...}")
	}
	if obj.Name == nil || strings.TrimSpace(*obj.Name) == "" {
		return Target{}, bad(protocol.ReasonBadStep, "a target object needs a non-empty \"name\"")
	}
	t := Target{Name: *obj.Name}
	if obj.Role != nil {
		t.Role = strings.ToLower(strings.TrimSpace(*obj.Role))
	}
	if obj.Nth != nil {
		if !allowNth || *obj.Nth < 1 {
			return Target{}, bad(protocol.ReasonBadStep, "\"nth\" must be 1 or greater and is not valid here")
		}
		t.Nth = *obj.Nth
	}
	return t, nil
}

// parseRef reads "@12": the read views print @<digits> only for refs.
func parseRef(s string) (int, bool) {
	rest, ok := strings.CutPrefix(s, "@")
	n, err := strconv.Atoi(rest)
	return n, ok && err == nil && n > 0 && strconv.Itoa(n) == rest
}

func parsePair(raw json.RawMessage, s *Step, what, second string) *protocol.Error {
	var pair []json.RawMessage
	if json.Unmarshal(raw, &pair) != nil || len(pair) != 2 {
		return bad(protocol.ReasonBadStep, "%s takes [target, %s]", what, second)
	}
	if t := bytes.TrimSpace(pair[1]); len(t) > 0 && t[0] == '{' {
		return bad(protocol.ReasonBadStep, "secret values are not supported yet; %s takes a plain string", what)
	}
	if json.Unmarshal(pair[1], &s.Text) != nil {
		return bad(protocol.ReasonBadStep, "%s takes [target, %s] and %s is a string", what, second, second)
	}
	var err *protocol.Error
	s.Target, err = parseTarget(pair[0], true)
	return err
}

func parsePress(raw json.RawMessage, s *Step) *protocol.Error {
	if json.Unmarshal(raw, &s.KeyName) != nil || s.KeyName == "" {
		return bad(protocol.ReasonBadStep, "press takes a key name such as \"Enter\"")
	}
	k, ok := LookupKey(s.KeyName)
	if !ok {
		return bad(protocol.ReasonUnknownKey, "unknown key %q; valid: %s", s.KeyName, KeyNames)
	}
	s.Key = k
	return nil
}

func parseWait(raw json.RawMessage, s *Step) *protocol.Error {
	raw = bytes.TrimSpace(raw)
	if len(raw) > 0 && raw[0] == '"' {
		_ = json.Unmarshal(raw, &s.Text)
		if strings.TrimSpace(s.Text) == "" {
			return bad(protocol.ReasonBadStep, "wait takes the text to wait for")
		}
		return nil
	}
	var err *protocol.Error
	s.Target, err = parseTarget(raw, false)
	if err == nil && s.Target.Role == "" {
		return bad(protocol.ReasonBadStep, "wait takes a text string or {\"role\":...,\"name\":...}")
	}
	return err
}

func parseGoto(raw json.RawMessage, s *Step) *protocol.Error {
	if json.Unmarshal(raw, &s.URL) != nil {
		return bad(protocol.ReasonBadStep, "goto takes a URL string")
	}
	if IsRootRelative(s.URL) {
		return nil
	}
	return CheckURL(s.URL)
}

// IsRootRelative reports whether u is a path such as /search?q=x, the form the
// read views print for a link on the same site. A goto resolves it against the
// session's current page.
func IsRootRelative(u string) bool {
	return strings.HasPrefix(u, "/") && !strings.HasPrefix(u, "//") && !strings.HasPrefix(u, `/\`)
}

// CheckURL accepts only absolute http and https URLs.
func CheckURL(raw string) *protocol.Error {
	const msg = "url must be an absolute http or https URL"
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Scheme == "" || u.Host == "" && (u.Scheme == "http" || u.Scheme == "https"):
		return bad(protocol.ReasonInvalidURL, "%s", msg)
	case u.Scheme != "http" && u.Scheme != "https":
		return bad(protocol.ReasonUnsupportedScheme, "%s", msg)
	}
	return nil
}
