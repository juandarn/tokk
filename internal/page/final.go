package page

import (
	"context"

	"github.com/ysmood/gson"

	"github.com/juandarn/tokk/internal/protocol"
)

func gsonValue(v any) gson.JSON { return gson.New(v) }

// State is the page as an act leaves it: a diff against the end of the
// previous act while the document stayed, the outline once it changed.
type State struct {
	URL     string
	Change  string // protocol.ChangeDiff or protocol.ChangeOutline
	Diff    []protocol.DiffEntry
	Outline []protocol.Node
	Unnamed int
	Empty   string // see Result.Empty; only set with an outline
}

// Final reports the state after an act and takes it as the base of the next
// diff. navigated says a step loaded a new document.
func (t *Tab) Final(ctx context.Context, navigated bool) (State, error) {
	ctx, done := bounded(ctx, t.life)
	defer done()
	st := State{URL: t.URL()}
	doc := t.docID(ctx)
	if navigated || doc == "" || doc != t.markDoc {
		var out Result
		if err := t.value(ctx, "globalThis.__tokk.outline()", &out); err != nil {
			return st, err
		}
		st.Change, st.Outline, st.Unnamed, st.Empty = protocol.ChangeOutline, out.Nodes, out.Unnamed, out.Empty
	} else {
		st.Change = protocol.ChangeDiff
		if err := t.value(ctx, "globalThis.__tokk.diff()", &st.Diff); err != nil {
			return st, err
		}
	}
	if err := t.value(ctx, "globalThis.__tokk.mark()", nil); err != nil {
		return st, err
	}
	t.markDoc = doc
	return st, nil
}

// Outline reads the current page without touching the diff base, except when
// the document is one the base was never taken on.
func (t *Tab) Outline(ctx context.Context) (Result, error) {
	var out Result
	ctx, done := bounded(ctx, t.life)
	defer done()
	if err := t.value(ctx, "globalThis.__tokk.outline()", &out); err != nil {
		return out, err
	}
	if doc := t.docID(ctx); doc != "" && doc != t.markDoc {
		if err := t.value(ctx, "globalThis.__tokk.mark()", nil); err != nil {
			return out, err
		}
		t.markDoc = doc
	}
	return out, nil
}
