// Package page runs the injected scripts against a rod page.
package page

import (
	"encoding/json"
	"fmt"

	"github.com/go-rod/rod"
	"github.com/go-rod/rod/lib/proto"

	"github.com/juandarn/tokk/internal/page/script"
	"github.com/juandarn/tokk/internal/protocol"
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
	world, err := proto.PageCreateIsolatedWorld{FrameID: p.FrameID, WorldName: "tokk"}.Call(p)
	if err != nil {
		return Result{}, fmt.Errorf("create isolated world: %w", err)
	}
	res, err := proto.RuntimeEvaluate{
		Expression:    script.Outline,
		ContextID:     world.ExecutionContextID,
		ReturnByValue: true,
	}.Call(p)
	if err != nil {
		return Result{}, fmt.Errorf("outline script: %w", err)
	}
	if res.ExceptionDetails != nil {
		msg := res.ExceptionDetails.Text
		if ex := res.ExceptionDetails.Exception; ex != nil && ex.Description != "" {
			msg = ex.Description
		}
		return Result{}, fmt.Errorf("outline script: %s", msg)
	}
	var out Result
	if err := json.Unmarshal([]byte(res.Result.Value.JSON("", "")), &out); err != nil {
		return Result{}, fmt.Errorf("decode outline: %w", err)
	}
	return out, nil
}
