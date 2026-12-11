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

// Outline evaluates the outline script in a CDP isolated world of p, so the
// page cannot monkey-patch the builtins the script uses, and returns its nodes.
func Outline(p *rod.Page) ([]protocol.Node, error) {
	world, err := proto.PageCreateIsolatedWorld{FrameID: p.FrameID, WorldName: "tokk"}.Call(p)
	if err != nil {
		return nil, fmt.Errorf("create isolated world: %w", err)
	}
	res, err := proto.RuntimeEvaluate{
		Expression:    script.Outline,
		ContextID:     world.ExecutionContextID,
		ReturnByValue: true,
	}.Call(p)
	if err != nil {
		return nil, fmt.Errorf("outline script: %w", err)
	}
	if res.ExceptionDetails != nil {
		msg := res.ExceptionDetails.Text
		if ex := res.ExceptionDetails.Exception; ex != nil && ex.Description != "" {
			msg = ex.Description
		}
		return nil, fmt.Errorf("outline script: %s", msg)
	}
	var nodes []protocol.Node
	if err := json.Unmarshal([]byte(res.Result.Value.JSON("", "")), &nodes); err != nil {
		return nil, fmt.Errorf("decode outline: %w", err)
	}
	return nodes, nil
}
