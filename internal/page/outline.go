// Package page runs the injected scripts against a rod page.
package page

import (
	"encoding/json"
	"fmt"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/page/script"
	"github.com/juandarn/tokk/internal/protocol"
	"github.com/juandarn/tokk/internal/view"
)

// Result is what the outline script found: the nodes and how many interactive
// elements were dropped because they have no accessible name.
type Result struct {
	Nodes   []protocol.Node `json:"nodes"`
	Unnamed int             `json:"unnamed"`
	// Empty is why there is nothing usable to outline (a reason code), or "".
	Empty string `json:"empty"`
}

// Outline evaluates the outline script in a CDP isolated world of p, so the
// page cannot monkey-patch the builtins the script uses.
func Outline(p *rod.Page) (Result, error) {
	var out Result
	err := evalIn(p, script.Outline, "outline", &out)
	return out, err
}

// Text evaluates the text view script the same way, without refs: a throwaway
// page is gone before an act could use one.
func Text(p *rod.Page) (view.Doc, error) {
	var out view.Doc
	err := evalIn(p, script.Text, "text", &out)
	return out, err
}

func evalIn(p *rod.Page, expr, what string, out any) error {
	world, err := proto.PageCreateIsolatedWorld{FrameID: p.FrameID, WorldName: "tokk"}.Call(p)
	if err != nil {
		return fmt.Errorf("create isolated world: %w", err)
	}
	res, err := proto.RuntimeEvaluate{
		Expression:    expr,
		ContextID:     world.ExecutionContextID,
		ReturnByValue: true,
	}.Call(p)
	if err != nil {
		return fmt.Errorf("%s script: %w", what, err)
	}
	if res.ExceptionDetails != nil {
		msg := res.ExceptionDetails.Text
		if ex := res.ExceptionDetails.Exception; ex != nil && ex.Description != "" {
			msg = ex.Description
		}
		return fmt.Errorf("%s script: %s", what, msg)
	}
	if err := json.Unmarshal([]byte(res.Result.Value.JSON("", "")), out); err != nil {
		return fmt.Errorf("decode %s: %w", what, err)
	}
	return nil
}
